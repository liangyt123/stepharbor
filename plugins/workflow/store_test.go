package workflow

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
)

func TestFileStoreKeepsImmutableVersions(t *testing.T) {
	ctx := context.Background()
	store, err := OpenFileStore(filepath.Join(t.TempDir(), "definitions"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	definition := Definition{ID: "game", Version: "1", Description: "first", Nodes: []Node{
		{ID: "design", Capability: "game.design", CapabilityVersion: "1", Input: []byte(`{"theme":"space"}`)},
	}}
	if err := store.Save(ctx, definition); err != nil {
		t.Fatal(err)
	}
	if err := store.Save(ctx, definition); !errors.Is(err, ErrDefinitionExists) {
		t.Fatalf("duplicate save: %v", err)
	}
	got, err := store.Get(ctx, "game", "1")
	if err != nil || got.Description != "first" {
		t.Fatalf("get=%+v err=%v", got, err)
	}
	definition.Version = "2"
	definition.Description = "second"
	if err := store.Save(ctx, definition); err != nil {
		t.Fatal(err)
	}
	refs, err := store.List(ctx, "")
	if err != nil || len(refs) != 2 || refs[0].Version != "1" || refs[1].Version != "2" {
		t.Fatalf("refs=%+v err=%v", refs, err)
	}
	if _, err := store.Get(ctx, "../game", "1"); err == nil {
		t.Fatal("path traversal accepted")
	}
	if _, err := store.Get(ctx, "missing", "1"); !errors.Is(err, ErrDefinitionNotFound) {
		t.Fatalf("missing definition error=%v", err)
	}
}

func TestFileStoreHonorsCancelledContext(t *testing.T) {
	store, err := OpenFileStore(filepath.Join(t.TempDir(), "definitions"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := store.Save(ctx, Definition{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("save error=%v", err)
	}
	if _, err := store.List(ctx, ""); !errors.Is(err, context.Canceled) {
		t.Fatalf("list error=%v", err)
	}
	if _, err := store.Get(ctx, "game", "1"); !errors.Is(err, context.Canceled) {
		t.Fatalf("get error=%v", err)
	}
}
