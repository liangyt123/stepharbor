#!/usr/bin/env python3
"""Extract SQLite knowledge storage behind a backend-neutral transaction contract."""
import json
import re
import subprocess
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
MODULE = "github.com/liangyt123/stepharbor"
BASE = "plugins/knowledge/"

def read(p):
    return (ROOT / p).read_text(encoding="utf-8")

def run(*args):
    print("$", " ".join(args), flush=True)
    subprocess.run(args, cwd=ROOT, check=True)

def output(*args):
    return subprocess.check_output(args, cwd=ROOT, text=True).strip()

def replace(s, old, new):
    if s.count(old) != 1:
        raise RuntimeError("Unexpected source: " + old[:100])
    return s.replace(old, new, 1)

def main():
    if sys.version_info < (3, 9):
        raise RuntimeError("Use Python 3.11")
    if MODULE not in read("go.mod"):
        raise RuntimeError("Not StepHarbor")
    if output("git", "branch", "--show-current") in ("", "main", "master"):
        raise RuntimeError("Use a feature branch")
    if (ROOT / (BASE + "sqlite")).exists():
        raise RuntimeError("SQLite adapter already exists")
    paths = output("git", "ls-files").splitlines()
    edits = {}
    old = read(BASE + "sqlite.go")
    # Keep the exact existing schema and connection lifecycle.
    adapter = old[:old.index("type Record[T any]")]
    adapter = adapter.replace("package knowledge", "package sqlite", 1)
    adapter = adapter.replace('\t"encoding/json"\n', "")
    adapter = adapter.replace('\t_ "github.com/mattn/go-sqlite3"', '\t_ "github.com/mattn/go-sqlite3"\n\t"' + MODULE + '/plugins/knowledge"')
    adapter = adapter.replace("const maxPayload = 64 << 10\n\n", "")
    adapter = adapter.replace("OpenSQLite", "Open")
    adapter = adapter.replace("func(*sql.Tx) error", "func(knowledge.Tx) error")
    adapter = adapter.replace("return read(tx)", "return read(transaction{tx: tx})")
    adapter = adapter.replace("write(tx)", "write(transaction{tx: tx, writable: true})")
    adapter += """
var _ knowledge.Store = (*Store)(nil)

type transaction struct {
    tx *sql.Tx
    writable bool
}

func (t transaction) Insert(ctx context.Context, catalog, scope string, row knowledge.RawRecord) error {
    if !t.writable {
        return fmt.Errorf("knowledge: read-only transaction")
    }
    if err := knowledge.ValidateInsert(catalog, scope, row); err != nil {
        return err
    }
    _, err := t.tx.ExecContext(ctx, """ + old[old.index("\x60INSERT INTO"):old.index("\x60, catalog, scope, record.Group")+1] + """, catalog, scope, row.Group, row.ID, row.Priority, row.Payload)
    return err
}

func (t transaction) List(ctx context.Context, catalog, scope string, groups []string, limit int) ([]knowledge.RawRecord, error) {
    if err := knowledge.ValidateList(catalog, scope, groups, limit); err != nil {
        return nil, err
    }
    args := []any{catalog, scope}
    for _, group := range groups { args = append(args, group) }
    args = append(args, limit)
    query := "SELECT group_key, record_id, priority, payload FROM knowledge_records WHERE catalog=? AND scope=? AND group_key IN (" +
        strings.TrimSuffix(strings.Repeat("?,", len(groups)), ",") + ") ORDER BY priority DESC, record_id, group_key LIMIT ?"
    rows, err := t.tx.QueryContext(ctx, query, args...)
    if err != nil { return nil, err }
    defer rows.Close()
    var out []knowledge.RawRecord
    for rows.Next() {
        var row knowledge.RawRecord
        if err := rows.Scan(&row.Group, &row.ID, &row.Priority, &row.Payload); err != nil { return nil, err }
        if len(row.Payload) > knowledge.MaxPayload { return nil, fmt.Errorf("knowledge: stored payload exceeds limit") }
        out = append(out, row)
    }
    return out, rows.Err()
}
"""
    edits[BASE + "sqlite/store.go"] = adapter
    edits[BASE + "knowledge.go"] = """// Package knowledge defines scoped, append-only knowledge storage.
package knowledge

import (
    "context"
    "encoding/json"
    "fmt"
)

const MaxPayload = 64 << 10

// Store provides snapshot reads and atomic updates. Callbacks must not
// reenter the store, retain the transaction, or perform external effects.
type Store interface {
    View(context.Context, func(Tx) error) error
    Update(context.Context, func(Tx) error) error
    Close() error
}

// Tx inserts first-write-wins records and returns bounded exact-group
// results ordered by priority DESC, ID ASC, group ASC.
type Tx interface {
    Insert(context.Context, string, string, RawRecord) error
    List(context.Context, string, string, []string, int) ([]RawRecord, error)
}

type RawRecord struct {
    Group, ID string
    Priority int
    Payload []byte
}

type Record[T any] struct {
    Group, ID string
    Priority int
    Value T
}

func ValidateInsert(catalog, scope string, row RawRecord) error {
    if catalog == "" || scope == "" || row.Group == "" || row.ID == "" {
        return fmt.Errorf("knowledge: incomplete record key")
    }
    if len(row.Payload) > MaxPayload {
        return fmt.Errorf("knowledge: payload exceeds limit")
    }
    return nil
}

func ValidateList(catalog, scope string, groups []string, limit int) error {
    if catalog == "" || scope == "" || len(groups) < 1 || len(groups) > 32 || limit < 1 || limit > 1000 {
        return fmt.Errorf("knowledge: invalid lookup bounds")
    }
    for _, group := range groups {
        if group == "" { return fmt.Errorf("knowledge: empty group") }
    }
    return nil
}

func Insert[T any](ctx context.Context, tx Tx, catalog, scope string, record Record[T]) error {
    if tx == nil { return fmt.Errorf("knowledge: transaction required") }
    payload, err := json.Marshal(record.Value)
    if err != nil { return err }
    row := RawRecord{Group: record.Group, ID: record.ID, Priority: record.Priority, Payload: payload}
    if err := ValidateInsert(catalog, scope, row); err != nil { return err }
    return tx.Insert(ctx, catalog, scope, row)
}

func List[T any](ctx context.Context, tx Tx, catalog, scope string, groups []string, limit int) ([]Record[T], error) {
    if tx == nil { return nil, fmt.Errorf("knowledge: transaction required") }
    if err := ValidateList(catalog, scope, groups, limit); err != nil { return nil, err }
    rows, err := tx.List(ctx, catalog, scope, groups, limit)
    if err != nil { return nil, err }
    if len(rows) > limit { return nil, fmt.Errorf("knowledge: adapter exceeded limit") }
    var out []Record[T]
    for _, row := range rows {
        if len(row.Payload) > MaxPayload { return nil, fmt.Errorf("knowledge: stored payload exceeds limit") }
        record := Record[T]{Group: row.Group, ID: row.ID, Priority: row.Priority}
        if err := json.Unmarshal(row.Payload, &record.Value); err != nil {
            return nil, fmt.Errorf("knowledge: invalid stored payload: %w", err)
        }
        out = append(out, record)
    }
    return out, nil
}
"""
    test = read(BASE + "sqlite_test.go")
    test = test.replace("package knowledge", "package sqlite", 1)
    test = test.replace('"database/sql"', '"' + MODULE + '/plugins/knowledge"')
    test = test.replace("*sql.Tx", "knowledge.Tx").replace("OpenSQLite(", "Open(")
    test = re.sub(r"\b(Insert|List|Record)(?=\[|\()", r"knowledge.\1", test)
    edits[BASE + "sqlite/store_test.go"] = test
    for p in paths:
        if not p.endswith(".go") or p.startswith(BASE):
            continue
        s = read(p)
        if MODULE + "/plugins/knowledge" not in s:
            continue
        if "knowledge.OpenSQLite(" not in s:
            raise RuntimeError("Review additional knowledge consumer: " + p)
        s = s.replace('"'+MODULE+'/plugins/knowledge"', '"'+MODULE+'/plugins/knowledge"\n\tknowledgesqlite "'+MODULE+'/plugins/knowledge/sqlite"')
        s = s.replace("knowledge.OpenSQLite(", "knowledgesqlite.Open(")
        s = s.replace("*sql.Tx", "knowledge.Tx")
        if not re.search(r"\bsql\.", s):
            s = s.replace('\t"database/sql"\n', "")
        edits[p] = s
    edits[BASE + "README.md"] = """# Knowledge catalog

The knowledge package defines backend-neutral Store and Tx contracts.
The sqlite subpackage is an optional persistent adapter using the unchanged
knowledge_records schema. Typed JSON records, snapshot reads, atomic updates,
first-write-wins and deterministic bounded lookup remain unchanged.
Applications select adapters explicitly. Knowledge records are advisory.
"""
    meta = json.loads(read(BASE + "capability.json"))
    meta["description"] = "Backend-neutral scoped knowledge catalog with optional SQLite adapter"
    edits[BASE + "capability.json"] = json.dumps(meta, ensure_ascii=False, indent=2) + "\n"
    print("Planned changes:\n" + "\n".join(sorted(edits)))
    if "--inspect" in sys.argv:
        return
    if output("git", "status", "--porcelain"):
        raise RuntimeError("Use a clean worktree")
    for p, s in edits.items():
        dest = ROOT / p
        dest.parent.mkdir(parents=True, exist_ok=True)
        dest.write_text(s, encoding="utf-8")
    for p in ("sqlite.go", "sqlite_test.go"):
        (ROOT / (BASE + p)).unlink()
    run("gofmt", "-w", *[p for p in edits if p.endswith(".go")])
    run(sys.executable, "scripts/plugin_catalog.py", "--write")
    run("go", "test", "-count=1", "./plugins/knowledge/...")
    run("go", "test", "-run", "^$", "./...")
    run("git", "diff", "--check")
    run("git", "status", "--short")

if __name__ == "__main__":
    main()
