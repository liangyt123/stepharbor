package sqlite

import (
	"errors"
	"path/filepath"
	"testing"

	"gorm.io/gorm"
)

func TestSQLitePrimaryKeyConstraintIsTranslated(t *testing.T) {
	dsn := filepath.Join(t.TempDir(), "duplicate.db") + "?_busy_timeout=5000&_journal_mode=WAL"
	db, err := openSQLiteDB(dsn)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	if err := db.Exec("CREATE TABLE workflow_jobs (id TEXT PRIMARY KEY)").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("INSERT INTO workflow_jobs (id) VALUES (?)", "run-1").Error; err != nil {
		t.Fatal(err)
	}
	err = db.Exec("INSERT INTO workflow_jobs (id) VALUES (?)", "run-1").Error
	if !errors.Is(err, gorm.ErrDuplicatedKey) {
		t.Fatalf("duplicate primary key error = %v, want gorm.ErrDuplicatedKey", err)
	}
}
