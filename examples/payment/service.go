package main

import recordcodec "github.com/liangyt123/stepharbor/plugins/codec/record"
import appstorage "github.com/liangyt123/stepharbor/plugins/storage/application"

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"

	"gorm.io/gorm"

	"github.com/liangyt123/stepharbor"
	gormqueue "github.com/liangyt123/stepharbor/plugins/storage/gorm"
)

type paymentRequest struct {
	ID       string `gorm:"primaryKey"`
	Amount   int64
	Currency string
}

type refundRequest struct {
	ID      string `gorm:"primaryKey"`
	OrderID string
	Amount  int64
}

type reconciliationRequest struct {
	ID      string `gorm:"primaryKey"`
	OrderID string
}

var (
	errInvalidRequest = errors.New("invalid request")
	errConflict       = errors.New("conflicting request identity")
	errExisting       = errors.New("request already accepted")
)

type paymentService struct {
	db          *gorm.DB
	channel     *provider
	app         *stepharbor.App
	payments    *stepharbor.Handle[payment, payment]
	refunds     *stepharbor.Handle[refund, refund]
	reconcile   *stepharbor.Handle[payment, payment]
	closeDB     func() error
	closeRemote func() error
}

func openPayment(ctx context.Context, dir string, timeout time.Duration) (*paymentService, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	db, closeDB, err := openDB(filepath.Join(dir, "merchant.db"))
	if err != nil {
		return nil, err
	}
	remote, closeRemote, err := openDB(filepath.Join(dir, "channel.db"))
	if err != nil {
		_ = closeDB()
		return nil, err
	}
	fail := func(err error) (*paymentService, error) {
		_ = closeRemote()
		_ = closeDB()
		return nil, err
	}
	if err := db.AutoMigrate(&paymentRequest{}, &refundRequest{}, &reconciliationRequest{}, &ledgerEntry{}); err != nil {
		return fail(err)
	}
	if err := remote.AutoMigrate(&channelPayment{}, &channelRefund{}); err != nil {
		return fail(err)
	}
	p := &provider{db: remote}
	pay, err := paymentPlan(p, timeout)
	if err != nil {
		return fail(err)
	}
	rec, err := reconcilePlan(p)
	if err != nil {
		return fail(err)
	}
	ref, err := refundPlan(p)
	if err != nil {
		return fail(err)
	}
	app, err := stepharbor.Open(ctx, stepharbor.Config{Storage: appstorage.SQL(gormqueue.Store{DB: db}, "payment_demo"), Workers: 2, RecordCodec: recordcodec.RecordOptions{}})
	if err != nil {
		return fail(err)
	}
	s := &paymentService{db: db, channel: p, app: app, closeDB: closeDB, closeRemote: closeRemote}
	s.payments, err = stepharbor.Bind(app, pay)
	if err == nil {
		s.refunds, err = stepharbor.Bind(app, ref)
	}
	if err == nil {
		s.reconcile, err = stepharbor.Bind(app, rec)
	}
	if err == nil {
		err = app.Start(ctx)
	}
	if err != nil {
		s.Close()
		return nil, err
	}
	return s, nil
}

func (s *paymentService) Close() {
	_ = s.app.Close()
	_ = s.closeRemote()
	_ = s.closeDB()
}

// Atomic admission stores immutable request identity beside the initial job.
func submitRequest[T comparable, Q, R any](ctx context.Context, h *stepharbor.Handle[Q, R], id string, row T, input Q) error {
	if id == "" || len(id) > 128 {
		return errInvalidRequest
	}
	err := h.Submit(ctx, id, input, stepharbor.WithWrite(gormqueue.Write(func(tx *gorm.DB) error {
		var old T
		err := tx.First(&old, "id = ?", id).Error
		if err == nil {
			if old != row {
				return errConflict
			}
			return errExisting
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		return tx.Create(&row).Error
	})))
	if errors.Is(err, errExisting) {
		_, err = h.Status(ctx, id)
	}
	return err
}
