package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"testing"
)

func TestLegacyKnowledgeMigration(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "legacy.db")
	db, err := sql.Open("sqlite3", path)
	if err != nil {
		t.Fatal(err)
	}
	for _, schema := range []string{memorySchema, auxiliaryMemorySchema} {
		if _, err := db.Exec(schema); err != nil {
			db.Close()
			t.Fatal(err)
		}
	}
	goal := "∀ n : ℤ, n + 0 = n"
	if _, err := db.Exec("INSERT INTO math_proof_memory VALUES (?,?,?,?,?)", "env", goal, "intro_simp", true, "verified"); err != nil {
		t.Fatal(err)
	}
	p := fixtureAuxiliary()
	statement, err := auxiliaryStatement(p)
	if err != nil {
		t.Fatal(err)
	}
	source, err := auxiliaryProofSource(p)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(p)
	if _, err := db.Exec("INSERT INTO math_auxiliary_memory VALUES (?,?,?,?,?,?,?)", "env", sourceDigest(string(raw)), p.Domain, statement, "old goal", string(raw), sourceDigest(source)); err != nil {
		t.Fatal(err)
	}
	db.Close()
	for i := 0; i < 2; i++ {
		memory, err := loadProofMemory(ctx, path, "env", goal)
		if err != nil || len(memory) != 2 || memory[0].Recipe != "intro_simp" || memory[1].Auxiliary == nil {
			t.Fatalf("legacy memory=%+v err=%v", memory, err)
		}
	}
}
