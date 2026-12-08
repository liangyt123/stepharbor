#!/usr/bin/env python3
"""Phase 1 of codec extraction: move the independent vector implementation.

The durable record codec is intentionally NOT moved by this phase. Its default
wire format and all readers must be migrated together using explicit injection.
Use --inspect for the full repository reference inventory without edits.
No staging, committing, pushing, or resetting is performed.
"""
import argparse
import json
import re
import shutil
import subprocess
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
MODULE = "github.com/liangyt123/stepharbor"
CORE_IMPORT = MODULE + "/src/codec"
VECTOR_IMPORT = MODULE + "/plugins/codec/vector"
VECTOR_FILES = ("float32.go", "float32_test.go")
VECTOR_SYMBOLS = (
    "EncodeFloat32LE", "DecodeFloat32LE",
    "EncodeBase64Float32", "DecodeBase64Float32",
    "EncodeCompactFloat32", "DecodeCompactFloat32",
)
VECTOR_PATTERN = "|".join(VECTOR_SYMBOLS)
IMPORT_LINE = re.compile(
    r'(?m)^([ \t]*)(?:(import)[ \t]+)?(?:(\w+|[._])[ \t]+)?"'
    + re.escape(CORE_IMPORT) + r'"([ \t]*(?://[^\n]*)?)$'
)


def run(*args):
    print("$", " ".join(args), flush=True)
    subprocess.run(args, cwd=ROOT, check=True)


def output(*args):
    return subprocess.check_output(args, cwd=ROOT, text=True).strip()


def read(path):
    return path.read_text(encoding="utf-8")


def write(path, data):
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(data, encoding="utf-8")


def tracked():
    raw = subprocess.check_output(["git", "ls-files", "-z"], cwd=ROOT)
    return [ROOT / n for n in raw.decode().split("\0")
            if n and (ROOT / n).is_file() and not (ROOT / n).is_symlink()]


def rel(path):
    return path.relative_to(ROOT).as_posix()


def boundary(path):
    name = rel(path)
    return name.startswith(("src/", "internal/")) or "/" not in name


def inventory(paths):
    print("\n=== Codec references ===")
    for path in paths:
        if path.suffix != ".go":
            continue
        text = read(path)
        if CORE_IMPORT not in text and VECTOR_IMPORT not in text:
            continue
        print(rel(path))
        aliases = {"codec", "vectorcodec"}
        for match in IMPORT_LINE.finditer(text):
            aliases.add(match.group(3) or "codec")
        for number, line in enumerate(text.splitlines(), 1):
            if any(re.search(r"\b" + re.escape(alias) + r"\.", line)
                   for alias in aliases):
                print("  {}: {}".format(number, line.strip()))
    print("\nRecordOptions, Marshal, and UnmarshalRecord remain in src/codec.")
    print("Use this inventory to design the next injection change.")


def rewrite_go(path, text):
    if CORE_IMPORT not in text:
        return text
    matches = list(IMPORT_LINE.finditer(text))
    if len(matches) != 1:
        raise RuntimeError("Review nonstandard codec import: " + rel(path))
    match = matches[0]
    indent, standalone, alias, suffix = match.groups()
    alias = alias or "codec"
    if alias in (".", "_"):
        raise RuntimeError("Review dot/blank codec import: " + rel(path))
    selector = re.compile(r"\b" + re.escape(alias) + r"\.(" + VECTOR_PATTERN + r")\b")
    if not selector.search(text):
        return text
    if boundary(path):
        raise RuntimeError("Vector codec is used by core; inject first: " + rel(path))
    if VECTOR_IMPORT in text or re.search(r"\bvectorcodec\b", text):
        raise RuntimeError("Review vectorcodec import/name collision: " + rel(path))

    before = text[:match.start()]
    after = text[match.end():]
    before = selector.sub(lambda m: "vectorcodec." + m.group(1), before)
    after = selector.sub(lambda m: "vectorcodec." + m.group(1), after)
    keep_core = re.search(r"\b" + re.escape(alias) + r"\.", before + after) is not None
    new_import = 'vectorcodec "' + VECTOR_IMPORT + '"'
    if standalone:
        replacement = ("import (\n\t" + match.group(0).strip()[7:]
                       + "\n\t" + new_import + "\n)") if keep_core else "import " + new_import
    else:
        replacement = (match.group(0) + "\n" + indent + new_import
                       if keep_core else indent + new_import + suffix)
    return before + replacement + after


def preflight(paths):
    if sys.version_info < (3, 9):
        raise RuntimeError("Python 3.9+ is required by plugin_catalog.py; use the 3.11 environment")
    if output("git", "branch", "--show-current") in ("", "main", "master"):
        raise RuntimeError("Run on the feature branch")
    if output("git", "status", "--porcelain"):
        raise RuntimeError("Use a clean worktree; preserve any existing changes first")
    for tool in ("go", "gofmt"):
        if not shutil.which(tool):
            raise RuntimeError(tool + " is required")
    if (ROOT / "plugins/codec").exists():
        raise RuntimeError("plugins/codec already exists; inspect before re-running")
    for name in VECTOR_FILES:
        if not (ROOT / "src/codec" / name).is_file():
            raise RuntimeError("Missing vector source: " + name)

    # Plan every source edit before writing anything. Never insert a plugin
    # dependency into src/internal or the root application package.
    edits = {}
    for path in paths:
        if path.suffix != ".go" or path.parent == ROOT / "src/codec":
            continue
        original = read(path)
        updated = rewrite_go(path, original)
        if updated != original:
            edits[path] = updated

    # Source paths (not the entire src/codec namespace) change.
    for path in paths:
        if path.suffix not in {".md", ".json", ".yml", ".yaml", ".sh"}:
            continue
        original = updated = read(path)
        for name in VECTOR_FILES:
            updated = updated.replace("src/codec/" + name, "plugins/codec/vector/" + name)
        if updated != original:
            edits[path] = updated

    index = ROOT / "src/capabilities.json"
    data = json.loads(edits.get(index, read(index)))

    def clean(node):
        if isinstance(node, dict):
            if node.get("package") == "src/codec":
                node["description"] = "Typed codec contract and default durable record encoding"
                if "sources" in node:
                    node["sources"] = [p for p in node["sources"]
                                       if not p.startswith("plugins/codec/")]
            for value in node.values():
                clean(value)
        elif isinstance(node, list):
            for value in node:
                clean(value)
    clean(data)
    edits[index] = json.dumps(data, ensure_ascii=False, indent=2) + "\n"
    return edits


def apply(paths):
    edits = preflight(paths)
    dest = ROOT / "plugins/codec/vector"
    for name in VECTOR_FILES:
        source = ROOT / "src/codec" / name
        content = read(source)
        if not content.startswith("package codec\n"):
            raise RuntimeError("Unexpected vector package: " + name)
        edits[dest / name] = content.replace("package codec\n", "package vector\n", 1)

    print("\n=== Planned changes ===")
    for path in sorted(edits):
        print(rel(path))
    for path, content in edits.items():
        write(path, content)
    for name in VECTOR_FILES:
        (ROOT / "src/codec" / name).unlink()
    write(ROOT / "plugins/codec/capability.json", json.dumps({
        "description": "Independent float32 vector serialization adapters",
        "status": "active",
        "capabilities": ["vector-encoding", "float32-encoding", "sparse-vector-encoding"],
        "keywords": ["codec", "float32", "vector", "base64", "encoding", "编码", "向量"],
    }, ensure_ascii=False, indent=2) + "\n")
    write(ROOT / "plugins/codec/README.md",
          "# Codec adapters\n\n"
          "The vector adapter implements little-endian Float32, Base64, "
          "and compact dense/sparse records. Wire formats are unchanged.\n\n"
          "The default durable record codec remains in src/codec until "
          "workflow and result readers support explicit codec injection.\n")
    gofiles = [rel(p) for p in edits if p.suffix == ".go"]
    for i in range(0, len(gofiles), 100):
        run("gofmt", "-w", *gofiles[i:i+100])
    run(sys.executable, "scripts/plugin_catalog.py", "--write")
    run("go", "test", "-count=1", "./plugins/codec/...")
    run("go", "test", "-run", "^$", "./...")
    run("git", "diff", "--check")
    run("git", "status", "--short")
    print("\nPhase 1 complete if all checks above passed. No commit or push performed.")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--inspect", action="store_true", help="print references without modifying files")
    args = parser.parse_args()
    if MODULE not in read(ROOT / "go.mod"):
        raise RuntimeError("Not the StepHarbor repository")
    paths = tracked()
    inventory(paths)
    if not args.inspect:
        apply(paths)


if __name__ == "__main__":
    main()
