package gorm

import (
	"gorm.io/gorm"
	"testing"
)

func TestWriteRejectsForeignTransaction(t *testing.T) {
	called := false
	write := Write(func(*gorm.DB) error { called = true; return nil })
	if err := write(nil); err == nil || called {
		t.Fatal("foreign transaction accepted")
	}
	var db *gorm.DB
	if err := write(db); err == nil || called {
		t.Fatal("nil GORM transaction accepted")
	}
	if Write(nil) != nil {
		t.Fatal("nil callback accepted")
	}
}
