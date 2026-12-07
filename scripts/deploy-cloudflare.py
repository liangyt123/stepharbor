#!/usr/bin/env python3
"""Configure and run a dedicated locally-managed Cloudflare Tunnel for MCP."""
import argparse
import hashlib
import http.client
import json
import os
from pathlib import Path
import re
import shutil
import stat
import subprocess
import sys
import time
import uuid


def private(path, directory=False):
    info = path.lstat()
    kind = stat.S_ISDIR if directory else stat.S_ISREG
    if not kind(info.st_mode) or info.st_uid != os.getuid() or info.st_mode & 0o077:
        raise ValueError(f"requires a private owned {'directory' if directory else 'file'}: {path}")


def configure(args):
    tunnel = str(uuid.UUID(args.tunnel))
    hostname = args.hostname.lower()
    if len(hostname) > 253 or not re.fullmatch(
        r"(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z](?:[a-z0-9-]{0,61}[a-z0-9])?",
        hostname,
    ):
        raise ValueError("expected a dedicated DNS hostname, not a wildcard or URL")
    if not 1 <= args.port <= 65535:
        raise ValueError("invalid loopback MCP port")
    creds = Path(args.credentials or Path.home() / ".cloudflared" / (tunnel + ".json")).expanduser().absolute()
    private(creds)
    try:
        data = json.loads(creds.read_bytes())
        if str(uuid.UUID(data["TunnelID"])) != tunnel or not data["TunnelSecret"] or not data["AccountTag"]:
            raise ValueError()
    except (ValueError, KeyError, TypeError):
        raise ValueError("credential file does not match the tunnel") from None
    origin = f"127.0.0.1:{args.port}"
    directory = Path(args.config_dir).expanduser().absolute()
    directory.mkdir(mode=0o700, parents=True, exist_ok=True)
    private(directory, directory=True)
    path = directory / (tunnel + ".yml")
    # JSON is valid YAML. Quoting is handled by the standard library.
    payload = (json.dumps({
        "tunnel": tunnel,
        "credentials-file": str(creds),
        "metrics": "127.0.0.1:0",
        "ingress": [
            {"hostname": hostname, "path": "^/mcp$", "service": "http://" + origin,
             "originRequest": {"httpHostHeader": origin}},
            {"service": "http_status:404"},
        ],
    }, indent=2) + "\n").encode()
    try:
        fd = os.open(path, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
    except FileExistsError:
        private(path)
        if path.read_bytes() != payload:
            raise ValueError(f"configuration differs; refusing to overwrite {path}")
    else:
        with os.fdopen(fd, "wb") as output:
            output.write(payload)
    return tunnel, hostname, path


class ProofSmokeError(ValueError):
    """An ordinary proof health check was inconclusive or its job failed.

    Protocol/authentication failures, invalid evidence and native isolation
    checks deliberately do not use this exception.
    """


def proof_diagnostic_cause(raw):
    if not isinstance(raw, str) or not raw:
        return "no diagnostic"
    return next((label for marker, label in (
        ("context deadline exceeded", "context deadline exceeded"),
        ("context canceled", "context canceled"),
        ("database is locked", "database is locked"),
        ("lease lost", "lease lost"),
        ("no such file or directory", "missing file"),
        ("signal: killed", "backend killed"),
        ("out of memory", "out of memory"),
        ("missing or unapproved axiom receipt", "missing or unapproved axiom receipt"),
        ("unsolved goals", "unsolved goals"),
    ) if marker in raw.casefold()), "inspect persisted diagnostics locally")


def probe(port, token, *, hostname=None, capabilities=(), validations=(), proof_checks=(), native_checks=()):
    if hostname and native_checks:
        raise ValueError("native advisory preflight is local only")
    if not re.fullmatch(r"[A-Za-z0-9_-]{32,512}", token):
        raise ValueError("set STEPHARBOR_MCP_TOKEN via private environment configuration")
    if token == os.environ.get("STEPHARBOR_TOKEN"):
        raise ValueError("remote token must differ from the internal token")
    def request(message, authenticated=True, version=None):
        conn = (http.client.HTTPSConnection(hostname, port, timeout=5) if hostname
                else http.client.HTTPConnection("127.0.0.1", port, timeout=5))
        headers = {"Content-Type": "application/json", "Accept": "application/json, text/event-stream"}
        if authenticated:
            headers["Authorization"] = "Bearer " + token
        if version:
            headers["MCP-Protocol-Version"] = version
        try:
            conn.request("POST", "/mcp", json.dumps(message), headers)
            response = conn.getresponse()
            raw = response.read((1 << 20) + 1)
            return response.status, raw
        finally:
            conn.close()
    init = {"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": {
        "protocolVersion": "2025-11-25", "capabilities": {},
        "clientInfo": {"name": "stepharbor-tunnel-preflight", "version": "1"}}}
    status, _ = request(init, False)
    if status != 401:
        raise ValueError("MCP must reject an unauthenticated request with 401")
    status, raw = request(init)
    if status != 200 or len(raw) > 1 << 20:
        raise ValueError("authenticated MCP initialization failed")
    try:
        version = json.loads(raw)["result"]["protocolVersion"]
        if not isinstance(version, str) or not re.fullmatch(r"\d{4}-\d{2}-\d{2}", version):
            raise ValueError()
        status, _ = request({"jsonrpc": "2.0", "method": "notifications/initialized"}, version=version)
        if status not in (200, 202, 204):
            raise ValueError()
        status, raw = request({"jsonrpc": "2.0", "id": 2, "method": "tools/list", "params": {}}, version=version)
        names = {tool["name"] for tool in json.loads(raw)["result"]["tools"]}
        if status != 200 or len(raw) > 1 << 20 or not {"list_workflows", "describe_workflow", "submit_run"} <= names:
            raise ValueError()
        if capabilities:
            status, raw = request({"jsonrpc": "2.0", "id": 3, "method": "tools/call",
                "params": {"name": "list_workflows", "arguments": {}}}, version=version)
            result = json.loads(raw)["result"]
            if status != 200 or len(raw) > 1 << 20 or result.get("isError"):
                raise ValueError()
            body = result["structuredContent"]
            registered = {item["name"] for item in body["data"]}
            if body.get("error") or not set(capabilities) <= registered:
                raise ValueError()
    except (KeyError, ValueError, TypeError):
        raise ValueError("MCP protocol, tool or capability discovery failed") from None
    request_id = 3

    def call_tool(tool, arguments):
        nonlocal request_id
        request_id += 1
        status, raw = request({"jsonrpc": "2.0", "id": request_id, "method": "tools/call",
                               "params": {"name": tool, "arguments": arguments}}, version=version)
        try:
            result = json.loads(raw)["result"]
            body = result["structuredContent"]
            if (status != 200 or len(raw) > 1 << 20 or not isinstance(body, dict)
                    or bool(result.get("isError")) != bool(body.get("error"))):
                raise ValueError()
        except (KeyError, ValueError, TypeError, AttributeError):
            raise ValueError(f"MCP tool response invalid for {tool}") from None
        return body

    for tool, arguments in validations:
        body = call_tool(tool, arguments)
        if body.get("error") or (body.get("data") or {}).get("valid") is not True:
            raise ValueError(f"MCP typed validation failed for {tool}/{arguments['capability']}")

    def proof_failure_detail(args, fault=None):
        # Status is the authoritative durable failure metadata. Never echo
        # arbitrary backend diagnostics, payloads or credentials in deploy logs.
        code = fault.get("code") if isinstance(fault, dict) else None
        details = []
        if fault is not None:
            details.append("fault=" + (code if code in (
                "job_failed", "job_cancelled", "not_found", "interrupted",
                "operation_failed", "binding_changed") else "unknown"))
        try:
            status = call_tool("get_status", args)
            job = (status.get("data") or {}).get("job")
            if status.get("error") or not isinstance(job, dict):
                raise ValueError("status unavailable")
            state = job.get("State")
            if state in ("ready", "running", "done", "failed", "cancelled"):
                details.append("state=" + state)
            attempt = job.get("Attempt")
            if type(attempt) is int and 0 <= attempt <= 1000:
                details.append(f"attempt={attempt}")
            last = job.get("LastError")
            if isinstance(last, str) and last:
                details.append("cause=" + proof_diagnostic_cause(last))
        except (OSError, ValueError, TypeError, AttributeError, http.client.HTTPException):
            details.append("status unavailable")
        return " (" + "; ".join(details) + ")" if details else ""

    # A real proof smoke test is opt-in for callers and only runs on the local
    # authenticated origin in the math deployment. Unique IDs retain receipts.
    for capability, proof_input, expected in (*proof_checks, *native_checks):
        run_id = "preflight-" + uuid.uuid4().hex
        args = {"capability": capability, "run_id": run_id}
        body = call_tool("submit_run", dict(args, input=proof_input))
        if body.get("error") or (body.get("data") or {}).get("accepted") is not True:
            raise ValueError(f"MCP proof smoke submission failed for {capability}/{run_id}")
        # One bounded observation window per proof, independent of the
        # transport timeout and the durable worker's own retry policy.
        deadline = time.monotonic() + 300
        while time.monotonic() < deadline:
            body = call_tool("get_result", args)
            error = body.get("error")
            if error and error.get("code") == "not_ready":
                time.sleep(0.25)
                continue
            if error:
                failure = (ProofSmokeError if expected != "unverified"
                           and isinstance(error, dict)
                           and error.get("code") in ("job_failed", "job_cancelled")
                           else ValueError)
                raise failure(f"MCP proof smoke execution failed for {capability}/{run_id}"
                              + proof_failure_detail(args, error))
            value = (body.get("data") or {}).get("value")
            if not isinstance(value, dict):
                raise ValueError(f"MCP proof smoke invalid result for {capability}/{run_id}")
            receipt = value.get("Proof") or {}
            if not isinstance(receipt, dict):
                raise ValueError(f"MCP proof smoke invalid receipt for {capability}/{run_id}")
            if expected == "unverified":
                native = value.get("Native") or {}
                digest = hashlib.sha256(proof_input["Proposition"].encode("utf-8")).hexdigest()
                formalize = capability == "math-formalize"
                if (value.get("ProofStatus") != "unverified" or receipt or
                        native.get("ProofStatus") != "unverified" or native.get("InputSHA256") != digest or
                        native.get("Status") != ("advisory" if formalize else "experimental") or
                        (not formalize and (native.get("ReplayStatus") != "matched" or
                         native.get("Polarity") != capability.removeprefix("math-") or
                         native.get("Recipe") != proof_input["Path"]))):
                    raise ValueError(f"MCP native advisory smoke mismatch {capability}/{run_id}")
            elif (value.get("ProofStatus") == "unknown" and receipt.get("Status") == "unproved"
                  and not receipt.get("Counterexample") and not value.get("Native")):
                raise ProofSmokeError(f"MCP Lean proof smoke did not certify {capability}/{run_id}"
                                      + " (cause=" + proof_diagnostic_cause(receipt.get("Diagnostic")) + ")")
            elif value.get("ProofStatus") != expected or receipt.get("Status") != "proved":
                raise ValueError(f"MCP Lean proof smoke did not certify {capability}/{run_id}; inconsistent evidence")
            break
        else:
            failure = ProofSmokeError if expected != "unverified" else ValueError
            raise failure(f"MCP proof smoke timed out for {capability}/{run_id}"
                          + proof_failure_detail(args))


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--tunnel", required=True, help="existing dedicated locally-managed tunnel UUID")
    parser.add_argument("--hostname", required=True, help="existing DNS route to this tunnel")
    parser.add_argument("--credentials", help="private tunnel credential JSON; default ~/.cloudflared/<UUID>.json")
    parser.add_argument("--port", type=int, default=8790, help="existing local MCP HTTP port")
    parser.add_argument("--config-dir", default=str(Path.home() / ".config/stepharbor/cloudflare"))
    parser.add_argument("--prepare-only", action="store_true", help="write and validate configuration without starting tunnel")
    args = parser.parse_args()
    try:
        os.umask(0o077)
        binary = shutil.which("cloudflared")
        if not binary:
            raise ValueError("install the official cloudflared client first")
        tunnel, hostname, config = configure(args)
        # Prevent cloudflared from inheriting unrelated tunnel overrides or
        # StepHarbor credentials. It only needs its own credential file.
        env = {k: v for k, v in os.environ.items()
               if not k.startswith(("TUNNEL_", "STEPHARBOR_", "CLOUDFLARED_"))}
        command = [binary, "tunnel", "--config", str(config)]
        subprocess.run(command + ["ingress", "validate"], check=True, env=env, timeout=30)
        if args.prepare_only:
            print(f"Validated config: {config}")
            return 0
        probe(args.port, os.environ.get("STEPHARBOR_MCP_TOKEN", ""))
        print(f"Starting tunnel for https://{hostname}/mcp (local auth and tool discovery verified; public connectivity not yet verified)", flush=True)
        os.execve(binary, command + ["run", tunnel], env)
    except (OSError, ValueError, subprocess.SubprocessError, http.client.HTTPException) as exc:
        print(f"Cloudflare deployment failed: {exc}", file=sys.stderr)
        return 1


if __name__ == "__main__":
    sys.exit(main())
