package main

import (
	"context"
	"fmt"
	"os"

	"github.com/libtnb/sqlite"
	gormmysql "gorm.io/driver/mysql"
	gormpostgres "gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	gormqueue "github.com/liangyt123/stepharbor/plugins/storage/gorm"
)

type serviceConfig struct {
	address, callbackURL, callbackToken string
	understandURL, decideURL, reviewURL string
	workers, claimBatch, memoryVersion  int
}

func loadConfig(demo bool) serviceConfig {
	address := env("HTTP_ADDR", "127.0.0.1:8080")
	cfg := serviceConfig{
		address:       address,
		callbackURL:   env("CALLBACK_URL", "http://"+address+"/internal/moderation/callback"),
		callbackToken: env("CALLBACK_TOKEN", "demo-callback-token"),
		understandURL: env("UNDERSTAND_URL", "http://127.0.0.1:8081"),
		decideURL:     env("DECIDE_URL", "http://127.0.0.1:8082"),
		reviewURL:     env("REVIEW_URL", "http://127.0.0.1:8083"),
		workers:       envInt("WORKERS", 12),
		claimBatch:    envInt("CLAIM_BATCH", 12),
		memoryVersion: envInt("MEMORY_VERSION", 1),
	}
	if demo {
		cfg.workers, cfg.claimBatch = 1, 1
	}
	return cfg
}

func migrateCheckpoints(ctx context.Context, db *gorm.DB, store gormqueue.Store) error {
	// Translate existing checkpoints before starting the renamed workflow.
	if err := db.WithContext(ctx).Table(store.Tables.Jobs).
		Where("kind = ? AND version = ? AND state <> ?", "postmatch.recall", "v1", "done").
		Update("kind", "postmatch.match").Error; err != nil {
		return fmt.Errorf("rename Postmatch checkpoint: %w", err)
	}
	return nil
}

func openDB(demo bool) (*gorm.DB, error) {
	if demo {
		return gorm.Open(sqlite.Open(env("DEMO_DB", "postmatch.db")+"?_pragma=busy_timeout(5000)"), &gorm.Config{
			Logger: logger.Default.LogMode(logger.Silent),
		})
	}
	driver, dsn := env("DB_DRIVER", "postgres"), os.Getenv("DB_DSN")
	if dsn == "" {
		if driver == "mysql" {
			dsn = "postmatch:local-only@tcp(127.0.0.1:3306)/postmatch?parseTime=true"
		} else {
			dsn = "postgres://postmatch:local-only@127.0.0.1:5432/postmatch?sslmode=disable"
		}
	}
	var dialector gorm.Dialector
	if driver == "postgres" {
		dialector = gormpostgres.Open(dsn)
	} else if driver == "mysql" {
		dialector = gormmysql.Open(dsn)
	} else {
		return nil, fmt.Errorf("unsupported DB_DRIVER %q (use postgres or mysql)", driver)
	}
	return gorm.Open(dialector, &gorm.Config{})
}
func env(k, fallback string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return fallback
}
func envInt(k string, fallback int) int {
	var n int
	if _, err := fmt.Sscan(os.Getenv(k), &n); err != nil || n < 1 {
		return fallback
	}
	return n
}
