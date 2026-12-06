package main

import (
	"context"
	"errors"
	"time"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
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
