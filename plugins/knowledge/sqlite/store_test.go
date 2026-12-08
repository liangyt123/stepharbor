package sqlite

import (
	"context"
	"errors"
	"github.com/liangyt123/stepharbor/plugins/knowledge"
	"path/filepath"
	"reflect"
	"testing"
)

func TestCatalogIsolationAndRollback(t *testing.T) {
	ctx := context.Background()
	s, err := Open(ctx, filepath.Join(t.TempDir(), "knowledge.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	type data struct{ Text string }
	insert := func(tx knowledge.Tx, catalog, scope, group, id string, priority int, text string) error {
		return knowledge.Insert(ctx, tx, catalog, scope, knowledge.Record[data]{Group: group, ID: id, Priority: priority, Value: data{text}})
	}
	if err := s.Update(ctx, func(tx knowledge.Tx) error {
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
	if err := s.Update(ctx, func(tx knowledge.Tx) error {
		if err := insert(tx, "c", "env", "g", "z", 10, "rolled back"); err != nil {
			return err
		}
		return failure
	}); !errors.Is(err, failure) {
		t.Fatalf("rollback: %v", err)
	}
	if err := s.View(ctx, func(tx knowledge.Tx) error {
		got, err := knowledge.List[data](ctx, tx, "c", "env", []string{"g"}, 2)
		want := []knowledge.Record[data]{{Group: "g", ID: "b", Priority: 1, Value: data{"high"}}, {Group: "g", ID: "a", Value: data{"low"}}}
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("records=%+v err=%v", got, err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
