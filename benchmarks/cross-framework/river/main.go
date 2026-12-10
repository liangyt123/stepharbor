package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivermigrate"
	"github.com/riverqueue/river/rivertype"
)

type args struct {
	Input int `json:"input"`
}

func (args) Kind() string { return "increment" }

type worker struct{ river.WorkerDefaults[args] }

func (*worker) Work(ctx context.Context, job *river.Job[args]) error {
	return river.RecordOutput(ctx, job.Args.Input+1)
}

func run(ctx context.Context, trials int, cooldown time.Duration) ([]float64, error) {
	dsn := os.Getenv("STEPBENCH_DSN")
	admin, err := pgxpool.New(ctx, dsn)
	if err != nil {
		return nil, err
	}
	defer admin.Close()
	schema := fmt.Sprintf("river_%d", time.Now().UnixNano())
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		return nil, err
	}
	config, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, err
	}
	config.ConnConfig.RuntimeParams["search_path"] = schema
	config.MaxConns = 32
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		return nil, err
	}
	defer pool.Close()
	driver := riverpgxv5.New(pool)
	migrator, err := rivermigrate.New(driver, &rivermigrate.Config{Schema: schema})
	if err != nil {
		return nil, err
	}
	if _, err := migrator.Migrate(ctx, rivermigrate.DirectionUp, nil); err != nil {
		return nil, err
	}
	workers := river.NewWorkers()
	river.AddWorker(workers, &worker{})
	client, err := river.NewClient(driver, &river.Config{
		Schema: schema, FetchCooldown: cooldown,
		Queues: map[string]river.QueueConfig{river.QueueDefault: {MaxWorkers: 12}}, Workers: workers,
	})
	if err != nil {
		return nil, err
	}
	events, release := client.Subscribe(river.EventKindJobCompleted, river.EventKindJobFailed)
	defer release()
	if err := client.Start(ctx); err != nil {
		return nil, err
	}
	defer client.Stop(ctx)
	measurements := make([]float64, 0, trials)
	for i := 0; i < 8+trials; i++ {
		started := time.Now()
		inserted, err := client.Insert(ctx, args{Input: i}, nil)
		if err != nil {
			return nil, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case event := <-events:
			if event == nil || event.Kind != river.EventKindJobCompleted || event.Job.ID != inserted.Job.ID {
				return nil, fmt.Errorf("unexpected River job event: %+v", event)
			}
		}
		job, err := client.JobGet(ctx, inserted.Job.ID)
		if err != nil {
			return nil, err
		}
		var output int
		err = json.Unmarshal(job.Output(), &output)
		elapsed := time.Since(started)
		if err != nil || job.State != rivertype.JobStateCompleted || output != i+1 {
			return nil, fmt.Errorf("job %d: state=%s output=%d err=%v", i, job.State, output, err)
		}
		if i >= 8 {
			measurements = append(measurements, float64(elapsed)/float64(time.Millisecond))
		}
	}
	return measurements, nil
}

func main() {
	trials := flag.Int("trials", 30, "timed jobs after eight warmups")
	cooldown := flag.Duration("fetch-cooldown", 0, "override River fetch cooldown")
	flag.Parse()
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	times, err := run(ctx, *trials, *cooldown)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if err := json.NewEncoder(os.Stdout).Encode(map[string]any{"framework": "River OSS", "shape": "task", "nodes": 1, "milliseconds": times}); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
