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
	"github.com/liangyt123/stepharbor/plugins/codec/record"
	gormqueue "github.com/liangyt123/stepharbor/plugins/storage/gorm"
	"github.com/liangyt123/stepharbor/plugins/storage/preset"
	"github.com/liangyt123/stepharbor/src/dag"
	"github.com/liangyt123/stepharbor/src/scheduler"
	"github.com/liangyt123/stepharbor/src/workflow"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type measurement struct {
	Framework string    `json:"framework"`
	Shape     string    `json:"shape"`
	Nodes     int       `json:"nodes"`
	Samples   []float64 `json:"milliseconds"`
}

func nodeID(index int) string { return "n" + strconv.Itoa(index) }

func workload(shape string, size int) ([]dag.Node[int], map[string]int, error) {
	nodes := make([]dag.Node[int], size)
	values := make(map[string]int, size)
	for i := range nodes {
		nodes[i] = dag.Node[int]{ID: nodeID(i), Input: 1}
		var parents []string
		switch {
		case i == 0:
		case shape == "chain":
			parents = []string{nodeID(i - 1)}
		case shape == "fanout" && i < size-1:
			nodes[i].Input = i
			parents = []string{nodeID(0)}
		case shape == "fanout":
			for k := 1; k < size-1; k++ {
				parents = append(parents, nodeID(k))
			}
		default:
			return nil, nil, fmt.Errorf("unknown graph shape %q", shape)
		}
		nodes[i].DependsOn = parents
		value := nodes[i].Input
		for _, parent := range parents {
			value += values[parent]
		}
		values[nodes[i].ID] = value
	}
	return nodes, values, nil
}

func run(ctx context.Context, shape string, count, trials int, parallel bool) (measurement, error) {
	m := measurement{Framework: "StepHarbor", Shape: shape, Nodes: count}
	nodes, expected, err := workload(shape, count)
	if err != nil {
		return m, err
	}
	dsn, err := url.Parse(os.Getenv("STEPBENCH_DSN"))
	if err != nil {
		return m, err
	}
	schema := fmt.Sprintf("step_%d", time.Now().UnixNano())
	admin, err := gorm.Open(postgres.Open(dsn.String()), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		return m, err
	}
	adminDB, err := admin.DB()
	if err != nil {
		return m, err
	}
	defer adminDB.Close()
	if err := admin.WithContext(ctx).Exec("CREATE SCHEMA " + schema).Error; err != nil {
		return m, err
	}
	settings := dsn.Query()
	settings.Set("search_path", schema)
	dsn.RawQuery = settings.Encode()
	db, err := gorm.Open(postgres.Open(dsn.String()), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		return m, err
	}
	pool, err := db.DB()
	if err != nil {
		return m, err
	}
	defer pool.Close()
	pool.SetMaxOpenConns(32)
	pool.SetMaxIdleConns(32)
	cfg := preset.SQL(gormqueue.Store{DB: db}, "cross", preset.WithWorkers(12))
	if parallel {
		cfg.Resources = scheduler.ResourceConfig{CPUSlots: 4, DatabaseSlots: 12, LiveSlots: 12}
	}
	app, err := stepharbor.Open(ctx, cfg)
	if err != nil {
		return m, err
	}
	defer app.Abort()
	plan, err := workflow.Flow(record.RecordOptions{}, "cross", "1",
		func(task dag.Task[int, int]) int { return task.Input },
		workflow.Compute("calculate", func(_ context.Context, task dag.Task[int, int]) (dag.Task[int, int], error) {
			for _, parent := range task.Parents {
				task.Input += parent.Value
			}
			return task, nil
		}))
	if err != nil {
		return m, err
	}
	graph, err := stepharbor.BindDAG(app, "cross", "1", dag.Limits{MaxNodes: count, MaxParallel: 12}, plan)
	if err != nil {
		return m, err
	}
	if err := app.Start(ctx); err != nil {
		return m, err
	}
	for i := 0; i <= trials; i++ {
		id := "run" + strconv.Itoa(i)
		started := time.Now()
		out, err := graph.Run(ctx, id, nodes)
		elapsed := time.Since(started)
		if err != nil {
			return m, err
		}
		if !out.Done() || len(out.Values) != count {
			return m, fmt.Errorf("incomplete graph %s: %d results", id, len(out.Values))
		}
		for id, want := range expected {
			if got, ok := out.Values[id]; !ok || got != want {
				return m, fmt.Errorf("node %s: got %d, want %d", id, got, want)
			}
		}
		if i != 0 {
			m.Samples = append(m.Samples, float64(elapsed)/float64(time.Millisecond))
		}
	}
	return m, nil
}

func main() {
	shape := flag.String("shape", "chain", "chain or fanout")
	nodes := flag.Int("nodes", 32, "number of graph nodes")
	trials := flag.Int("trials", 5, "timed runs after one warmup")
	parallel := flag.Bool("parallel", false, "use live 12, database 12, CPU 4")
	flag.Parse()
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	m, err := run(ctx, *shape, *nodes, *trials, *parallel)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if err := json.NewEncoder(os.Stdout).Encode(m); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
