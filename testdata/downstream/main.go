// This is ordinary consumer code. CI copies it into a fresh Go module.
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"time"

	"github.com/liangyt123/stepharbor"
	"github.com/liangyt123/stepharbor/plugins/codec/record"
	"github.com/liangyt123/stepharbor/plugins/config"
	"github.com/liangyt123/stepharbor/plugins/storage/sqlite"
)

type settings struct {
	Database string `json:"database" yaml:"database" env:"APP_DATABASE"`
	Workers  int    `json:"workers" yaml:"workers" env:"APP_WORKERS"`
}

func settingsFor(path string) (settings, error) {
	return config.Load(path, config.Options[settings]{
		Defaults: func() settings { return settings{Database: "app.db", Workers: 2} },
		Validate: func(cfg settings) error {
			if cfg.Database == "" || cfg.Workers < 1 || cfg.Workers > 1000 {
				return errors.New("invalid application settings")
			}
			return nil
		},
	})
}

func double(_ context.Context, n int) (int, error) { return n * 2, nil }

func applicationConfig(cfg settings) stepharbor.Config {
	return stepharbor.Config{Storage: sqlite.Storage(cfg.Database), RecordCodec: record.RecordOptions{}, Workers: cfg.Workers}
}

func run(ctx context.Context, cfg settings, id string) (int, error) {
	return stepharbor.RunTask(ctx, applicationConfig(cfg), "double", "1", id, 21, double)
}

func main() {
	cfg, err := settingsFor(os.Getenv("APP_CONFIG"))
	if err != nil {
		log.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	id := os.Getenv("APP_JOB_ID")
	if id == "" {
		id = "first"
	}
	result, err := run(ctx, cfg, id)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("Result: %d\n", result)
}
