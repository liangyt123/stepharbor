package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"time"

	"github.com/liangyt123/stepharbor"
	gormqueue "github.com/liangyt123/stepharbor/plugins/storage/gorm"
	"github.com/liangyt123/stepharbor/plugins/storage/preset"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func run(ctx context.Context, trials int) ([]float64, error) {
	dsn, err := url.Parse(os.Getenv("STEPBENCH_DSN"))
	if err != nil {
		return nil, err
	}
	schema := fmt.Sprintf("task_%d", time.Now().UnixNano())
	admin, err := gorm.Open(postgres.Open(dsn.String()), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		return nil, err
	}
	adminDB, err := admin.DB()
	if err != nil {
		return nil, err
	}
	defer adminDB.Close()
	if err := admin.WithContext(ctx).Exec("CREATE SCHEMA " + schema).Error; err != nil {
		return nil, err
	}
	settings := dsn.Query()
	settings.Set("search_path", schema)
	dsn.RawQuery = settings.Encode()
	db, err := gorm.Open(postgres.Open(dsn.String()), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		return nil, err
	}
	pool, err := db.DB()
	if err != nil {
		return nil, err
	}
	defer pool.Close()
	pool.SetMaxOpenConns(32)
	pool.SetMaxIdleConns(32)
	app, err := stepharbor.Open(ctx, preset.SQL(gormqueue.Store{DB: db}, "cross", preset.WithWorkers(12)))
	if err != nil {
		return nil, err
	}
	defer app.Abort()
	task, err := stepharbor.BindTask(app, "increment", "1", func(_ context.Context, input int) (int, error) {
		return input + 1, nil
	})
	if err != nil {
		return nil, err
	}
	if err := app.Start(ctx); err != nil {
		return nil, err
	}
	measurements := make([]float64, 0, trials)
	for i := 0; i < 8+trials; i++ {
		id := strconv.Itoa(i)
		started := time.Now()
		output, err := task.Run(ctx, id, i)
		elapsed := time.Since(started)
		if err != nil || output != i+1 {
			return nil, fmt.Errorf("job %d: output=%d err=%v", i, output, err)
		}
		if i >= 8 {
			measurements = append(measurements, float64(elapsed)/float64(time.Millisecond))
		}
	}
	return measurements, nil
}

func main() {
	trials := flag.Int("trials", 30, "timed jobs after eight warmups")
	flag.Parse()
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	times, err := run(ctx, *trials)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if err := json.NewEncoder(os.Stdout).Encode(map[string]any{"framework": "StepHarbor", "shape": "task", "nodes": 1, "milliseconds": times}); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
