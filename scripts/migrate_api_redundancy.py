#!/usr/bin/env python3
"""Converge orchestration spawn and storage preset APIs on the preview branch.

The script deliberately preserves semantic convenience APIs:
- FanOut is a domain adapter over Search's one-round engine.
- RunTask/RunFlow/RunSearch/RunTree share runScoped lifecycle.
- Worker concurrency and per-plan policy are different configuration scopes.

Only deterministic redundancies are rewritten. All source preconditions are
checked before any file is written.
"""
from __future__ import annotations

import subprocess
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
MODULE = "github.com/liangyt123/stepharbor"
BRANCH = "refactor/framework-api-convergence"


def output(*args: str) -> str:
    return subprocess.check_output(args, cwd=ROOT, text=True).strip()


def run(*args: str) -> None:
    print("$", " ".join(args), flush=True)
    subprocess.run(args, cwd=ROOT, check=True)


def require(condition: bool, message: str) -> None:
    if not condition:
        raise RuntimeError(message)


def read(path: str) -> str:
    return (ROOT / path).read_text(encoding="utf-8")


def replace_once(source: str, old: str, new: str, label: str) -> str:
    count = source.count(old)
    require(count == 1, f"{label}: expected one source match, found {count}")
    return source.replace(old, new, 1)


def main() -> None:
    require(sys.version_info >= (3, 10), "Use Python 3.11")
    require(MODULE in read("go.mod"), "Not StepHarbor")
    require(output("git", "branch", "--show-current") == BRANCH, f"Run on {BRANCH}")

    edits: dict[str, str] = {}

    # One explicit spawn capability replaces reflection + two competing
    # interfaces. Adapters normalize their backend-specific atomic mechanism
    # into exactly one of Effect (SQL/memory) or Transition (Redis).
    workflow_path = "src/orchestration/workflow.go"
    workflow = read(workflow_path)
    # Reflection remains only for typed-nil interface rejection; the old
    # reflection-based capability switch is removed.
    workflow = replace_once(
        workflow,
        """// TransitionSpawner provides atomic fan-out through a structured queue transition.
// The backend must persist the spawn with the parent's fenced transition.
type TransitionSpawner interface {
	JoinReader
	SpawnTransition(Group, []queue.Job) *queue.Spawn
}

// SupportsSpawn checks capabilities rather than concrete storage types.
func SupportsSpawn(backend JoinReader) bool {
	if backend == nil {
		return false
	}
	v := reflect.ValueOf(backend)
	if v.Kind() == reflect.Pointer && v.IsNil() {
		return false
	}
	switch backend.(type) {
	case Store, TransitionSpawner:
		return true
	default:
		return false
	}
}
""",
        """// SpawnPlan is the backend-native atomic fan-out representation.
// Exactly one field is set: Effect for transaction-bound SQL/memory stores,
// Transition for stores that persist structured queue transitions.
type SpawnPlan struct {
	Effect     func(queue.Transaction) error
	Transition *queue.Spawn
}

// SpawnBackend reads join receipts and creates the backend's atomic spawn plan.
type SpawnBackend interface {
	JoinReader
	SpawnTransition(Group, []queue.Job) SpawnPlan
}

func nilSpawnBackend(backend SpawnBackend) bool {
	if backend == nil {
		return true
	}
	value := reflect.ValueOf(backend)
	switch value.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
		return value.IsNil()
	default:
		return false
	}
}
""",
        "replace dual spawn capabilities",
    )
    workflow = replace_once(
        workflow,
        "func SpawnWait[S, C, R any](ctx context.Context, backend JoinReader,",
        "func SpawnWait[S, C, R any](ctx context.Context, backend SpawnBackend,",
        "SpawnWait backend contract",
    )
    workflow = replace_once(
        workflow,
        """	if !SupportsSpawn(backend) || child == nil || len(candidates) == 0 || len(candidates) > MaxChildren {
		return zero, errors.New("orchestration: invalid spawn workflow")
	}""",
        """	if nilSpawnBackend(backend) || child == nil || len(candidates) == 0 || len(candidates) > MaxChildren {
		return zero, errors.New("orchestration: invalid spawn workflow")
	}""",
        "remove runtime capability probing",
    )
    workflow = replace_once(
        workflow,
        """	if store, ok := backend.(Store); ok {
		out.Effect = SpawnEffect(store, group, jobs)
	} else {
		out.Spawn = backend.(TransitionSpawner).SpawnTransition(group, jobs)
	}
	return out, nil""",
        """	plan := backend.SpawnTransition(group, jobs)
	if (plan.Effect == nil) == (plan.Transition == nil) {
		return zero, errors.New("orchestration: backend must provide exactly one atomic spawn mechanism")
	}
	out.Effect, out.Spawn = plan.Effect, plan.Transition
	return out, nil""",
        "normalize spawn plan",
    )
    edits[workflow_path] = workflow

    # SQL and memory keep their existing transaction semantics; Redis keeps
    # its structured queue transition. The application layer no longer knows
    # which storage protocol it is using.
    sql_path = "plugins/storage/orchestration/sql.go"
    sql = read(sql_path)
    sql = replace_once(
        sql,
        """func (s *SQL) Spawn(transaction queue.Transaction, g Group, jobs []queue.Job) error {""",
        """func (s *SQL) SpawnTransition(g Group, jobs []queue.Job) SpawnPlan {
	return SpawnPlan{Effect: SpawnEffect(s, g, jobs)}
}

func (s *SQL) Spawn(transaction queue.Transaction, g Group, jobs []queue.Job) error {""",
        "SQL spawn adapter",
    )
    edits[sql_path] = sql

    memory_path = "plugins/storage/memory/join.go"
    memory = read(memory_path)
    memory = replace_once(
        memory,
        """func (s *JoinStore) Spawn(raw queue.Transaction, g orchestration.Group, jobs []queue.Job) error {""",
        """func (s *JoinStore) SpawnTransition(g orchestration.Group, jobs []queue.Job) orchestration.SpawnPlan {
	return orchestration.SpawnPlan{Effect: orchestration.SpawnEffect(s, g, jobs)}
}

func (s *JoinStore) Spawn(raw queue.Transaction, g orchestration.Group, jobs []queue.Job) error {""",
        "memory spawn adapter",
    )
    edits[memory_path] = memory

    redis_path = "plugins/storage/orchestration/redis.go"
    redis = read(redis_path)
    redis = replace_once(
        redis,
        "var _ TransitionSpawner = Redis{}\n\nfunc (s Redis) SpawnTransition(g Group, children []queue.Job) *queue.Spawn {\n\treturn g.Spawn(children)\n}",
        "var _ SpawnBackend = Redis{}\n\nfunc (s Redis) SpawnTransition(g Group, children []queue.Job) SpawnPlan {\n\treturn SpawnPlan{Transition: g.Spawn(children)}\n}",
        "Redis spawn adapter",
    )
    edits[redis_path] = redis

    # Promote the actual capability in the application storage contract.
    storage_path = "storage.go"
    storage = read(storage_path)
    storage = replace_once(
        storage,
        "join  orchestration.JoinReader",
        "join  orchestration.SpawnBackend",
        "runtime join capability",
    )
    storage = replace_once(
        storage,
        "Join  orchestration.JoinReader",
        "Join  orchestration.SpawnBackend",
        "adapter join capability",
    )
    edits[storage_path] = storage

    join_path = "join.go"
    join = read(join_path)
    join = replace_once(
        join,
        "build func(orchestration.JoinReader)",
        "build func(orchestration.SpawnBackend)",
        "BindTree builder contract",
    )
    edits[join_path] = join

    scope_path = "scope.go"
    scope = read(scope_path)
    scope = replace_once(
        scope,
        "build func(orchestration.JoinReader)",
        "build func(orchestration.SpawnBackend)",
        "RunTree builder contract",
    )
    edits[scope_path] = scope

    search_path = "src/search/search.go"
    search = read(search_path)
    search = replace_once(
        search,
        "backend orchestration.JoinReader, options ...Option)",
        "backend orchestration.SpawnBackend, options ...Option)",
        "Search backend contract",
    )
    search = replace_once(
        search,
        """	if !orchestration.SupportsSpawn(backend) {
		return nil, errors.New("search: unsupported spawn backend")
	}
""",
        "",
        "remove Search capability probe",
    )
    edits[search_path] = search

    # Preset.Configure and Preset.Custom are two layers around the same
    # operation. New(storage, options...) is the single constructor; concrete
    # storage helpers remain because they select materially different backends.
    preset_path = "plugins/storage/preset/preset.go"
    preset = read(preset_path)
    preset = replace_once(
        preset,
        """// Configure fills the default codec only if the caller did not supply one.
// It does not replace storage, workers or any explicitly selected policy.
func Configure(cfg stepharbor.Config, options ...Option) stepharbor.Config {
	if cfg.RecordCodec == nil {
		cfg.RecordCodec = record.RecordOptions{}
	}
	for _, option := range options {
		if option != nil {
			option(&cfg)
		}
	}
	return cfg
}

// Custom composes any storage adapter, including third-party implementations.
func Custom(storage stepharbor.Storage, options ...Option) stepharbor.Config {
	return Configure(stepharbor.Config{Storage: storage}, options...)
}""",
        """// New combines a storage adapter with the selected application policies.
// The record codec defaults to the standard versioned MessagePack envelope.
func New(storage stepharbor.Storage, options ...Option) stepharbor.Config {
	cfg := stepharbor.Config{Storage: storage, RecordCodec: record.RecordOptions{}}
	for _, option := range options {
		if option != nil {
			option(&cfg)
		}
	}
	return cfg
}""",
        "collapse preset configuration wrappers",
    )
    for old, new, label in [
        ("return Custom(appstorage.Memory(), options...)", "return New(appstorage.Memory(), options...)", "Memory preset"),
        ("return Custom(appstorage.SQLite(path), options...)", "return New(appstorage.SQLite(path), options...)", "SQLite preset"),
        ("return Custom(appstorage.SQL(adapter, prefix), options...)", "return New(appstorage.SQL(adapter, prefix), options...)", "SQL preset"),
        ("return Custom(appstorage.Redis(adapter), options...)", "return New(appstorage.Redis(adapter), options...)", "Redis preset"),
    ]:
        preset = replace_once(preset, old, new, label)
    edits[preset_path] = preset

    # Rewrite the old public constructor at all tracked Go/documentation call
    # sites. Do not rewrite arbitrary identifiers or unrelated packages.
    tracked = output("git", "ls-files").splitlines()
    for rel in tracked:
        if not rel.endswith((".go", ".md", ".mdx")) or rel == preset_path:
            continue
        # Continue from any targeted rewrite already prepared above. Using
        # read(rel) here would overwrite the Search-specific removal of
        # SupportsSpawn and silently restore the obsolete call.
        original = edits.get(rel, read(rel))
        changed = original.replace("preset.Custom(", "preset.New(")
        changed = changed.replace("orchestration.JoinReader", "orchestration.SpawnBackend")
        if changed != original:
            edits[rel] = changed

    # The preset test should assert the one constructor directly; Configure
    # is intentionally removed rather than retained as a compatibility shim.
    test_path = "plugins/storage/preset/preset_test.go"
    test = edits.get(test_path, read(test_path))
    test = replace_once(
        test,
        """	if Configure(cfg).RecordCodec != custom {
		t.Fatal("explicit codec replaced")
	}""",
        """	if New(appstorage.Memory(), WithCodec(custom)).RecordCodec != custom {
		t.Fatal("explicit codec replaced")
	}""",
        "preset constructor test",
    )
    if '"github.com/liangyt123/stepharbor/plugins/storage/application"' not in test:
        test = test.replace(
            '"github.com/liangyt123/stepharbor"\n',
            '"github.com/liangyt123/stepharbor"\n\tappstorage "github.com/liangyt123/stepharbor/plugins/storage/application"\n',
            1,
        )
    edits[test_path] = test

    # Join-only test doubles must satisfy the new combined SpawnBackend
    # contract. Their spawn callback fails loudly because these tests exercise
    # receipt reading only and must never submit children.
    failure_path = "src/search/failure_test.go"
    failure = edits.get(failure_path, read(failure_path))
    failure = replace_once(
        failure,
        """func (j *failureJoin) Spawn(queue.Transaction, orchestration.Group, []queue.Job) error {
	return errors.New("unexpected spawn")
}""",
        """func (j *failureJoin) SpawnTransition(orchestration.Group, []queue.Job) orchestration.SpawnPlan {
	return orchestration.SpawnPlan{Effect: func(queue.Transaction) error {
		return errors.New("unexpected spawn")
	}}
}""",
        "search failure join spawn contract",
    )
    edits[failure_path] = failure

    research_path = "examples/deep-research/failure_test.go"
    research = edits.get(research_path, read(research_path))
    research = research.replace(
        '"github.com/liangyt123/stepharbor/src/orchestration"\\n',
        '"github.com/liangyt123/stepharbor/src/orchestration"\\n'
        '\\t"github.com/liangyt123/stepharbor/src/queue"\\n',
        1,
    )
    research = replace_once(
        research,
        """func (j failedResearchJoin) Results(context.Context, orchestration.Group) ([]orchestration.ChildResult, error) {
	return j.rows, j.err
}""",
        """func (j failedResearchJoin) Results(context.Context, orchestration.Group) ([]orchestration.ChildResult, error) {
	return j.rows, j.err
}

func (failedResearchJoin) SpawnTransition(orchestration.Group, []queue.Job) orchestration.SpawnPlan {
	return orchestration.SpawnPlan{Effect: func(queue.Transaction) error {
		return errors.New("unexpected spawn")
	}}
}""",
        "deep research failure join spawn contract",
    )
    # The fake uses errors.New for an unreachable spawn path.
    research = research.replace('"context"\\n', '"context"\\n\\t"errors"\\n', 1)
    edits[research_path] = research

    # Refuse to apply if any Go caller still references removed contracts.
    for rel in tracked:
        if not rel.endswith(".go"):
            continue
        source = edits.get(rel, read(rel))
        require("SupportsSpawn(" not in source, f"unmigrated SupportsSpawn reference in {rel}")
        require("TransitionSpawner" not in source, f"unmigrated TransitionSpawner reference in {rel}")
        require("preset.Custom(" not in source, f"unmigrated preset.Custom call in {rel}")
        require("preset.Configure(" not in source, f"preset.Configure needs a manual semantic migration in {rel}")

    print("Planned changes:")
    for rel in sorted(edits):
        print(f"  {rel}")
    print()
    print("Intentionally preserved:")
    print("  FanOut: domain-specific one-round Search adapter; no duplicate executor.")
    print("  RunTask/RunFlow/RunSearch/RunTree: named APIs share runScoped lifecycle.")
    print("  Worker concurrency vs ConfigureWorker: default capacity vs per-plan policy.")
    print("  Memory/SQLite/SQL/Redis: distinct storage selection, now backed by New().")

    if "--inspect" in sys.argv:
        return

    require(not output("git", "status", "--porcelain"), "Commit or stash local changes before migration")
    for rel, changed in edits.items():
        target = ROOT / rel
        target.parent.mkdir(parents=True, exist_ok=True)
        target.write_text(changed, encoding="utf-8")

    go_files = [rel for rel in edits if rel.endswith(".go")]
    if go_files:
        run("gofmt", "-w", *go_files)
    run(sys.executable, "scripts/plugin_catalog.py", "--write")
    run("go", "test", "-run", "^$", "./...")
    run("go", "test", "-count=1", "./", "./src/orchestration/...", "./src/search/...", "./plugins/storage/memory/...", "./plugins/storage/orchestration/...", "./plugins/storage/preset/...")
    run("git", "diff", "--check")
    run("git", "status", "--short")


if __name__ == "__main__":
    main()
