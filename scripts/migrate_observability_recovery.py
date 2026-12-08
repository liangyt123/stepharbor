#!/usr/bin/env python3
"""Extract optional observability and recovery HTTP adapters without changing retry semantics."""
import json
import re
import subprocess
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
MODULE = "github.com/liangyt123/stepharbor"

def read(p):
    return (ROOT / p).read_text(encoding="utf-8")

def run(*args):
    print("$", " ".join(args), flush=True)
    subprocess.run(args, cwd=ROOT, check=True)

def output(*args):
    return subprocess.check_output(args, cwd=ROOT, text=True).strip()

def require(ok, msg):
    if not ok:
        raise RuntimeError(msg)

def main():
    require(sys.version_info >= (3, 10), "Use Python 3.11")
    require(MODULE in read("go.mod"), "Not StepHarbor")
    require(output("git", "branch", "--show-current") not in ("", "main", "master"), "Use feature branch")
    require(not (ROOT / "plugins/observability").exists(), "Observability already migrated")
    require(not (ROOT / "plugins/recovery").exists(), "Recovery already migrated")
    paths = output("git", "ls-files").splitlines()
    edits = {}
    moves = {
        "src/metrics/prometheus.go": "plugins/observability/prometheus/prometheus.go",
        "src/diagnostics/http.go": "plugins/observability/pprof/http.go",
        "src/recovery/http.go": "plugins/recovery/http/handler.go",
    }
    # Metrics consumers can retain a local package alias. No old import path
    # shim is installed. Tracing is already provider-neutral and stays core.
    metrics = read("src/metrics/prometheus.go")
    require("package metrics\n" in metrics, "Metrics source changed")
    edits[moves["src/metrics/prometheus.go"]] = metrics.replace("package metrics\n", "package prometheus\n", 1).replace("// Package metrics ", "// Package prometheus ", 1)
    diag = read("src/diagnostics/http.go")
    require("package diagnostics\n" in diag, "Diagnostics source changed")
    # Avoid package name collision with net/http/pprof.
    edits[moves["src/diagnostics/http.go"]] = diag.replace("package diagnostics\n", "package runtimeprofile\n", 1).replace("// Package diagnostics ", "// Package runtimeprofile ", 1)
    rec = read("src/recovery/http.go")
    require("func HTTPHandler(manager Manager," in rec, "Recovery HTTP source changed")
    rec = rec.replace("package recovery\n", "package recoveryhttp\n", 1)
    rec = rec.replace('import (\n', 'import (\n\t"' + MODULE + '/src/recovery"\n', 1)
    rec = rec.replace("func HTTPHandler(manager Manager,", "func HTTPHandler(manager recovery.Manager,", 1)
    edits[moves["src/recovery/http.go"]] = rec
    # Move any same-package tests with the implementation. Reject mixed or
    # unfamiliar test layouts rather than guessing at a package split.
    for p in paths:
        if p in moves:
            continue
        if re.fullmatch(r"src/(metrics|diagnostics)/[^/]+_test\.go", p):
            old = p.split("/")[1]
            new = "prometheus" if old == "metrics" else "runtimeprofile"
            dest = "plugins/observability/" + ("prometheus" if old == "metrics" else "pprof") + "/" + Path(p).name
            s = read(p)
            s = re.sub(r"(?m)^package " + old + r"(_test)?$", lambda m: "package " + new + (m.group(1) or ""), s)
            edits[dest] = s
            moves[p] = dest
    for p in paths:
        if not p.endswith(".go") or p in moves:
            continue
        s = read(p)
        original = s
        for old, dest, alias in (
            ("src/metrics", "plugins/observability/prometheus", "metrics"),
            ("src/diagnostics", "plugins/observability/pprof", "diagnostics"),
        ):
            pattern = r'(?m)^([ \t]*)(?:(\w+|[._])\s+)?"' + re.escape(MODULE + "/" + old) + r'"'
            if re.search(pattern, s):
                require(not (p.startswith(("src/", "internal/")) or "/" not in p)
                        or p.endswith("_test.go") or p == "storage.go",
                        "Core adapter dependency requires explicit injection: " + p)
                s = re.sub(pattern, lambda m: m.group(1) + (m.group(2) or alias) + ' "' + MODULE + "/" + dest + '"', s)
        pattern = r'(?m)^([ \t]*)(?:(\w+)\s+)?"' + re.escape(MODULE + "/src/recovery") + r'"'
        m = re.search(pattern, s)
        if m:
            alias = m.group(2) or "recovery"
            call = r"\b" + re.escape(alias) + r"\.HTTPHandler\b"
            if re.search(call, s):
                require(not (p.startswith(("src/", "internal/")) or "/" not in p)
                        or p.endswith("_test.go") or p == "storage.go",
                        "Core recovery HTTP dependency requires explicit injection: " + p)
                s = re.sub(call, "recoveryhttp.HTTPHandler", s)
                s = re.sub(pattern, lambda x: x.group(0) + '\n\t recoveryhttp "' + MODULE + '/plugins/recovery/http"', s, count=1)
                if not re.search(r"\b" + re.escape(alias) + r"\.", s):
                    s = re.sub(pattern + r"\n", "", s)
        if p.startswith("src/recovery/") and re.search(r"\bHTTPHandler\(", s):
            require(False, "Review same-package recovery HTTP consumer: " + p)
        if s != original:
            edits[p] = s
    # Update moved same-package tests' external import paths.
    for p in list(edits):
        if p.startswith("plugins/observability/") and p.endswith("_test.go"):
            s = edits[p]
            for old, dest, alias in (
                ("src/metrics", "plugins/observability/prometheus", "metrics"),
                ("src/diagnostics", "plugins/observability/pprof", "diagnostics"),
            ):
                pattern = r'(?m)^([ \t]*)(?:(\w+|[._])\s+)?"' + re.escape(MODULE + "/" + old) + r'"'
                s = re.sub(pattern, lambda m: m.group(1) + (m.group(2) or alias) + ' "' + MODULE + "/" + dest + '"', s)
            edits[p] = s
    data = json.loads(read("src/capabilities.json"))
    data["core"] = [e for e in data["core"] if e["package"] not in ("src/metrics", "src/diagnostics")]
    for e in data["core"]:
        if e["package"] == "src/recovery":
            e["sources"] = [p for p in e["sources"] if p != "src/recovery/http.go"]
            e["apis"] = [a for a in e["apis"] if a != "HTTPHandler"]
            e["description"] = "Durable retry decisions, permanent error classification and failed-job replay contract"
    edits["src/capabilities.json"] = json.dumps(data, ensure_ascii=False, indent=2) + "\n"
    for name, description, capabilities, keywords in (
        ("observability", "Optional Prometheus metrics and Go runtime profiling adapters",
         ["prometheus-metrics", "runtime-profiling"], ["metrics", "prometheus", "pprof", "diagnostics", "监控"]),
        ("recovery", "Optional HTTP transport for failed-job listing and replay",
         ["recovery-http", "failed-job-admin"], ["recovery", "retry", "replay", "http", "恢复"]),
    ):
        edits["plugins/" + name + "/capability.json"] = json.dumps({
            "description": description, "status": "active",
            "capabilities": capabilities, "keywords": keywords}, ensure_ascii=False, indent=2) + "\n"
    edits["plugins/observability/README.md"] = """# Observability adapters

Prometheus text exposition and duration histograms: import
plugins/observability/prometheus. Go runtime profiles: import
plugins/observability/pprof (package runtimeprofile). Configure the profiling
listener explicitly and restrict access. Runtime observations and provider-neutral
tracing remain in core. Existing metric names and profiling routes are unchanged.
"""
    edits["plugins/recovery/README.md"] = """# Recovery HTTP adapter

Import plugins/recovery/http (package recoveryhttp) to expose the failed-job
listing and replay endpoints. Authorization remains mandatory. Retry decisions,
attempt limits, permanent error semantics and the recovery manager stay in
src/recovery. No changes to queue persistence or replay semantics.
"""
    for p in paths:
        if p in moves or p in edits or not p.endswith((".md", ".yml", ".yaml")):
            continue
        s = read(p)
        changed = s
        for old, dest in (
            ("src/metrics/prometheus.go", moves["src/metrics/prometheus.go"]),
            ("src/diagnostics/http.go", moves["src/diagnostics/http.go"]),
            ("src/recovery/http.go", moves["src/recovery/http.go"]),
            ("src/metrics", "plugins/observability/prometheus"),
            ("src/diagnostics", "plugins/observability/pprof"),
        ):
            changed = changed.replace(old, dest)
        if changed != s:
            edits[p] = changed
    print("Moves:\n" + "\n".join(a + " -> " + b for a,b in sorted(moves.items())))
    print("Updates:\n" + "\n".join(sorted(edits)))
    if "--inspect" in sys.argv:
        return
    require(not output("git", "status", "--porcelain"), "Use a clean worktree")
    for p,s in edits.items():
        dest = ROOT / p
        dest.parent.mkdir(parents=True, exist_ok=True)
        dest.write_text(s, encoding="utf-8")
    for p in moves:
        (ROOT / p).unlink()
    run("gofmt", "-w", *[p for p in edits if p.endswith(".go")])
    run(sys.executable, "scripts/plugin_catalog.py", "--write")
    run("go", "test", "-count=1", "./src/recovery/...", "./plugins/recovery/...", "./plugins/observability/...")
    run("go", "test", "-run", "^$", "./...")
    run("go", "vet", "./plugins/recovery/...", "./plugins/observability/...")
    run("git", "diff", "--check")
    run("git", "status", "--short")
    print("No commit or push performed.")

if __name__ == "__main__":
    main()
