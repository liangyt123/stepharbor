package knowledge

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"reflect"
	"testing"
)

func TestCatalogIsolationAndRollback(t *testing.T) {
	ctx := context.Background()
	s, err := OpenSQLite(ctx, filepath.Join(t.TempDir(), "knowledge.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	type data struct{ Text string }
	insert := func(tx *sql.Tx, catalog, scope, group, id string, priority int, text string) error {
		return Insert(ctx, tx, catalog, scope, Record[data]{Group: group, ID: id, Priority: priority, Value: data{text}})
	}
	if err := s.Update(ctx, func(tx *sql.Tx) error {
		for _, row := range []struct {
			catalog, scope, group, id string
			priority                  int
			text                      string
		}{
			{"c", "env", "g", "a", 0, "low"},
			{"c", "env", "g", "b", 1, "high"},
			{"c", "env", "g", "b", 1, "duplicate"},
			{"c", "other", "g", "b", 9, "other scope"},
			{"other", "env", "g", "b", 9, "other catalog"},
			{"c", "env", "other", "b", 9, "other group"},
		} {
			if err := insert(tx, row.catalog, row.scope, row.group, row.id, row.priority, row.text); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	failure := errors.New("rollback")
	if err := s.Update(ctx, func(tx *sql.Tx) error {
		if err := insert(tx, "c", "env", "g", "z", 10, "rolled back"); err != nil {
			return err
		}
		return failure
	}); !errors.Is(err, failure) {
		t.Fatalf("rollback: %v", err)
	}
	if err := s.View(ctx, func(tx *sql.Tx) error {
		got, err := List[data](ctx, tx, "c", "env", []string{"g"}, 2)
		want := []Record[data]{{Group: "g", ID: "b", Priority: 1, Value: data{"high"}}, {Group: "g", ID: "a", Value: data{"low"}}}
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("records=%+v err=%v", got, err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestMigrationAtomicAndIdempotent(t *testing.T) {
	ctx := context.Background()
	s, err := OpenSQLite(ctx, filepath.Join(t.TempDir(), "migration.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	attempts := 0
	migrate := func(tx *sql.Tx) error {
		attempts++
		if err := Insert(ctx, tx, "c", "env", Record[string]{Group: "g", ID: "a", Value: "data"}); err != nil {
			return err
		}
		if attempts == 1 {
			return errors.New("interrupted")
		}
		return nil
	}
	if err := s.Migrate(ctx, "v1", migrate); err == nil {
		t.Fatal("failed migration accepted")
	}
	for i := 0; i < 2; i++ {
		if err := s.Migrate(ctx, "v1", migrate); err != nil {
			t.Fatal(err)
		}
	}
	if attempts != 2 {
		t.Fatalf("migration repeated %d times", attempts)
	}
}
