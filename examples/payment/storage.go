package main

import (
	sqliteDriver "github.com/libtnb/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// Each side has its own persistent SQLite file and connection.
func openDB(path string) (*gorm.DB, func() error, error) {
	db, err := gorm.Open(sqliteDriver.Open(path+"?_busy_timeout=5000"), &gorm.Config{
		TranslateError: true,
		Logger:         logger.Default.LogMode(logger.Silent),
	})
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
