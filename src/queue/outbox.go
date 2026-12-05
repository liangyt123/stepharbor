package queue

import (
	"context"
	"errors"
	"time"
)

type OutboxConfig struct {
	Batch   int
	Lease   time.Duration
	Poll    time.Duration
	OnError func(error)
}

// RunOutbox publishes committed queue changes and acknowledges each message
// only after the notifier accepts it. A crash between publish and ack may
// replay a notification; consumers must always re-check the durable store.
func RunOutbox(ctx context.Context, store OutboxStore, notifier Notifier, config OutboxConfig) error {
	if store == nil || notifier == nil {
		return errors.New("queue: outbox store and notifier are required")
	}
	if config.Batch <= 0 {
		config.Batch = 64
	}
	if config.Lease <= 0 {
		config.Lease = 30 * time.Second
	}
	if config.Poll <= 0 {
		config.Poll = 250 * time.Millisecond
	}
	if config.Batch > 1000 || config.Lease < time.Millisecond || config.Lease > 24*time.Hour || config.Poll <= 0 {
		return errors.New("queue: invalid outbox limits")
	}
	for ctx.Err() == nil {
		messages, err := store.ClaimOutbox(ctx, config.Batch, config.Lease)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			if config.OnError != nil {
				config.OnError(err)
			}
			if !waitContext(ctx, config.Poll) {
				return nil
			}
			continue
		}
		if len(messages) == 0 {
			if !waitContext(ctx, config.Poll) {
				return nil
			}
			continue
		}
		for _, message := range messages {
			if err := notifier.Publish(ctx, message); err != nil {
				if ctx.Err() != nil {
					return nil
				}
				if config.OnError != nil {
					config.OnError(err)
				}
				continue
			}
			if err := store.AckOutbox(ctx, message); err != nil {
				if ctx.Err() != nil {
					return nil
				}
				if config.OnError != nil {
					config.OnError(err)
				}
			}
		}
	}
	return nil
}

func waitContext(ctx context.Context, delay time.Duration) bool {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}
