#!/usr/bin/env python3
"""One-off storage migration for PR 43. Run on a clean feature branch.

Does not commit, push, stage, or discard changes. Review the resulting diff.
Requires Go and Python 3; remaining core dependencies are reported, not hidden.
"""
import json
import re
import shutil
import subprocess
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
MODULE = "github.com/liangyt123/stepharbor"
MOVES = {
    "src/queue/gorm": "plugins/storage/gorm",
    "src/queue/redis": "plugins/storage/redis",
    "src/dag/sql": "plugins/storage/dagsql",
}
CORE = {"group.go", "workflow.go"}
SYMBOLS = set("""
Group NewGroup SpawnEffect SupportsSpawn SpawnWait WaitAll WaitAny
WaitFirstSuccess WaitQuorum WaitProgress ErrPending ErrGroupBusy
ErrChildReplay EvaluateJoin TreeLifecycle ScopeStore Scope Store
Decision ReceiptPage ChildResult JoinReader JoinPolicy TransitionSpawner
MaxChildren DecisionReader ReceiptReader RetentionStore ValidGroupID ProgressKey
""".split())


def run(*args):
    print("$", " ".join(args), flush=True)
    subprocess.run(args, cwd=ROOT, check=True)


def output(*args):
    return subprocess.check_output(args, cwd=ROOT, text=True).strip()


def read(path):
    return path.read_text(encoding="utf-8")


def write(path, content):
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(content, encoding="utf-8")


def check():
    if MODULE not in read(ROOT / "go.mod"):
        raise RuntimeError("Not StepHarbor")
    if output("git", "branch", "--show-current") in ("", "main", "master"):
        raise RuntimeError("Use a feature branch")
    if output("git", "status", "--porcelain"):
        raise RuntimeError("Use a clean worktree")
    if not shutil.which("gofmt") or not shutil.which("go"):
        raise RuntimeError("Go and gofmt are required")
    for src, dst in MOVES.items():
        if (ROOT / src).exists() and (ROOT / dst).exists():
            raise RuntimeError("Conflicting destination: " + dst)
    if (ROOT / "plugins/storage/orchestration").exists():
        raise RuntimeError("Orchestration destination already exists")
    if "type TransitionSpawner interface" not in read(ROOT / "src/orchestration/workflow.go"):
        raise RuntimeError("Requires the PR 43 spawn capability refactor")


def files():
    # Include tracked files plus newly moved files, not unrelated build output.
    names = subprocess.check_output(
        ["git", "ls-files", "-z", "--cached", "--others", "--exclude-standard"],
        cwd=ROOT,
    ).decode().split("\0")
    return sorted({ROOT / n for n in names if n and (ROOT / n).is_file()})


def move_packages():
    for src, dst in MOVES.items():
        source, target = ROOT / src, ROOT / dst
        if source.exists():
            target.parent.mkdir(parents=True, exist_ok=True)
            shutil.move(str(source), str(target))
            print(src, "->", dst)


def move_orchestration():
    src = ROOT / "src/orchestration"
    dst = ROOT / "plugins/storage/orchestration"
    dst.mkdir(parents=True)
    for path in sorted(src.glob("*.go")):
        if path.name not in CORE:
            shutil.move(str(path), str(dst / path.name))

    tree = dst / "tree_cancel.go"
    content, count = re.subn(
        r"// TreeLifecycle is the shared root cancellation and recovery contract\.\ntype TreeLifecycle interface \{[\s\S]*?\n\}\n",
        "", read(tree),
    )
    if count != 1:
        raise RuntimeError("Unrecognized TreeLifecycle declaration")
    write(tree, content)
    write(src / "tree_cancel.go", """package orchestration

import "context"

// TreeLifecycle is the root cancellation and recovery contract.
type TreeLifecycle interface {
    CancelTree(context.Context, string, string, string, string) error
    RunTreeRecovery(context.Context, func(error))
}
""")
    group = src / "group.go"
    content = read(group).replace("progressKey(", "ProgressKey(")
    content += """
// ValidGroupID validates the canonical group identifier.
func ValidGroupID(id string) bool {
    return groupIDPattern.MatchString(id)
}
"""
    child = dst / "child_store.go"
    child_content = read(child)
    match = re.search(r'^var ErrChildReplay = errors\.New\(.*\)$', child_content, re.M)
    if not match:
        raise RuntimeError("Unrecognized child replay error")
    content += "\n" + match.group(0) + "\n"
    write(group, content)
    write(child, child_content.replace(match.group(0), "").replace('\t"errors"\n', ""))

    # Temporary dot imports retain the existing same-package test vocabulary.
    # They must be replaced with explicit qualifiers before final acceptance.
    for path in sorted(dst.glob("*.go")):
        content = read(path).replace("groupIDPattern.MatchString(", "ValidGroupID(")
        content = content.replace("progressKey(", "ProgressKey(")
        if any(re.search(r"(?<![\w.])" + symbol + r"\b", content) for symbol in SYMBOLS):
            content = content.replace(
                "package orchestration\n",
                'package orchestration\n\nimport . "' + MODULE + '/src/orchestration"\n',
                1,
            )
        write(path, content)


def rewrite():
    concrete = ("NewSQL", "SQL", "Redis", "ChildStore", "RedisChildStore")
    extensions = {".go", ".md", ".yml", ".yaml", ".json", ".py", ".sh", ".html"}
    for path in files():
        if path.resolve() == Path(__file__).resolve() or path.suffix not in extensions:
            continue
        original = content = read(path)
        for src, dst in MOVES.items():
            content = content.replace(src, dst)
        if path.suffix == ".go" and '"' + MODULE + '/src/orchestration"' in content:
            changed = False
            for symbol in concrete:
                content, count = re.subn(
                    r"\borchestration\." + symbol + r"\b",
                    "storagejoin." + symbol, content,
                )
                changed |= bool(count)
            if changed:
                content, count = re.subn(
                    r"(?m)^import\s*\(",
                    lambda m: m.group(0) + '\n\tstoragejoin "' + MODULE + '/plugins/storage/orchestration"',
                    content, count=1,
                )
                if count != 1:
                    raise RuntimeError("Review import block: " + str(path))
                if not re.search(r"\borchestration\.", content):
                    content = re.sub(r'(?m)^[ \t]*"' + re.escape(MODULE) + r'/src/orchestration"\n', "", content)
        if path.suffix in {".yml", ".yaml", ".sh"}:
            content = content.replace("./src/orchestration ./src/budget",
                                      "./plugins/storage/orchestration ./src/budget")
        if content != original:
            write(path, content)

    index = ROOT / "src/capabilities.json"
    data = json.loads(read(index))

    def clean(node):
        if isinstance(node, dict):
            for key, value in node.items():
                if key == "sources" and isinstance(value, list):
                    node[key] = [v for v in value if not v.startswith("plugins/storage/")]
                else:
                    clean(value)
        elif isinstance(node, list):
            for value in node:
                clean(value)
    clean(data)
    write(index, json.dumps(data, ensure_ascii=False, indent=2) + "\n")


def main():
    check()
    move_packages()
    move_orchestration()
    rewrite()
    paths = [str(p.relative_to(ROOT)) for p in files() if p.suffix == ".go"]
    for i in range(0, len(paths), 100):
        run("gofmt", "-w", *paths[i:i+100])
    run("python3", "scripts/plugin_catalog.py", "--write")
    violations = []
    for path in files():
        rel = path.relative_to(ROOT).as_posix()
        if path.suffix == ".go" and rel != "storage.go" and (
            rel.startswith(("src/", "internal/")) or "/" not in rel
        ) and MODULE + "/plugins/" in read(path):
            violations.append(rel)
    if violations:
        print("Core import boundary violations (review and move adapter-specific code/tests):")
        print("\n".join(violations))
    run("go", "test", "-run", "^$", "./...")
    if violations:
        raise RuntimeError("Core dependency boundary is not clean")
    run("go", "test", "-short", "./...")
    run("go", "vet", "./...")
    run("git", "diff", "--check")
    run("git", "status", "--short")
    print("Review the diff, replace temporary dot imports, then stage and run catalog --check.")
    print("No commit or push was performed.")


if __name__ == "__main__":
    main()
