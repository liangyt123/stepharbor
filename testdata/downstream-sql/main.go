// Independent PostgreSQL consumer. Use only a disposable integration database.
package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"time"

	"github.com/liangyt123/stepharbor"
	"github.com/liangyt123/stepharbor/plugins/codec/record"
	gormqueue "github.com/liangyt123/stepharbor/plugins/storage/gorm"
	sqljoin "github.com/liangyt123/stepharbor/plugins/storage/orchestration"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func main() {
	dsn := os.Getenv("STEPHARBOR_POSTGRES_TEST_DSN")
	if dsn == "" {
		log.Fatal("requires a disposable PostgreSQL database")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		log.Fatal(err)
	}
	conn, err := db.DB()
	if err != nil {
		log.Fatal(err)
	}
	defer conn.Close()
	id := fmt.Sprintf("consumer_%d", time.Now().UnixNano())
	cfg := stepharbor.Config{Storage: sqljoin.Storage(gormqueue.Store{DB: db}, id), RecordCodec: record.RecordOptions{}}
	got, err := stepharbor.RunTask(ctx, cfg, "double", "1", id, 21, func(_ context.Context, n int) (int, error) { return n * 2, nil })
	if err != nil || got != 42 {
		log.Fatalf("got %d, want 42, err %v", got, err)
	}
	fmt.Printf("Result: %d\n", got)
}
