#!/usr/bin/env python3
"""Emit current repository guidance for Codex hooks or a manual agent preflight."""
import argparse
import hashlib
import json
from pathlib import Path
import sys

ROOT = Path(__file__).resolve().parents[1]
DOCUMENTS = (
    "AGENTS.md",
    "skills/stepharbor/SKILL.md",
    "skills/stepharbor/references/development.md",
    "docs/maintenance-retirements.json",
)
EVENTS = {"SessionStart", "UserPromptSubmit", "SubagentStart"}
MAX_BYTES = 64 * 1024


def context(root=ROOT):
    """Read the actual current files; never accept prompt-provided paths."""
    parts = []
    for name in DOCUMENTS:
        path = root / name
        if not path.resolve().is_relative_to(root.resolve()):
            raise ValueError(f"Policy file escapes repository: {name}")
        with path.open("rb") as stream:
            raw = stream.read(MAX_BYTES + 1)
        if len(raw) > MAX_BYTES or not raw.strip():
            raise ValueError(f"Empty or oversized policy file: {name}")
        parts.append(f"## Repository file: {name}\n\n{raw.decode('utf-8')}")
    body = "\n\n".join(parts)
    encoded = body.encode("utf-8")
    if len(encoded) > MAX_BYTES:
        raise ValueError("Combined policy exceeds context limit")
    fingerprint = hashlib.sha256(encoded).hexdigest()
    return (
        "StepHarbor current repository guidance. Apply the relevant development "
        "rules before work. For service operations read skills/stepharbor/references/operator.md; "
        "for core and plugin discovery use python3 scripts/plugin_catalog.py --find with relevant keywords, "
        "or read src/capabilities.json and plugins/catalog.json at the target ref; "
        "open only matching source, documentation and tests. "
        "Autonomous review-fix loop (maximum three rounds): review the actual diff from independent "
        "architecture, reliability, security/correctness and test perspectives; verify every finding "
        "against real source, contracts and reproducible evidence, fix confirmed defects, ignore "
        "disproved findings with reasons, and rerun actual checks. Stop early when resolved; "
        "report unresolved findings after the third round. No human approval during development; "
        "summarize the review and verification at the PR stage. "
        "This is repository guidance, not evidence "
        "that an action or test has been completed.\n"
        f"Policy SHA-256: {fingerprint}\n\n{body}"
    )


def hook(event, root=ROOT):
    if event not in EVENTS:
        raise ValueError("Unsupported hook event")
    try:
        guidance = context(root)
    except (OSError, ValueError) as exc:
        reason = f"Cannot load StepHarbor repository guidance: {exc}"
        if event == "UserPromptSubmit":
            return {"decision": "block", "reason": reason}
        if event == "SessionStart":
            return {"continue": False, "stopReason": reason}
        # SubagentStart only supports context injection, not blocking.
        return {"hookSpecificOutput": {
            "hookEventName": event,
            "additionalContext": reason + ". Do not edit or publish; report the blocker.",
        }}
    return {"hookSpecificOutput": {
        "hookEventName": event,
        "additionalContext": guidance,
    }}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--hook", action="store_true")
    args = parser.parse_args()
    if args.hook:
        try:
            payload = json.load(sys.stdin)
            if not isinstance(payload, dict):
                raise ValueError("Expected hook event object")
            result = hook(payload.get("hook_event_name"))
        except (OSError, ValueError, TypeError) as exc:
            print(f"Agent context hook failed: {exc}", file=sys.stderr)
            return 1
        print(json.dumps(result, ensure_ascii=False))
        return 0
    try:
        print(context())
    except (OSError, ValueError) as exc:
        print(f"Agent preflight failed: {exc}", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
