package main

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"stepharbor"
	gormqueue "stepharbor/src/queue/gorm"
	"stepharbor/src/search"
)

// Exercise a real runtime across the shard boundary, including a partial shard.
func TestGroupChatEndToEnd(t *testing.T) {
	for _, n := range []int{1, 500, 501, 1001} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			if err := run(ctx, filepath.Join(t.TempDir(), "chat.db"), n); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestGroupChatReplayAndHistory(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "chat.db")), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	conn, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.SetMaxOpenConns(1)
	if err := db.AutoMigrate(&member{}, &message{}, &delivery{}); err != nil {
		t.Fatal(err)
	}
	store := &chatStore{db: db}
	if err := seed(ctx, db, "g", 501); err != nil {
		t.Fatal(err)
	}
	m := message{Group: "g", ID: "m1", Seq: 1, From: 1, Body: "hello"}
	if err := store.accept(ctx, m); err != nil {
		t.Fatal(err)
	}
	if err := store.accept(ctx, m); err != nil {
		t.Fatal(err)
	}
	conflict := m
	conflict.Body = "different"
	if err := store.accept(ctx, conflict); err == nil {
		t.Fatal("conflicting reuse accepted")
	}
	if err := store.accept(ctx, message{Group: "g", ID: "gap", Seq: 3, From: 1, Body: "gap"}); err == nil {
		t.Fatal("sequence gap accepted")
	}
	if err := store.accept(ctx, message{Group: "g", ID: "outsider", Seq: 2, From: 9999, Body: "invalid"}); err == nil {
		t.Fatal("nonmember accepted")
	}
	// Reopen the app between fan-outs, then deliberately use a new execution
	// ID for the same message. The unique receipt identity prevents duplicates.
	for _, id := range []string{"first", "replay"} {
		app, err := stepharbor.Open(ctx, stepharbor.Config{Storage: stepharbor.SQL(gormqueue.Store{DB: db}, "chat_test"), Workers: 2})
		if err != nil {
			t.Fatal(err)
		}
		func() {
			defer app.Close()
			strategy, child, err := setup(store)
			if err != nil {
				t.Fatal(err)
			}
			h, err := stepharbor.BindSearch(app, "group-chat", "1", limits(), strategy, child)
			if err != nil {
				t.Fatal(err)
			}
			if err := app.Start(ctx); err != nil {
				t.Fatal(err)
			}
			report, err := h.Run(ctx, id, fanout{Message: metadata(m), Members: 501})
			if err != nil || report.Status != search.Converged || report.Data.Online != 250 || report.Data.Shards != 2 {
				t.Fatalf("fan-out: %+v, %v", report, err)
			}
		}()
	}
	var n int64
	if err := db.Model(&delivery{}).Count(&n).Error; err != nil || n != 250 {
		t.Fatalf("duplicate receipts: %d, %v", n, err)
	}
	if err := store.accept(ctx, message{Group: "g", ID: "m2", Seq: 2, From: 1, Body: "next"}); err != nil {
		t.Fatal(err)
	}
	page, err := store.history(ctx, "g", 3, 0, 1)
	if err != nil || len(page) != 1 || page[0].Seq != 1 {
		t.Fatalf("first page: %+v, %v", page, err)
	}
	page, err = store.history(ctx, "g", 3, 1, 1)
	if err != nil || len(page) != 1 || page[0].Seq != 2 {
		t.Fatalf("second page: %+v, %v", page, err)
	}
	if _, err := store.history(ctx, "g", 9999, 0, 1); err == nil {
		t.Fatal("nonmember read history")
	}
}
