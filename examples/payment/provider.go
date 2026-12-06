package main

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"gorm.io/gorm"
)

// The provider owns a separate database: a local rollback cannot undo a charge.
type channelPayment struct {
	ID       string `gorm:"primaryKey"`
	Amount   int64
	Currency string
	Key      string
	Status   string
	Refunded int64
}

type channelRefund struct {
	ID      string `gorm:"primaryKey"`
	OrderID string
	Amount  int64
}

type provider struct {
	db *gorm.DB
	mu sync.Mutex
}

func (p *provider) submit(ctx context.Context, s payment, key string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var old channelPayment
		err := tx.First(&old, "id = ?", s.ID).Error
		if err == nil {
			if old.Amount != s.Amount || old.Currency != s.Currency || old.Key != key {
				return errors.New("channel idempotency conflict")
			}
			return nil
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		return tx.Create(&channelPayment{ID: s.ID, Amount: s.Amount, Currency: s.Currency, Key: key, Status: "pending"}).Error
	})
}

func (p *provider) inspect(ctx context.Context, id string) (channelPayment, error) {
	var r channelPayment
	err := p.db.WithContext(ctx).First(&r, "id = ?", id).Error
	return r, err
}

// A simulator-controlled terminal decision is immutable. Cancellation and capture
// compete at the channel, not by cancelling the local workflow.
func (p *provider) decide(ctx context.Context, id, status string) error {
	if status != "paid" && status != "declined" && status != "cancelled" {
		return errors.New("invalid channel decision")
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var r channelPayment
		if err := tx.First(&r, "id = ?", id).Error; err != nil {
			return err
		}
		if r.Status == status {
			return nil
		}
		if r.Status != "pending" {
			return fmt.Errorf("channel already %s", r.Status)
		}
		return tx.Model(&r).Update("status", status).Error
	})
}

// Refunds have their own stable IDs. The channel enforces the cumulative cap
// transactionally; retries return the original receipt, not another refund.
func (p *provider) refund(ctx context.Context, r refund) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var old channelRefund
		err := tx.First(&old, "id = ?", r.ID).Error
		if err == nil {
			if old.OrderID != r.OrderID || old.Amount != r.Amount {
				return errors.New("refund idempotency conflict")
			}
			return nil
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		var paid channelPayment
		if err := tx.First(&paid, "id = ?", r.OrderID).Error; err != nil {
			return err
		}
		if paid.Status != "paid" || r.Amount <= 0 || r.Amount > paid.Amount-paid.Refunded {
			return errors.New("refund exceeds captured amount or payment not captured")
		}
		if err := tx.Create(&channelRefund{ID: r.ID, OrderID: r.OrderID, Amount: r.Amount}).Error; err != nil {
			return err
		}
		return tx.Model(&paid).Update("refunded", paid.Refunded+r.Amount).Error
	})
}
