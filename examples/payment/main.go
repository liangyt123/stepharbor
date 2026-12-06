// Payment demonstrates durable asynchronous settlement and refunds using fake money.
package main

import (
	"context"
	"errors"
	"flag"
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
)

// Each side has its own persistent SQLite file and connection.
func openDB(path string) (*gorm.DB, func() error, error) {
	db, err := gorm.Open(sqlite.Open(path+"?_busy_timeout=5000"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		return nil, nil, err
	}
	conn, err := db.DB()
	if err != nil {
		return nil, nil, err
	}
	conn.SetMaxOpenConns(1)
	return db, conn.Close, nil
}

// Wait for the simulated channel to receive the request and issue its callback key.
func waitRequest(ctx context.Context, p *provider, id string) (channelPayment, error) {
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		r, err := p.inspect(ctx, id)
		if err == nil {
			return r, nil
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return r, err
		}
		select {
		case <-ctx.Done():
			return r, ctx.Err()
		case <-ticker.C:
		}
	}
}

func run(ctx context.Context, dir string, demonstrateTimeout bool) error {
	db, closeDB, err := openDB(filepath.Join(dir, "merchant.db"))
	if err != nil {
		return err
	}
	defer closeDB()
	remote, closeRemote, err := openDB(filepath.Join(dir, "channel.db"))
	if err != nil {
		return err
	}
	defer closeRemote()
	if err := db.AutoMigrate(&ledgerEntry{}); err != nil {
		return err
	}
	if err := remote.AutoMigrate(&channelPayment{}, &channelRefund{}); err != nil {
		return err
	}
	p := &provider{db: remote}
	// Bind business plans before starting the durable workers.
	app, err := stepharbor.Open(ctx, stepharbor.Config{Storage: stepharbor.SQL(gormqueue.Store{DB: db}, "payment_demo"), Workers: 2})
	if err != nil {
		return err
	}
	defer app.Close()
	pay, err := paymentPlan(p, 2*time.Second)
	if err != nil {
		return err
	}
	rec, err := reconcilePlan(p)
	if err != nil {
		return err
	}
	ref, err := refundPlan(p)
	if err != nil {
		return err
	}
	payments, err := stepharbor.Bind(app, pay)
	if err != nil {
		return err
	}
	reconcile, err := stepharbor.Bind(app, rec)
	if err != nil {
		return err
	}
	refunds, err := stepharbor.Bind(app, ref)
	if err != nil {
		return err
	}
	if err := app.Start(ctx); err != nil {
		return err
	}
	// The logical order ID is stable across retries; duplicate submissions
	// must be reconciled with the existing job, not assigned a fresh ID.
	order := payment{ID: "order-001", Amount: 10000, Currency: "USD"}
	if err := payments.Submit(ctx, order.ID, order); err != nil {
		return err
	}
	req, err := waitRequest(ctx, p, order.ID)
	if err != nil {
		return err
	}
	if err := p.decide(ctx, order.ID, "paid"); err != nil {
		return err
	}
	if err := payments.Signal(ctx, order.ID, req.Key, []byte("changed")); err != nil {
		return err
	}
	paid, err := payments.Await(ctx, order.ID)
	if err != nil {
		return err
	}
	if paid.Status != "paid" {
		return fmt.Errorf("expected paid, got %s", paid.Status)
	}
	fmt.Println("Payment: paid")
	if demonstrateTimeout {
		// No callback arrives for the second order. A timeout is not a decline.
		late := payment{ID: "order-002", Amount: 5000, Currency: "USD"}
		if err := payments.Submit(ctx, late.ID, late); err != nil {
			return err
		}
		if _, err := waitRequest(ctx, p, late.ID); err != nil {
			return err
		}
		unknown, err := payments.Await(ctx, late.ID)
		if err != nil {
			return err
		}
		if unknown.Status != "unknown" {
			return fmt.Errorf("expected unknown, got %s", unknown.Status)
		}
		fmt.Println("Timeout: unknown")
		if err := p.decide(ctx, late.ID, "paid"); err != nil {
			return err
		}
		// Query only; do not submit a new charge after a lost callback.
		resolved, err := reconcile.Run(ctx, "reconcile-001", late)
		if err != nil {
			return err
		}
		if resolved.Status != "paid" {
			return fmt.Errorf("expected reconciled payment, got %s", resolved.Status)
		}
		fmt.Println("Reconciliation: paid")
	}
	for _, r := range []refund{
		{ID: "refund-001", OrderID: order.ID, Amount: 2500},
		{ID: "refund-002", OrderID: order.ID, Amount: 7500},
	} {
		result, err := refunds.Run(ctx, r.ID, r)
		if err != nil {
			return err
		}
		if result.Status != "refunded" {
			return fmt.Errorf("refund incomplete: %s", result.Status)
		}
		fmt.Printf("Refund: %d minor units\n", r.Amount)
	}
	var entries []ledgerEntry
	if err := db.WithContext(ctx).Order("id").Find(&entries).Error; err != nil {
		return err
	}
	var net int64
	for _, e := range entries {
		net += e.Amount
	}
	if demonstrateTimeout && (len(entries) != 4 || net != 5000) || !demonstrateTimeout && (len(entries) != 3 || net != 0) {
		return fmt.Errorf("unexpected journal: %d entries, net %d", len(entries), net)
	}
	fmt.Printf("Journal: %d entries; net=%d minor units\n", len(entries), net)
	fmt.Println("Payment demo complete")
	return nil
}

func main() {
	timeoutDemo := flag.Bool("timeout-demo", false, "also demonstrate timeout and reconciliation")
	flag.Parse()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	dir, err := os.MkdirTemp("", "stepharbor-payment-")
	if err != nil {
		log.Fatal(err)
	}
	defer os.RemoveAll(dir)
	if err := run(ctx, dir, *timeoutDemo); err != nil {
		log.Fatal(err)
	}
}
