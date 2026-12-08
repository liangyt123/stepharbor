package main

import recordcodec "github.com/liangyt123/stepharbor/plugins/codec/record"
import appstorage "github.com/liangyt123/stepharbor/plugins/storage/application"

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/liangyt123/stepharbor"
	gormqueue "github.com/liangyt123/stepharbor/plugins/storage/gorm"
	"github.com/liangyt123/stepharbor/src/worker"
)

func TestPaymentEndToEnd(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := run(ctx, t.TempDir(), true); err != nil {
		t.Fatal(err)
	}
}

func TestProviderIdempotency(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	path := filepath.Join(dir, "channel.db")
	db, closeDB, err := openDB(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&channelPayment{}, &channelRefund{}); err != nil {
		t.Fatal(err)
	}
	p := &provider{db: db}
	s := payment{ID: "order", Amount: 100, Currency: "USD"}
	for i := 0; i < 3; i++ {
		if err := p.submit(ctx, s, "key"); err != nil {
			t.Fatal(err)
		}
	}
	conflict := s
	conflict.Amount++
	if err := p.submit(ctx, conflict, "key"); err == nil {
		t.Fatal("conflicting charge accepted")
	}
	if err := p.decide(ctx, s.ID, "paid"); err != nil {
		t.Fatal(err)
	}
	if err := p.decide(ctx, s.ID, "cancelled"); err == nil {
		t.Fatal("captured payment cancelled")
	}
	r := refund{ID: "r1", OrderID: s.ID, Amount: 40}
	if err := p.refund(ctx, r); err != nil {
		t.Fatal(err)
	}
	// Restart the provider: the idempotency record must survive.
	if err := closeDB(); err != nil {
		t.Fatal(err)
	}
	db, closeDB, err = openDB(path)
	if err != nil {
		t.Fatal(err)
	}
	defer closeDB()
	p = &provider{db: db}
	if err := p.submit(ctx, s, "key"); err != nil {
		t.Fatal(err)
	}
	if err := p.refund(ctx, r); err != nil {
		t.Fatal(err)
	}
	if err := p.refund(ctx, refund{ID: "r2", OrderID: s.ID, Amount: 61}); err == nil {
		t.Fatal("over-refund accepted")
	}
	if err := p.refund(ctx, refund{ID: "r2", OrderID: s.ID, Amount: 60}); err != nil {
		t.Fatal(err)
	}
	got, err := p.inspect(ctx, s.ID)
	if err != nil || got.Refunded != 100 {
		t.Fatalf("channel receipt: %+v, %v", got, err)
	}
}

func TestPaymentRestartAndDuplicateReconciliation(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	dir := t.TempDir()
	db, closeDB, err := openDB(filepath.Join(dir, "merchant.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer closeDB()
	remote, closeRemote, err := openDB(filepath.Join(dir, "channel.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer closeRemote()
	if err := db.AutoMigrate(&ledgerEntry{}); err != nil {
		t.Fatal(err)
	}
	if err := remote.AutoMigrate(&channelPayment{}, &channelRefund{}); err != nil {
		t.Fatal(err)
	}
	p := &provider{db: remote}
	order := payment{ID: "restart", Amount: 100, Currency: "USD"}
	cfg := stepharbor.Config{Storage: appstorage.SQL(gormqueue.Store{DB: db}, "restart"), Workers: 1, ConfigureWorker: func(_ stepharbor.WorkerInfo, cfg *worker.Config) error {
		// Keep crash-recovery leases within the test lifetime.
		cfg.Lease = 2 * time.Second
		cfg.Timeout = time.Second
		return nil
	}, RecordCodec: recordcodec.RecordOptions{}}
	plan, err := paymentPlan(p, 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	app, err := stepharbor.Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	h, err := stepharbor.Bind(app, plan)
	if err != nil {
		t.Fatal(err)
	}
	if err := app.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if err := h.Submit(ctx, order.ID, order); err != nil {
		t.Fatal(err)
	}
	request, err := waitRequest(ctx, p, order.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := app.Close(); err != nil {
		t.Fatal(err)
	}
	if err := p.decide(ctx, order.ID, "paid"); err != nil {
		t.Fatal(err)
	}
	// Reopen the same merchant storage and bind identical plan versions.
	app2, err := stepharbor.Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer app2.Close()
	h2, err := stepharbor.Bind(app2, plan)
	if err != nil {
		t.Fatal(err)
	}
	rec, err := reconcilePlan(p)
	if err != nil {
		t.Fatal(err)
	}
	rh, err := stepharbor.Bind(app2, rec)
	if err != nil {
		t.Fatal(err)
	}
	if err := app2.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if err := h2.Signal(ctx, order.ID, request.Key, []byte("changed")); err != nil {
		t.Fatal(err)
	}
	result, err := h2.Await(ctx, order.ID)
	if err != nil || result.Status != "paid" {
		t.Fatalf("recovered result: %+v, %v", result, err)
	}
	for _, id := range []string{"reconcile-a", "reconcile-b"} {
		result, err := rh.Run(ctx, id, order)
		if err != nil || result.Status != "paid" {
			t.Fatalf("reconcile: %+v, %v", result, err)
		}
	}
	var n int64
	if err := db.Model(&ledgerEntry{}).Count(&n).Error; err != nil || n != 1 {
		t.Fatalf("expected one capture receipt, got %d, %v", n, err)
	}
}

func TestNormalPayment(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := run(ctx, t.TempDir(), false); err != nil {
		t.Fatal(err)
	}
}
