#!/usr/bin/env python3
"""Validate tracked code retirement obligations against the Git index."""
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


if __name__ == "__main__":
    try:
        check()
        check_catalog()
    except (OSError, ValueError, subprocess.CalledProcessError) as exc:
        print(f"Maintenance check failed: {exc}", file=sys.stderr)
        sys.exit(1)
