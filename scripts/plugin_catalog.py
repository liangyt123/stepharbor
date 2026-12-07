#!/usr/bin/env python3
"""Build/discover plugin capabilities; check the exact staged inventory."""
import argparse
import json
from pathlib import Path
import re
import subprocess
import sys

CATALOG = "plugins/catalog.json"
FIELDS = {"description", "status", "capabilities", "keywords"}
NAME = re.compile(r"[a-z][a-z0-9-]*")
MAX_METADATA = 16384


def git(*args):
    return subprocess.check_output(["git", *args])


def paths(staged):
    if staged:
        result = {}
        for raw in git("ls-files", "--stage", "-z", "--", "plugins").split(b"\0"):
            if not raw:
                continue
            info, name = raw.decode("utf-8").split("\t", 1)
            mode, _, stage = info.split()
            if stage != "0" or name in result:
                raise ValueError(f"unmerged plugin path: {name}")
            result[name] = mode
        return result
    result = {}
    for raw in git("ls-files", "--cached", "--others", "--exclude-standard", "-z",
                   "--", "plugins").split(b"\0"):
        if not raw:
            continue
        name = raw.decode("utf-8")
        p = Path(name)
        if p.is_symlink():
            result[name] = "120000"
        elif p.is_file():
            result[name] = "100644"
    return result


def read_regular(name, inventory, staged, limit=None):
    if inventory.get(name) not in ("100644", "100755"):
        raise ValueError(f"missing regular tracked file: {name}")
    if staged:
        raw = git("show", ":" + name)
    else:
        p = Path(name)
        if not p.resolve().is_relative_to(Path.cwd().resolve()):
            raise ValueError(f"file escapes checkout: {name}")
        raw = p.read_bytes()
    if limit is not None and len(raw) > limit:
        raise ValueError(f"metadata too large: {name}")
    return raw


def manifest(name, inventory, staged):
    path = f"plugins/{name}/capability.json"
    entry = json.loads(read_regular(path, inventory, staged, MAX_METADATA))
    if not isinstance(entry, dict) or set(entry) != FIELDS:
        raise ValueError(f"invalid manifest fields: {path}")
    if not isinstance(entry["description"], str) or not entry["description"].strip() or len(entry["description"]) > 300:
        raise ValueError(f"invalid description: {path}")
    if entry["status"] not in ("active", "experimental", "deprecated"):
        raise ValueError(f"invalid status: {path}")
    for field in ("capabilities", "keywords"):
        items = entry[field]
        if (not isinstance(items, list) or not 1 <= len(items) <= 24
                or any(not isinstance(item, str) or not item.strip() or len(item) > 80
                       for item in items)
                or len(set(items)) != len(items)):
            raise ValueError(f"invalid {field}: {path}")
    return entry


def build(staged):
    inventory = paths(staged)
    names = sorted({p.split("/")[1] for p in inventory if len(p.split("/")) > 2})
    plugins = []
    for name in names:
        if not NAME.fullmatch(name):
            raise ValueError(f"invalid plugin directory: {name}")
        base = f"plugins/{name}"
        entry = manifest(name, inventory, staged)
        root_readme = base + "/README.md"
        if not read_regular(root_readme, inventory, staged).strip():
            raise ValueError(f"empty plugin README: {root_readme}")
        members = [p for p in inventory if p.startswith(base + "/")]
        packages = sorted({p.rsplit("/", 1)[0] for p in members
                           if p.endswith(".go") and not p.endswith("_test.go")})
        if not packages:
            raise ValueError(f"no production Go package in {base}; remove stale metadata")
        modules = sorted(p for p in members if p.endswith("/go.mod"))
        docs = sorted(p for p in members if p.endswith(("/README.md", "/SKILL.md")))
        for path in docs + modules:
            if inventory[path] not in ("100644", "100755"):
                raise ValueError(f"invalid documentation/module path: {path}")
        plugins.append({"name": name, "description": entry["description"],
                        "status": entry["status"], "capabilities": entry["capabilities"],
                        "keywords": entry["keywords"], "manifest": base + "/capability.json",
                        "packages": packages, "modules": modules, "documentation": docs})
    return {"version": 1, "plugins": plugins}


def serialize(catalog):
    return (json.dumps(catalog, ensure_ascii=False, indent=2) + "\n").encode("utf-8")


def check_catalog():
    expected = serialize(build(staged=True))
    actual = read_regular(CATALOG, paths(True), True)
    if expected != actual:
        raise ValueError("staged plugin catalog is stale; run python3 scripts/plugin_catalog.py --write and stage the intended changes")
    print("Plugin catalog check passed.")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    mode = parser.add_mutually_exclusive_group(required=True)
    mode.add_argument("--write", action="store_true", help="regenerate catalog from nonignored worktree paths; never stage")
    mode.add_argument("--check", action="store_true", help="verify the Git index")
    mode.add_argument("--find", help="search catalog by capability or keyword")
    args = parser.parse_args()
    try:
        if args.check:
            check_catalog()
        elif args.write:
            raw = serialize(build(staged=False))
            path = Path(CATALOG)
            if path.is_symlink():
                raise ValueError("catalog must be a regular file")
            path.write_bytes(raw)
            print(f"Generated {CATALOG}; review and stage it explicitly.")
        else:
            catalog = json.loads(Path(CATALOG).read_bytes())
            words = args.find.casefold().split()
            if not words:
                raise ValueError("empty capability query")
            hits = []
            for entry in catalog["plugins"]:
                haystack = " ".join([entry["name"], entry["description"],
                                     *entry["capabilities"], *entry["keywords"]]).casefold()
                score = sum(word in haystack for word in words)
                if score:
                    hits.append((-score, entry["name"], entry))
            print(json.dumps([item[2] for item in sorted(hits)], ensure_ascii=False, indent=2))
    except (OSError, ValueError, subprocess.CalledProcessError) as exc:
        print(f"Plugin catalog failed: {exc}", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
