"""Inventory changed files between exact Git revisions; not a semantic verdict."""
import argparse
import json
import re
import subprocess


def git(*args):
    return subprocess.check_output(["git", *args])


def revision(value):
    if not re.fullmatch(r"[0-9a-f]{40}|HEAD", value):
        raise ValueError("expected a full commit SHA or HEAD")
    return git("rev-parse", "--verify", value + "^{commit}").decode().strip()


def classify(path):
    categories = set()
    if path.endswith(("/go.mod", "/go.sum")) or path in ("go.mod", "go.sum"):
        categories.add("dependencies")
    if path.endswith(".go") and not path.endswith("_test.go"):
        if "/" not in path or path.startswith(("src/", "plugins/")):
            categories.add("public_api_review")
        if "/" not in path or path.startswith(("src/", "plugins/", "internal/")):
            categories.add("runtime_behavior_review")
        if path.startswith(("plugins/storage/", "plugins/codec/", "plugins/executor/", "src/queue/", "src/codec/", "src/workflow/", "src/dag/", "internal/")) or "/" not in path:
            categories.add("persistence_review")
    if path.startswith((".agents/", ".githooks/", "cmd/stepharbor/")) or path == "AGENTS.md":
        categories.add("agent_cli_review")
    if path.startswith((".github/", "scripts/", "deploy/", ".agents/", ".githooks/")) or path in ("SECURITY.md", "AGENTS.md"):
        categories.add("security_release_review")
    if path.startswith(("testdata/", "tests/")) or path.endswith("_test.go"):
        categories.add("test_review")
    if path.endswith(".md") or path.startswith("website/"):
        categories.add("documentation")
    return sorted(categories or {"other"})


def report(base, target):
    old, new = revision(base), revision(target)
    subprocess.run(["git", "merge-base", "--is-ancestor", old, new], check=True)
    raw = git("diff", "--name-only", "--no-renames", "-z", old, new, "--")
    groups = {}
    for item in raw.split(b"\0"):
        if not item:
            continue
        path = item.decode("utf-8", errors="surrogateescape")
        for category in classify(path):
            groups.setdefault(category, []).append(path)
    return {
        "schema": 1,
        "baseline": old,
        "target": new,
        "assessment": "review_required",
        "note": "File inventory only. No category proves semantic compatibility or safety.",
        "categories": {name: sorted(paths) for name, paths in sorted(groups.items())},
    }


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("baseline")
    parser.add_argument("target")
    args = parser.parse_args()
    try:
        print(json.dumps(report(args.baseline, args.target), indent=2, sort_keys=True))
    except (ValueError, subprocess.CalledProcessError, OSError) as exc:
        parser.exit(1, f"upgrade inventory failed: {exc}\n")
