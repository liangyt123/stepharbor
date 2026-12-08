package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/liangyt123/stepharbor"
	"github.com/liangyt123/stepharbor/plugins/storage/preset"
)

func TestConsumerRecovery(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(file, []byte("workers: 1\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("APP_DATABASE", filepath.Join(dir, "consumer.db"))
	t.Setenv("APP_WORKERS", "2")
	cfg, err := settingsFor(file)
	if err != nil || cfg.Workers != 2 {
		t.Fatal("config precedence", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	got, err := run(ctx, cfg, "one")
	if err != nil || got != 42 {
		t.Fatalf("run: %d %v", got, err)
	}
	app, err := stepharbor.Open(ctx, preset.SQLite(cfg.Database, preset.WithWorkers(cfg.Workers)))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := app.Close(); err != nil {
			t.Error(err)
		}
	}()
	handle, err := stepharbor.BindTask(app, "double", "1", double)
	if err != nil {
		t.Fatal(err)
	}
	if err := app.Start(ctx); err != nil {
		t.Fatal(err)
	}
	got, err = handle.Await(ctx, "one")
	if err != nil || got != 42 {
		t.Fatalf("persisted result: %d %v", got, err)
	}
}
