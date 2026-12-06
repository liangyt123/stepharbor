package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"time"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"stepharbor"
	gormqueue "stepharbor/src/queue/gorm"
	"stepharbor/src/search"
)

func run(ctx context.Context, path string, count int) error {
	db, err := gorm.Open(sqlite.Open(path+"?_busy_timeout=5000"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		return err
	}
	conn, err := db.DB()
	if err != nil {
		return err
	}
	defer conn.Close()
	conn.SetMaxOpenConns(1)
	if err := db.AutoMigrate(&message{}, &member{}, &delivery{}); err != nil {
		return err
	}
	store := &chatStore{db: db}
	if err := seed(ctx, db, "demo", count); err != nil {
		return err
	}
	app, err := stepharbor.Open(ctx, stepharbor.Config{Storage: stepharbor.SQL(gormqueue.Store{DB: db}, "chat"), Workers: 4})
	if err != nil {
		return err
	}
	defer app.Close()
	strategy, child, err := setup(store)
	if err != nil {
		return err
	}
	handle, err := stepharbor.BindSearch(app, "group-chat", "1", limits(), strategy, child)
	if err != nil {
		return err
	}
	if err := app.Start(ctx); err != nil {
		return err
	}
	// Persist the shared message before dispatch. A stable message ID allows
	// safe resubmission after an ambiguous response. This demo explicitly
	// submits fan-out; a production ingress needs atomic enqueue or an outbox.
	start := time.Now()
	for seq := int64(1); seq <= 2; seq++ {
		m := message{Group: "demo", Seq: seq, ID: fmt.Sprintf("message-%d", seq), From: 1, Body: fmt.Sprintf("Hello group %d", seq)}
		if err := store.accept(ctx, m); err != nil {
			return err
		}
		if err := store.accept(ctx, m); err != nil {
			return err
		}
		report, err := handle.Run(ctx, m.ID, fanout{Message: metadata(m), Members: count})
		if err != nil {
			return err
		}
		if report.Status != search.Converged || !report.Data.Done || report.Data.Online != count/2 {
			return fmt.Errorf("incomplete fan-out: %+v", report.Data)
		}
		fmt.Printf("Message %d: %d shards; %d online intents\n", seq, report.Data.Shards, report.Data.Online)
	}
	// Offline synchronization reads the single shared history, ordered by
	// group sequence instead of the completion order of parallel workers.
	history, err := store.history(ctx, "demo", 1, 0, 100)
	if err != nil {
		return err
	}
	if len(history) != 2 || history[0].Seq != 1 || history[1].Seq != 2 {
		return fmt.Errorf("unexpected history: %+v", history)
	}
	var n int64
	if err := db.Model(&delivery{}).Count(&n).Error; err != nil {
		return err
	}
	if n != int64(2*(count/2)) {
		return fmt.Errorf("unexpected delivery intents: %d", n)
	}
	fmt.Printf("History: %d messages; delivery intents: %d\n", len(history), n)
	fmt.Printf("Local elapsed: %s (not network delivery throughput)\n", time.Since(start).Round(time.Millisecond))
	fmt.Println("Group chat demo complete")
	return nil
}

func main() {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	dir, err := os.MkdirTemp("", "stepharbor-chat-")
	if err != nil {
		log.Fatal(err)
	}
	defer os.RemoveAll(dir)
	if err := run(ctx, filepath.Join(dir, "chat.db"), maxMembers); err != nil {
		log.Fatal(err)
	}
}
