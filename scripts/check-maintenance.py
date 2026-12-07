#!/usr/bin/env python3
"""Validate staged maintenance obligations and report production change scope."""
import argparse
import json
import re
import subprocess
import sys

from plugin_catalog import check_catalog


LEDGER = "docs/maintenance-retirements.json"
FIELDS = {"id", "status", "scope", "symbols", "reason", "exit_condition",
          "review_trigger", "evidence"}


def git(*args, allowed=(0,)):
    result = subprocess.run(["git", *args], capture_output=True, text=True,
                            encoding="utf-8", errors="replace")
    if result.returncode not in allowed:
        raise ValueError(result.stderr.strip() or "git command failed")
    return result


def check():
    entries = json.loads(git("show", ":" + LEDGER).stdout)
    if not isinstance(entries, list):
        raise ValueError("retirement ledger must be an array")
    ids = set()
    failures = []
    for entry in entries:
        if not isinstance(entry, dict) or set(entry) != FIELDS:
            raise ValueError("invalid retirement entry fields")
        for key in ("id", "status", "reason", "exit_condition", "review_trigger", "evidence"):
            value = entry[key]
            if not isinstance(value, str) or (key != "evidence" and not value.strip()):
                raise ValueError(f"invalid retirement field: {key}")
        name = entry["id"]
        if name in ids or entry["status"] not in ("temporary", "retired"):
            raise ValueError(f"duplicate ID or invalid status: {name}")
        ids.add(name)
        scope, symbols = entry["scope"], entry["symbols"]
        if not isinstance(scope, list) or not scope or any(
            not isinstance(p, str) or not p or p.startswith(("/", ":"))
            or ".." in p.split("/") or "\\" in p or any(c in p for c in "\n\r\x00")
            for p in scope
        ):
            raise ValueError(f"invalid scope: {name}")
        if not isinstance(symbols, list) or any(
            not isinstance(s, str) or not re.fullmatch(r"[A-Za-z_][A-Za-z0-9_]*", s)
            for s in symbols
        ):
            raise ValueError(f"invalid symbols: {name}")
        if entry["status"] == "temporary":
            print(f"Temporary code review: {name}: {entry['review_trigger']}")
            continue
        if not entry["evidence"].strip():
            raise ValueError(f"retirement requires acceptance evidence: {name}")
        paths = [":(top,glob)" + p for p in scope]
        if symbols:
            patterns = [part for symbol in symbols for part in ("-e", symbol)]
            result = git("grep", "--cached", "-n", "-I", "-F", "-w",
                         *patterns, "--", *paths, allowed=(0, 1))
            matches = result.stdout if result.returncode == 0 else ""
        else:
            matches = git("ls-files", "--", *paths).stdout
        if matches:
            failures.append(f"Retired code present: {name}\n{matches.rstrip()}")
    if failures:
        raise ValueError("\n".join(failures))
    print(f"Code retirement check passed ({len(entries)} tracked obligations).")


def check_architecture():
    """Guard documented reverse dependencies in formatted production Go files.

    This is a narrow lexical guard, not a Go parser or a semantic review.
    """
    import_prefix = r"^[[:space:]]*(import[[:space:]]+)?([[:alnum:]_.]+[[:space:]]+)?"
    quote = '["`]'
    rules = (
        ("httpkit must not depend on the service, DAG or root facade",
         "src/httpkit/**/*.go", r'github\.com/liangyt123/stepharbor(/src/(service|dag)(/[^"`]*)?)?'),
        ("DAG must not depend on HTTP, service or the root facade",
         "src/dag/**/*.go", r'github\.com/liangyt123/stepharbor(/src/(httpkit|service)(/[^"`]*)?)?'),
        ("operator wire must remain independent of the StepHarbor runtime",
         "src/service/wire/**/*.go", r'github\.com/liangyt123/stepharbor(/[^"`]*)?'),
    )
    failures = []
    for reason, scope, target in rules:
        result = git("grep", "--cached", "-n", "-I", "-E",
                     import_prefix + quote + target + quote,
                     "--", ":(top,glob)" + scope,
                     ":(exclude,glob)**/*_test.go", allowed=(0, 1))
        if result.returncode == 0:
            failures.append(f"{reason}:\n{result.stdout.rstrip()}")
    if failures:
        raise ValueError("Architecture dependency boundary violated:\n" + "\n".join(failures))
    print("Architecture dependency boundary check passed (lexical guard).")


def report_changes(base=None):
    """Report staged or PR-wide production deltas; never enforce LOC targets."""
    args = ["diff", "--cached", "--no-renames", "--no-ext-diff"]
    if base is not None:
        if not re.fullmatch(r"[0-9a-f]{40}", base):
            raise ValueError("report base must be a full commit SHA")
        args.append(base)
    counts = {"repository Go": [0, 0], "application Go": [0, 0],
              "repository Python": [0, 0], "application Python": [0, 0]}
    review_paths = []
    for record in git(*args, "--numstat", "-z", "--").stdout.split("\0"):
        if not record:
            continue
        added, deleted, path = record.split("\t", 2)
        name = path.rsplit("/", 1)[-1]
        if name in ("go.mod", "go.sum", "capability.json", "Dockerfile") or name.endswith(".Dockerfile"):
            review_paths.append(path)
        if added == "-" or deleted == "-":
            continue
        language = None
        if name.endswith(".go") and not name.endswith("_test.go"):
            language = "Go"
        elif name.endswith(".py") and not name.startswith("test_") and not name.startswith("test-"):
            language = "Python"
        if language:
            scopes = ["repository"]
            if path.startswith("examples/"):
                scopes.append("application")
            for scope in scopes:
                total = counts[f"{scope} {language}"]
                total[0] += int(added)
                total[1] += int(deleted)
    print("Production change report (PR base to index)" if base else "Production change report (HEAD to index)")
    for scope, (added, deleted) in counts.items():
        print(f"  {scope}: +{added} -{deleted} net {added-deleted:+d}")
    for path in sorted(review_paths):
        print(f"  dependency/capability review: {path!r}")
    print("Review API, contracts, data boundaries and justified growth; LOC is not an acceptance gate.")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--base", help="full PR base commit SHA for cumulative reporting")
    args = parser.parse_args()
    try:
        check()
        check_catalog()
        check_architecture()
        report_changes(args.base)
    except (OSError, ValueError, subprocess.CalledProcessError) as exc:
        print(f"Maintenance check failed: {exc}", file=sys.stderr)
        sys.exit(1)
