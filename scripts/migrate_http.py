#!/usr/bin/env python3
"""Extract the optional Gin transport; keep standard HTTP infrastructure in core."""
import json
import re
import subprocess
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
MODULE = "github.com/liangyt123/stepharbor"
OLD = "src/httpkit/gin.go"
NEW = "plugins/http/gin/router.go"
API = ("NewGinRouter", "RegisterHTTP", "BearerOwner", "WriteError")

def read(p):
    return (ROOT / p).read_text(encoding="utf-8")

def output(*args):
    return subprocess.check_output(args, cwd=ROOT, text=True).strip()

def run(*args):
    print("$", " ".join(args), flush=True)
    subprocess.run(args, cwd=ROOT, check=True)

def require(ok, message):
    if not ok:
        raise RuntimeError(message)

def main():
    require(sys.version_info >= (3, 10), "Use Python 3.11")
    require(MODULE in read("go.mod"), "Not StepHarbor")
    require(output("git", "branch", "--show-current") not in ("", "main", "master"), "Use feature branch")
    require(not (ROOT / "plugins/http").exists(), "HTTP plugin already exists")
    source = read(OLD)
    require(source.startswith("package httpkit\n"), "Unexpected Gin source")
    for name in API:
        require("func " + name + "(" in source, "Missing Gin API: " + name)
    edits = {NEW: source.replace("package httpkit\n", "package ginadapter\n", 1)}
    paths = output("git", "ls-files").splitlines()
    old_import = MODULE + "/src/httpkit"
    new_import = MODULE + "/plugins/http/gin"
    imp = r'(?m)^([ \t]*)(?:(\w+|[._])\s+)?"' + re.escape(old_import) + r'"'
    api = "(?:" + "|".join(API) + ")"
    for p in paths:
        if p == OLD or not p.endswith(".go"):
            continue
        s = read(p)
        m = re.search(imp, s)
        if p.startswith("src/httpkit/"):
            # There are no unqualified Gin calls in the existing generic
            # HTTP implementation. Fail before writing on new coupling.
            require(not re.search(r"\b" + api + r"\s*\(", s),
                    "Review same-package Gin call: " + p)
        if not m:
            continue
        alias = m.group(2) or "httpkit"
        require(alias not in (".", "_"), "Review unusual HTTP import: " + p)
        call = r"\b" + re.escape(alias) + r"\.(" + "|".join(API) + r")\b"
        if not re.search(call, s):
            continue
        require(not (p.startswith(("src/", "internal/")) or "/" not in p)
                or p.endswith("_test.go") or p == "storage.go",
                "Core must not import Gin adapter: " + p)
        require(not re.search(r"\bginadapter\.", s), "Adapter alias conflict: " + p)
        s = re.sub(call, r"ginadapter.\1", s)
        if re.search(r"\b" + re.escape(alias) + r"\.", s):
            s = re.sub(imp, lambda x: x.group(0) + '\n\tginadapter "' + new_import + '"', s, count=1)
        else:
            s = re.sub(imp, lambda x: x.group(1) + 'ginadapter "' + new_import + '"', s, count=1)
        edits[p] = s
    # Refuse direct Gin dependencies in any remaining core package.
    for p in paths:
        if p == OLD or not p.endswith(".go") or p.endswith("_test.go"):
            continue
        if p.startswith("src/") and '"github.com/gin-gonic/gin"' in edits.get(p, read(p)):
            raise RuntimeError("Remaining core Gin import: " + p)
    core = json.loads(read("src/capabilities.json"))
    entry = next(e for e in core["core"] if e["package"] == "src/httpkit")
    entry["sources"] = [p for p in entry["sources"] if p != OLD]
    entry["apis"] = [name for name in entry["apis"] if name not in API]
    edits["src/capabilities.json"] = json.dumps(core, ensure_ascii=False, indent=2) + "\n"
    edits["plugins/http/capability.json"] = json.dumps({
        "description": "Optional Gin router and standard HTTP handler bridge",
        "status": "active", "capabilities": ["gin-router", "http-handler-bridge"],
        "keywords": ["gin", "http", "router", "transport", "路由"]
    }, ensure_ascii=False, indent=2) + "\n"
    edits["plugins/http/README.md"] = """# HTTP adapters

The standard-library HTTP server, authentication, bounded JSON client and
handler contracts remain in src/httpkit. Import plugins/http/gin (package
ginadapter) only when an application chooses Gin. The router, recovery,
404/405 handling, header parsing and JSON error format are unchanged.
Other transports can mount standard net/http handlers independently.
"""
    edits["plugins/http/gin/router_test.go"] = """package ginadapter

import (
    "net/http"
    "net/http/httptest"
    "testing"
)

func TestRouterContract(t *testing.T) {
    router := NewGinRouter()
    RegisterHTTP(router, http.MethodGet, "/ok", func(w http.ResponseWriter, r *http.Request) {
        w.WriteHeader(http.StatusNoContent)
    })
    for _, tc := range []struct {
        method, path string
        status int
    }{
        {http.MethodGet, "/ok", http.StatusNoContent},
        {http.MethodPost, "/ok", http.StatusMethodNotAllowed},
        {http.MethodGet, "/missing", http.StatusNotFound},
    } {
        w := httptest.NewRecorder()
        router.ServeHTTP(w, httptest.NewRequest(tc.method, tc.path, nil))
        if w.Code != tc.status {
            t.Fatalf("%s %s: got %d want %d", tc.method, tc.path, w.Code, tc.status)
        }
    }
}
"""
    for p in paths:
        if not p.endswith(".md") or p in edits:
            continue
        s = read(p)
        changed = s.replace(OLD, NEW)
        for name in API:
            changed = changed.replace("httpkit." + name, "ginadapter." + name)
        if changed != s:
            edits[p] = changed
    print("Move:", OLD, "->", NEW)
    print("Updates:\n" + "\n".join(sorted(edits)))
    if "--inspect" in sys.argv:
        return
    require(not output("git", "status", "--porcelain"), "Use clean worktree")
    for p,s in edits.items():
        dest = ROOT / p
        dest.parent.mkdir(parents=True, exist_ok=True)
        dest.write_text(s, encoding="utf-8")
    (ROOT / OLD).unlink()
    run("gofmt", "-w", *[p for p in edits if p.endswith(".go")])
    run(sys.executable, "scripts/plugin_catalog.py", "--write")
    run("go", "test", "-count=1", "./src/httpkit/...", "./plugins/http/...")
    run("go", "test", "-run", "^$", "./...")
    run("go", "vet", "./src/httpkit/...", "./plugins/http/...")
    run("git", "diff", "--check")
    run("git", "status", "--short")
    print("No commit or push performed.")

if __name__ == "__main__":
    main()
