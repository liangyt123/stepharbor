"""Experimental isolated Lean term elaboration; never a proof verifier.

Use a local, operator-built image ID, not an agent-selected image or command.
No host mounts, host environment forwarding, network, or trusted-runner fallback.
"""
import argparse
import hashlib
import json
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


def source_for(statement):
    if not isinstance(statement, str) or not statement.strip():
        raise ValueError("native statement is required")
    if len(statement.encode("utf-8")) > MAX_INPUT:
        raise ValueError("native statement exceeds input limit")
    if any((ord(c) < 32 and c not in "\t\n\r") or ord(c) == 127 for c in statement):
        raise ValueError("unsupported control character")
    # JSON string escapes for quotes, backslashes, tabs and newlines are
    # compatible with Lean string literals. Unicode remains literal.
    return (PROBE.read_text(encoding="utf-8") +
            "\nstepharbor_native_probe " +
            json.dumps(statement, ensure_ascii=False) + "\n").encode("utf-8")


def command(image, name):
    if not re.fullmatch(r"sha256:[0-9a-f]{64}", image):
        raise ValueError("use the immutable local operator-built image ID")
    if not re.fullmatch(r"stepharbor-native-[0-9a-f]{32}", name):
        raise ValueError("invalid execution identity")
    return DOCKER + [
        "run", "--name", name, "--pull", "never", "--network", "none",
        "--read-only", "--cap-drop", "ALL", "--security-opt",
        "no-new-privileges=true", "--ipc", "none", "--memory", "4g",
        "--memory-swap", "4g", "--cpus", "2", "--pids-limit", "128",
        "--ulimit", "nofile=1024:1024", "--user", "65534:65534",
        "--tmpfs", "/tmp:rw,noexec,nosuid,nodev,size=64m,mode=1777",
        "--env", "HOME=/tmp", "--workdir", "/opt/math",
        "--entrypoint", "/bin/sh", "-i", image, "-ec",
        "cat > /tmp/Probe.lean; exec lake env lean -DwarningAsError=true /tmp/Probe.lean",
    ]


def execute(image, source, timeout=90):
    name = "stepharbor-native-" + uuid.uuid4().hex
    args = command(image, name)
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
                                    stderr=subprocess.STDOUT)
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
            cleanup = subprocess.run(DOCKER + ["rm", "-f", name],
                                     stdout=subprocess.DEVNULL,
                                     stderr=subprocess.DEVNULL, timeout=15)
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


def main(argv=None):
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument("--image", required=True, help="local operator-built sha256 image ID")
    a = p.parse_args(argv)
    try:
        raw = sys.stdin.buffer.read(MAX_INPUT + 1)
        if len(raw) > MAX_INPUT:
            raise ValueError("native statement exceeds input limit")
        print(json.dumps(probe(a.image, raw.decode("utf-8")), ensure_ascii=False))
    except (OSError, ValueError, RuntimeError, subprocess.SubprocessError) as exc:
        print("Native Lean advisory probe failed: " + str(exc), file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
