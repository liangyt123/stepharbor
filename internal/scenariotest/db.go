// Package scenariotest provides disposable database fixtures for example tests.
package scenariotest

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/libtnb/sqlite"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func Open(t *testing.T, backend string, tables ...any) *gorm.DB {
	t.Helper()
	var dialector gorm.Dialector
	switch backend {
	case "sqlite":
		dialector = sqlite.Open(filepath.Join(t.TempDir(), "scenario.db") + "?_pragma=busy_timeout(5000)")
	case "postgres":
		dsn := os.Getenv("STEPHARBOR_POSTGRES_TEST_DSN")
		if dsn == "" {
			t.Skip("requires test PostgreSQL")
		}
		dialector = postgres.Open(dsn)
	case "mysql":
		dsn := os.Getenv("STEPHARBOR_MYSQL_TEST_DSN")
		if dsn == "" {
			t.Skip("requires test MySQL")
		}
		dialector = mysql.Open(dsn)
	default:
		t.Fatalf("unknown backend %q", backend)
	}
	var log logger.Interface = logger.Default.LogMode(logger.Silent)
	var profile *sqlProfile
	if os.Getenv("STEPHARBOR_SCENARIO_PROFILE") == "1" {
		profile = &sqlProfile{rows: make(map[string]statement)}
		log = profile
	}
	db, err := gorm.Open(dialector, &gorm.Config{Logger: log})
	if err != nil {
		t.Fatal(err)
	}
	conn, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if backend == "sqlite" {
		conn.SetMaxOpenConns(1)
	} else {
		conn.SetMaxOpenConns(24)
		conn.SetMaxIdleConns(24)
	}
	// These are example-owned tables in the dedicated CI test database.
	// Do not point test DSNs at a production database.
	if err := db.Migrator().DropTable(tables...); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Migrator().DropTable(tables...); err != nil {
			t.Error(err)
		}
	})
	if profile != nil {
		startSQLProfile(t, backend, conn, profile)
	}
	return db
}

func Size(normal, load int) int {
	if os.Getenv("STEPHARBOR_SCENARIO_LOAD") == "1" {
		return load
	}
	return normal
}
