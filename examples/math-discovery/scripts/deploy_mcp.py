"""Supervise the existing math service, MCP bridge and optional named tunnel."""
import argparse
import http.client
import importlib.util
import json
import os
from pathlib import Path
import re
import secrets
import shutil
import signal
import socket
import subprocess
import sys
import time
import uuid

import bootstrap as shared

ROOT = shared.ROOT
EXAMPLE = shared.EXAMPLE
SPEC = importlib.util.spec_from_file_location("deploy_cloudflare", ROOT / "scripts/deploy-cloudflare.py")
cloudflare = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(cloudflare)


def arguments(argv):
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument("--client", choices=("doubao", "generic"), default="doubao")
    p.add_argument("--id", default="math-mcp", help="persistent local service identity")
    p.add_argument("--hostname", help="existing named tunnel DNS hostname")
    p.add_argument("--tunnel", help="existing locally-managed tunnel UUID")
    p.add_argument("--credentials", help="private tunnel credentials JSON")
    p.add_argument("--service-port", type=int, default=8787)
    p.add_argument("--port", type=int, default=8790)
    p.add_argument("--math-max-nodes", type=int, choices=range(1, 129), default=24)
    p.add_argument("--workers", type=int, choices=range(1, 17), default=3)
    p.add_argument("--sage", action="store_true")
    p.add_argument("--lean-project", type=Path, help="prepared Mathlib project (use WSL Linux filesystem)")
    p.add_argument("--lean-session", action="store_true", help="prewarm a reusable advisory Lean diagnostic session")
    p.add_argument("--lean-parallel", type=int, choices=range(1, 9), default=2)
    p.add_argument("--math-compute-only", action="store_true")
    p.add_argument("--theorem-file", type=Path)
    p.add_argument("--native-lean-image", help="operator-built immutable local Lean image ID; experimental local MCP only")
    p.add_argument("--prepare", action="store_true", help="explicitly prepare Lean/Mathlib using existing bootstrap")
    p.add_argument("--state-dir", type=Path, default=Path.home() / ".local/share/stepharbor/math-mcp")
    a = p.parse_args(argv)
    if not re.fullmatch(r"[a-z0-9_-]{1,128}", a.id):
        p.error("invalid service ID")
    if bool(a.hostname) != bool(a.tunnel) or a.credentials and not a.tunnel:
        p.error("--hostname and --tunnel must be supplied together")
    if a.tunnel:
        try:
            a.tunnel = str(uuid.UUID(a.tunnel))
        except ValueError:
            p.error("invalid tunnel UUID")
    if any(not 1 <= port <= 65535 for port in (a.port, a.service_port)) or a.port == a.service_port:
        p.error("ports must be distinct and in 1..65535")
    if a.native_lean_image and (not re.fullmatch(r"sha256:[0-9a-f]{64}", a.native_lean_image) or a.tunnel or a.math_compute_only):
        p.error("native Lean requires an immutable image ID and local proof mode (no tunnel)")
    if a.math_compute_only and (not a.sage or a.theorem_file or a.prepare or a.lean_project or a.lean_session):
        p.error("compute-only requires Sage and excludes Lean settings")
    if a.lean_project:
        a.lean_project = a.lean_project.expanduser().resolve()
        if not a.lean_project.is_dir():
            p.error("Lean project directory not found")
    if a.theorem_file:
        a.theorem_file = a.theorem_file.resolve()
        if not a.theorem_file.is_file():
            p.error("reviewed theorem file not found")
    return a


def load_token(path):
    try:
        fd = os.open(path, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
    except FileExistsError:
        cloudflare.private(path)
    else:
        with os.fdopen(fd, "w", encoding="ascii") as stream:
            stream.write(secrets.token_hex(32) + "\n")
    cloudflare.private(path)
    token = path.read_text(encoding="ascii").strip()
    if not re.fullmatch(r"[0-9a-f]{64}", token):
        raise ValueError("invalid stored token; review private token file")
    return token


def assert_available(port):
    with socket.socket() as sock:
        try:
            sock.bind(("127.0.0.1", port))
        except OSError:
            raise RuntimeError(f"loopback port {port} is occupied; choose a different port") from None


def wait_for(probe, children, seconds=90):
    deadline = time.monotonic() + seconds
    last = None
    while time.monotonic() < deadline:
        ensure_alive(children)
        try:
            probe()
            ensure_alive(children)
            return
        except (OSError, ValueError, http.client.HTTPException) as exc:
            last = exc
        time.sleep(1)
    raise RuntimeError(f"MCP readiness failed: {last}")


def ensure_alive(children):
    for name, child in children:
        if child.poll() is not None:
            raise RuntimeError(f"{name} exited with status {child.returncode}")


def stop(children):
    # Stop admission at the edge before stopping the math runtime.
    for _, child in reversed(children):
        if child.poll() is None:
            child.terminate()
            try:
                child.wait(timeout=35)
            except subprocess.TimeoutExpired:
                child.kill()
                child.wait()


def service_args(a, binary, directory):
    cmd = [str(binary), "-serve-math", "-listen", f"127.0.0.1:{a.service_port}",
           "-db", str(directory / "math-tools.db"), "-math-max-nodes", str(a.math_max_nodes),
           "-workers", str(a.workers), "-lean-project", str(a.lean_project or EXAMPLE / "lean"),
           "-lean-parallel", str(a.lean_parallel)]
    if a.lean_session:
        cmd.append("-lean-session")
    if a.sage:
        cmd.append("-sage")
    if a.math_compute_only:
        cmd.append("-math-compute-only")
    if a.theorem_file:
        cmd += ["-theorem-file", str(a.theorem_file)]
    return cmd


def validation_checks(a):
    checks = []
    if not a.math_compute_only:
        equality = {"Domain": "Nat", "Left": "x+0", "Right": "x"}
        proof = {"Path": "intro/simp", "Equality": equality}
        checks.extend([
            ("validate_input", {"capability": "math-formalize", "input": equality}),
            ("validate_input", {"capability": "math-prove", "input": proof}),
            ("validate_input", {"capability": "math-refute", "input": {
                "Path": "witness-one", "Equality": {"Domain": "Nat", "Left": "x", "Right": "0"}}}),
            ("validate_input", {"capability": "math-memory", "input": {"Equality": equality}}),
            ("validate_graph", {"capability": "math-research", "nodes": [
                {"id": "proof", "input": {"Operation": "prove", "Proof": proof}}]}),
        ])
    if a.native_lean_image:
        for capability, native_input, _ in native_checks(a):
            checks.append(("validate_input", {"capability": capability, "input": native_input}))
        checks.append(("validate_graph", {"capability": "math-research", "nodes": [
            {"id": "native", "input": {"Operation": "prove", "Proof": {
                "Path": "simp", "Proposition": "∀ n : ℕ, n + 0 = n"}}}]}))
    if a.sage:
        computation = {"Operation": "cyclic-action", "Args": [7, 2]}
        checks.extend([
            ("validate_input", {"capability": "math-compute", "input": computation}),
            ("validate_graph", {"capability": "math-research", "nodes": [
                {"id": "compute", "input": {"Operation": "compute", "Compute": computation}}]}),
        ])
    return checks


def proof_checks(a):
    if a.math_compute_only:
        return []
    return [
        ("math-prove", {"Path": "intro/simp", "Equality": {
            "Domain": "ZMod", "Modulus": 7, "Left": "x+0", "Right": "x"}}, "proved"),
        ("math-refute", {"Path": "witness-one", "Equality": {
            "Domain": "Nat", "Left": "x", "Right": "0"}}, "refuted"),
    ]


def native_checks(a):
    if not a.native_lean_image:
        return []
    return [
        ("math-formalize", {"Proposition": "∀ n : ℕ, n + 0 = n"}, "unverified"),
        ("math-prove", {"Path": "simp", "Proposition": "∀ (G : Type) [AddCommGroup G] (H : AddSubgroup G), (0 : G) ∈ H"}, "unverified"),
        ("math-refute", {"Path": "decide", "Proposition": "(1 : ℕ) = 0"}, "unverified"),
    ]


def run(a):
    if os.name != "posix":
        raise RuntimeError("Use Linux or WSL for this foreground deployment")
    import fcntl
    os.umask(0o077)
    env = dict(os.environ)
    # Do not inherit credentials or transport overrides from a previous service.
    env = {k: v for k, v in env.items() if not k.startswith("STEPHARBOR_")}
    shared.command("go")
    if a.sage and not shutil.which("sage", path=env.get("PATH")):
        raise RuntimeError("Install SageMath explicitly first")
    if not a.math_compute_only:
        if a.prepare:
            shared.prepare_lean(env, "research", project=a.lean_project)
        else:
            env["PATH"] = str(Path.home() / ".elan/bin") + os.pathsep + env.get("PATH", "")
            if not shutil.which("lake", path=env["PATH"]):
                raise RuntimeError("Lean lake missing; use --prepare or prepare Lean first")
            if not ((a.lean_project or EXAMPLE / "lean") / "lake-manifest.json").is_file():
                raise RuntimeError("Lean project is not initialized; rerun with --prepare to initialize Mathlib")
    base = a.state_dir.expanduser().absolute()
    base.mkdir(mode=0o700, parents=True, exist_ok=True)
    cloudflare.private(base, directory=True)
    directory = base / a.id
    directory.mkdir(mode=0o700, exist_ok=True)
    cloudflare.private(directory, directory=True)
    fd = os.open(directory / "deploy.lock", os.O_RDWR | os.O_CREAT | os.O_NOFOLLOW, 0o600)
    with os.fdopen(fd, "r+") as lock:
        try:
            fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        except BlockingIOError:
            raise RuntimeError("This service ID is already running") from None
        for port in (a.service_port, a.port):
            assert_available(port)
        internal = load_token(directory / "internal.token")
        remote = load_token(directory / "remote.token")
        if internal == remote:
            raise ValueError("internal and remote tokens must differ")
        backend = directory / "math-service"
        bridge = directory / "mcp-bridge"
        # Build directly executable binaries so termination reaches the real service,
        # not an intermediate go run process.
        shared.execute(["go", "build", "-o", backend, "./examples/math-discovery"], env=env)
        shared.execute(["go", "build", "-o", bridge, "."], cwd=ROOT / "plugins/mcp", env=env)
        tunnel_cmd = None
        tunnel_env = dict(env, STEPHARBOR_MCP_TOKEN=remote)
        if a.tunnel:
            tunnel_cmd = [sys.executable, str(ROOT / "scripts/deploy-cloudflare.py"),
                          "--tunnel", a.tunnel, "--hostname", a.hostname,
                          "--port", str(a.port)]
            if a.credentials:
                tunnel_cmd += ["--credentials", a.credentials]
            shared.execute(tunnel_cmd + ["--prepare-only"], env=tunnel_env)
        children = []
        try:
            def start(name, cmd, child_env):
                children.append((name, subprocess.Popen(cmd, cwd=ROOT, env=child_env,
                                                       start_new_session=True)))
            start("math service", service_args(a, backend, directory),
                  dict(env, STEPHARBOR_TOKEN=internal, **({"STEPHARBOR_NATIVE_LEAN_IMAGE": a.native_lean_image} if a.native_lean_image else {})))
            start("MCP bridge", [str(bridge)], dict(env, STEPHARBOR_TOKEN=internal,
                  STEPHARBOR_URL=f"http://127.0.0.1:{a.service_port}",
                  STEPHARBOR_MCP_TRANSPORT="http", STEPHARBOR_MCP_LISTEN=f"127.0.0.1:{a.port}",
                  STEPHARBOR_MCP_TOKEN=remote))
            capabilities = ["math-catalog", "math-research"]
            if a.sage:
                capabilities.append("math-compute")
            if not a.math_compute_only:
                capabilities += ["math-proof-catalog", "math-formalize", "math-prove", "math-refute", "math-memory"]
            checks = validation_checks(a)
            wait_for(lambda: cloudflare.probe(a.port, remote, capabilities=capabilities,
                                               validations=checks), children, seconds=900 if a.native_lean_image and a.lean_session else 300 if a.native_lean_image or a.lean_session else 90)
            proofs = proof_checks(a)
            native = native_checks(a)
            if native:
                # The experimental isolated mode must pass its real replay
                # checks before advertising the service. Never downgrade it.
                cloudflare.probe(a.port, remote, capabilities=capabilities, native_checks=native)
                ensure_alive(children)
            url = f"http://127.0.0.1:{a.port}/mcp"
            if tunnel_cmd:
                start("Cloudflare tunnel", tunnel_cmd, tunnel_env)
                wait_for(lambda: cloudflare.probe(443, remote, hostname=a.hostname.lower(),
                                                   capabilities=capabilities, validations=checks), children)
                url = f"https://{a.hostname.lower()}/mcp"
            print(json.dumps({"client": a.client, "name": "StepHarbor", "transport": "streamable-http",
                  "url": url, "header": "Authorization", "value": "Bearer <remote.token contents>",
                  "token_file": str(directory / "remote.token"), "database": str(directory / "math-tools.db"),
                  "capabilities": capabilities, "preflight": "passed",
                  "typed_input_preflight": "passed", "proof_execution": "pending" if proofs else "not applicable",
                  "native_replay_preflight": "passed (unverified)" if native else "not enabled",
                  "client_compatibility": "not yet verified"}, ensure_ascii=False, indent=2), flush=True)
            if proofs:
                # Service readiness and proof health are independent. Publish
                # the connection first; the existing workers remain available
                # during this one-shot health check. Never resubmit on failure.
                try:
                    cloudflare.probe(a.port, remote, capabilities=capabilities, proof_checks=proofs)
                except cloudflare.ProofSmokeError as exc:
                    ensure_alive(children)
                    shared.log(f"Lean proof health: degraded; MCP service remains available: {exc}")
                else:
                    ensure_alive(children)
                    shared.log("Lean proof health: passed")
            while True:
                ensure_alive(children)
                time.sleep(1)
        finally:
            stop(children)


def main(argv=None):
    a = arguments(argv)
    def interrupted(signum, frame):
        raise KeyboardInterrupt
    previous = signal.signal(signal.SIGTERM, interrupted)
    try:
        run(a)
    except KeyboardInterrupt:
        shared.log("MCP deployment stopped; persisted database retained")
        return 0
    except (OSError, ValueError, RuntimeError, subprocess.SubprocessError) as exc:
        shared.log("MCP deployment failed: " + str(exc))
        return 1
    finally:
        signal.signal(signal.SIGTERM, previous)
    return 0
