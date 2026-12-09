#!/usr/bin/env bash
set -Eeuo pipefail

ROOT="$(git rev-parse --show-toplevel)"
cd "$ROOT"

EXPECTED="${EXPECTED_BRANCH:-feat/runtime-architecture-report}"
BRANCH="$(git branch --show-current)"

if [[ "$BRANCH" != "$EXPECTED" ]]; then
  echo "当前分支: $BRANCH，预期: $EXPECTED"
  exit 1
fi

SKILL=".agents/skills/stepharbor/SKILL.md"
REF=".agents/skills/stepharbor/references/orchestration.md"

[[ -f "$SKILL" ]] || {
  echo "找不到 Skill: $SKILL"
  exit 1
}

if ! git diff --quiet HEAD -- "$SKILL"; then
  echo "Skill 存在未提交修改，拒绝覆盖。"
  exit 1
fi

BACKUP="$(mktemp -d)"
cp "$SKILL" "$BACKUP/SKILL.md"
echo "备份: $BACKUP"

python3 - "$SKILL" "$REF" <<'PY'
import pathlib
import sys
import os
import tempfile

skill = pathlib.Path(sys.argv[1])
ref = pathlib.Path(sys.argv[2])

content = skill.read_text(encoding="utf-8")

start = "## Design and inspect non-trivial orchestration\n"
end = "\n## Escalate only on evidence\n"

if start not in content:
    if ref.exists() and len(content.encode("utf-8")) <= 8192:
        print("已经拆分，无需重复处理")
        sys.exit(0)
    raise SystemExit("找不到预期章节，停止修改")

if content.count(start) != 1 or content.count(end) != 1:
    raise SystemExit("章节结构异常，停止修改")

a = content.index(start)
b = content.index(end, a)

section = content[a:b].rstrip()

reference = (
    "# StepHarbor Orchestration Guide\n\n"
    "从主 Skill 拆分的完整编排规范。\n\n"
    + section + "\n"
)

if ref.exists():
    if ref.read_text(encoding="utf-8") != reference:
        raise SystemExit("目标 reference 已存在且内容不同，拒绝覆盖")

replacement = """## Design and inspect non-trivial orchestration

For complex, parallel, recursive, durable or dynamically expanding workflows,
establish business invariants, failure policy, retries, idempotency,
cancellation, joins, budgets and terminal conditions before implementation.

See [the detailed orchestration guide](references/orchestration.md)
for API selection, dynamic DAG admission, recovery and architecture review.
"""

updated = content[:a] + replacement + content[b:]

size = len(updated.encode("utf-8"))
print(f"New SKILL.md size: {size} bytes")

if size > 8192:
    raise SystemExit("仍超过 8 KiB，停止写入")

ref.parent.mkdir(parents=True, exist_ok=True)

def atomic_write(path, data):
    fd, tmp = tempfile.mkstemp(dir=path.parent)
    try:
        with os.fdopen(fd, "w", encoding="utf-8") as f:
            f.write(data)
        os.replace(tmp, path)
    except:
        if os.path.exists(tmp):
            os.unlink(tmp)
        raise

atomic_write(ref, reference)
atomic_write(skill, updated)

print("Skill 拆分成功")
PY

echo "=== Consumer Skill 测试 ==="
go test ./cmd/stepharbor -run '^TestConsumerSkillFastPath$' -count=1

echo "=== Architecture Audit 测试 ==="
go test ./tools/architecture-audit -count=1

echo "=== 最终检查 ==="
git diff --check
git status --short
git diff --stat

echo "完成。没有自动提交或推送。"
