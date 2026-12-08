package main

import (
	"context"
	"errors"
	"time"

	"gorm.io/gorm"
)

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
