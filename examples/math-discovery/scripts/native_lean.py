"""Experimental isolated Lean term elaboration and proof replay; no certified receipts.

Use a local, operator-built image ID, not an agent-selected image or command.
No host mounts, host environment forwarding, network, or trusted-runner fallback.
"""
import argparse
import hashlib
import json
import os
from pathlib import Path
import re
import subprocess
import sys
import tempfile
import threading
import uuid

ROOT = Path(__file__).resolve().parents[3]
PROBE = ROOT / "plugins/lean/native_probe.lean"
MAX_INPUT = 8192
MAX_OUTPUT = 64 * 1024
DOCKER = ["docker", "--host", "unix:///var/run/docker.sock"]


def docker_client(config):
    # A fresh config prevents Docker from injecting host proxy settings
    # or loading user-configured client credentials and plugins.
    return DOCKER + ["--config", config]


def client_environment():
    return {"PATH": os.defpath + os.pathsep + "/usr/local/bin", "LANG": "C.UTF-8"}


MAX_PROOF = 48 * 1024
RECIPES = {"simp", "omega", "aesop", "decide", "exact"}
POLARITIES = {"prove", "refute"}
AXIOMS = {"propext", "Classical.choice", "Quot.sound"}


def term_literal(value, limit):
    if not isinstance(value, str) or not value.strip():
        raise ValueError("native term is required")
    if len(value.encode("utf-8")) > limit:
        raise ValueError("native term exceeds input limit")
    if any((ord(c) < 32 and c not in "\t\n\r") or ord(c) == 127 for c in value):
        raise ValueError("unsupported control character")
    return json.dumps(value, ensure_ascii=False)


def source_for(statement):
    return (PROBE.read_text(encoding="utf-8") +
            "\nstepharbor_native_probe " +
            term_literal(statement, MAX_INPUT) + "\n").encode("utf-8")


def check_source(statement, polarity, mode, data):
    if polarity not in POLARITIES or mode not in {"search", "replay"}:
        raise ValueError("invalid native proof operation")
    if mode == "search" and data not in RECIPES:
        raise ValueError("unknown native proof recipe")
    args = [term_literal(statement, MAX_INPUT), json.dumps(polarity),
            json.dumps(mode), term_literal(data, MAX_PROOF)]
    return (PROBE.read_text(encoding="utf-8") +
            "\nstepharbor_native_check " + " ".join(args) + "\n").encode("utf-8")


def command(image, name, config):
    if not re.fullmatch(r"sha256:[0-9a-f]{64}", image):
        raise ValueError("use the immutable local operator-built image ID")
    if not re.fullmatch(r"stepharbor-native-[0-9a-f]{32}", name):
        raise ValueError("invalid execution identity")
    return docker_client(config) + [
        "run", "--name", name, "--pull", "never", "--network", "none",
        "--log-driver", "none",
        "--read-only", "--cap-drop", "ALL", "--security-opt",
        "no-new-privileges=true", "--ipc", "none", "--memory", "4g",
        "--memory-swap", "4g", "--cpus", "2", "--pids-limit", "128",
        "--ulimit", "nofile=1024:1024", "--user", "65534:65534",
        "--tmpfs", "/tmp:rw,noexec,nosuid,nodev,size=64m,mode=1777",
        "--env", "HOME=/tmp", "--workdir", "/opt/math",
        "--entrypoint", "/bin/sh", "-i", image, "-ec",
        'export LEAN_PATH="$(cat /opt/math/lean-path)"; '
        'prefix="$(cat /opt/math/lean-prefix)"; '
        'cat > /tmp/Probe.lean; exec "$prefix/bin/lean" -DwarningAsError=true /tmp/Probe.lean',
    ]


def execute(image, source, timeout=90):
    name = "stepharbor-native-" + uuid.uuid4().hex
    with tempfile.TemporaryDirectory(prefix="stepharbor-docker-") as config:
        return execute_isolated(image, name, config, source, timeout)


def execute_isolated(image, name, config, source, timeout):
    args = command(image, name, config)
    env = client_environment()
    output = bytearray()
    overflow = threading.Event()
    proc = None

    def drain():
        while True:
            block = proc.stdout.read(4096)
            if not block:
                return
            if len(output) + len(block) > MAX_OUTPUT:
                overflow.set()
                proc.kill()
                return
            output.extend(block)

    try:
        with tempfile.TemporaryFile() as stdin:
            stdin.write(source)
            stdin.seek(0)
            proc = subprocess.Popen(args, stdin=stdin, stdout=subprocess.PIPE,
                                    stderr=subprocess.STDOUT, env=env)
            reader = threading.Thread(target=drain, daemon=True)
            reader.start()
            try:
                code = proc.wait(timeout=timeout)
            except subprocess.TimeoutExpired:
                proc.kill()
                proc.wait(timeout=5)
                raise RuntimeError("isolated Lean timeout") from None
            reader.join(timeout=5)
            if reader.is_alive() or overflow.is_set():
                raise RuntimeError("isolated Lean output limit or unfinished stream")
            if code:
                raise RuntimeError("isolated Lean failed: " +
                                   output.decode("utf-8", errors="replace")[:2048])
            return output.decode("utf-8", errors="strict")
    finally:
        if proc is not None:
            if proc.poll() is None:
                proc.kill()
                proc.wait(timeout=5)
            proc.stdout.close()
            # Killing the Docker client alone does not stop its container.
            cleanup = subprocess.run(docker_client(config) + ["rm", "-f", name],
                                     stdout=subprocess.DEVNULL,
                                     stderr=subprocess.DEVNULL, timeout=15, env=env)
            if cleanup.returncode:
                raise RuntimeError("isolated container cleanup failed; inspect " + name)


def advisory_result(raw, statement):
    marker = "STEPHARBOR_NATIVE "
    payloads = []
    for line in raw.splitlines():
        prefix, found, payload = line.partition(marker)
        if found and (prefix.endswith(": info: ") or prefix == "info: "):
            payloads.append(payload)
    if len(payloads) != 1:
        raise ValueError("missing or ambiguous advisory elaboration output")
    data = json.loads(payloads[0])
    if (not isinstance(data, dict) or set(data) != {"Statement"} or
            not isinstance(data["Statement"], str) or not data["Statement"].strip()):
        raise ValueError("invalid advisory elaboration output")
    return {"Status": "advisory", "ProofStatus": "unverified",
            "InputSHA256": hashlib.sha256(statement.encode("utf-8")).hexdigest(),
            "Statement": data["Statement"]}


def probe(image, statement):
    return advisory_result(execute(image, source_for(statement)), statement)


def proof_candidate(raw):
    marker = "STEPHARBOR_NATIVE_CHECK "
    payloads = []
    for line in raw.splitlines():
        prefix, found, payload = line.partition(marker)
        if found and (prefix.endswith(": info: ") or prefix == "info: "):
            payloads.append(payload)
    if len(payloads) != 1:
        raise ValueError("missing or ambiguous native Lean proof output")
    data = json.loads(payloads[0])
    if not isinstance(data, dict) or set(data) != {"Statement", "Proof", "Axioms"}:
        raise ValueError("invalid native Lean proof output")
    term_literal(data["Statement"], MAX_PROOF)
    term_literal(data["Proof"], MAX_PROOF)
    axioms = data["Axioms"]
    if (not isinstance(axioms, list) or
            any(not isinstance(ax, str) or ax not in AXIOMS for ax in axioms)):
        raise ValueError("unapproved native Lean axiom")
    return data


def replay_candidate(image, statement, polarity, candidate):
    result = proof_candidate(execute(image, check_source(
        statement, polarity, "replay", candidate["Proof"])))
    if (result["Statement"] != candidate["Statement"] or
            sorted(result["Axioms"]) != sorted(candidate["Axioms"])):
        raise ValueError("native replay target or axioms mismatch")
    return result


def attempt(image, statement, polarity, recipe):
    candidate = proof_candidate(execute(image, check_source(
        statement, polarity, "search", recipe)))
    replay = replay_candidate(image, statement, polarity, candidate)
    # Pretty-printed expressions are not canonical kernel expression IDs.
    # A matching experimental replay is NOT a production certificate.
    return {"Status": "experimental", "ProofStatus": "unverified",
            "ReplayStatus": "matched", "Polarity": polarity, "Recipe": recipe,
            "InputSHA256": hashlib.sha256(statement.encode("utf-8")).hexdigest(),
            "Image": image, "Statement": replay["Statement"],
            "Axioms": replay["Axioms"],
            "CandidateProofSHA256": hashlib.sha256(
                candidate["Proof"].encode("utf-8")).hexdigest()}


def main(argv=None):
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument("--image", required=True, help="local operator-built sha256 image ID")
    p.add_argument("--operation", choices=["formalize", "prove", "refute"], default="formalize")
    p.add_argument("--recipe", choices=sorted(RECIPES), default="simp")
    a = p.parse_args(argv)
    try:
        raw = sys.stdin.buffer.read(MAX_INPUT + 1)
        if len(raw) > MAX_INPUT:
            raise ValueError("native statement exceeds input limit")
        statement = raw.decode("utf-8")
        result = (probe(a.image, statement) if a.operation == "formalize" else
                  attempt(a.image, statement, a.operation, a.recipe))
        print(json.dumps(result, ensure_ascii=False))
    except (OSError, ValueError, RuntimeError, subprocess.SubprocessError) as exc:
        print("Native Lean advisory probe failed: " + str(exc), file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
