package stepbench

import (
	"context"
	"database/sql"
	"encoding/base64"
	"fmt"
	"maps"
	"os"
	"sort"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/liangyt123/stepharbor"
	"github.com/liangyt123/stepharbor/plugins/codec/record"
	gormqueue "github.com/liangyt123/stepharbor/plugins/storage/gorm"
	"github.com/liangyt123/stepharbor/plugins/storage/preset"
	redisqueue "github.com/liangyt123/stepharbor/plugins/storage/redis"
	"github.com/liangyt123/stepharbor/src/dag"
	"github.com/liangyt123/stepharbor/src/queue"
	"github.com/liangyt123/stepharbor/src/scheduler"
	"github.com/liangyt123/stepharbor/src/search"
	"github.com/liangyt123/stepharbor/src/workflow"
	"github.com/redis/go-redis/v9"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

var workerCounts = []int{1, 4, 8, 12, 24}

func openApp(b *testing.B, backend string, workers int, resources ...scheduler.ResourceConfig) (*stepharbor.App, context.Context) {
	b.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	var cfg stepharbor.Config
	var sqlDB *sql.DB
	var db *gorm.DB
	var redisClient *redis.Client
	var prefix string
	var err error

	switch backend {
	case "memory":
		cfg = preset.Memory(preset.WithWorkers(workers))
	case "postgres":
		dsn := os.Getenv("STEPHARBOR_POSTGRES_TEST_DSN")
		if dsn == "" {
			cancel()
			b.Skip("set STEPHARBOR_POSTGRES_TEST_DSN to a dedicated disposable PostgreSQL database")
		}
		db, err = gorm.Open(postgres.Open(dsn), &gorm.Config{
			Logger: logger.Default.LogMode(logger.Silent),
		})
		if err != nil {
			cancel()
			b.Fatal(err)
		}
		conn, err := db.DB()
		if err != nil {
			cancel()
			b.Fatal(err)
		}
		conn.SetMaxOpenConns(32)
		conn.SetMaxIdleConns(32)
		sqlDB = conn

		prefix = fmt.Sprintf("bench_%d", time.Now().UnixNano())
		adapter := gormqueue.Store{
			DB: db,
			Tables: queue.TableNames{
				Jobs:    prefix + "_jobs",
				Events:  prefix + "_events",
				Results: prefix + "_results",
				Outbox:  prefix + "_outbox",
			},
			Wakeup: &queue.Wakeup{},
		}
		cfg = preset.SQL(adapter, prefix, preset.WithWorkers(workers))
	case "redis":
		addr := os.Getenv("STEPHARBOR_REDIS_TEST_ADDR")
		if addr == "" {
			cancel()
			b.Skip("set STEPHARBOR_REDIS_TEST_ADDR to a dedicated disposable Redis server")
		}
		redisClient = redis.NewClient(&redis.Options{Addr: addr})
		if err := redisClient.Ping(ctx).Err(); err != nil {
			_ = redisClient.Close()
			cancel()
			b.Fatal(err)
		}
		prefix = fmt.Sprintf("bench_%d", time.Now().UnixNano())
		adapter := redisqueue.Store{Client: redisClient, Prefix: prefix}
		cfg = preset.Redis(adapter, preset.WithWorkers(workers))
	default:
		cancel()
		b.Fatalf("unknown backend %q", backend)
	}

	if len(resources) > 0 {
		cfg.Resources = resources[0]
	}
	app, err := stepharbor.Open(ctx, cfg)
	if err != nil {
		if sqlDB != nil {
			_ = sqlDB.Close()
		}
		cancel()
		b.Fatal(err)
	}
	b.Cleanup(func() {
		if err := app.Close(); err != nil {
			b.Errorf("close application: %v", err)
		}
		if sqlDB != nil {
			if err := db.Migrator().DropTable(
				prefix+"_dag_edges", prefix+"_dag_nodes", prefix+"_dag_runs",
				prefix+"_children", prefix+"_groups", prefix+"_cancellations",
				prefix+"_outbox", prefix+"_results", prefix+"_events", prefix+"_jobs",
			); err != nil {
				b.Errorf("drop benchmark tables: %v", err)
			}
			if err := sqlDB.Close(); err != nil {
				b.Errorf("close database: %v", err)
			}
		}
		if redisClient != nil {
			root := "stepharbor:store:v3:" + base64.RawURLEncoding.EncodeToString([]byte(prefix))
			var cursor uint64
			for {
				keys, next, err := redisClient.Scan(ctx, cursor, root+"*", 1000).Result()
				if err != nil {
					b.Errorf("scan benchmark Redis keys: %v", err)
					break
				}
				if len(keys) > 0 {
					if err := redisClient.Del(ctx, keys...).Err(); err != nil {
						b.Errorf("delete benchmark Redis keys: %v", err)
						break
					}
				}
				cursor = next
				if cursor == 0 {
					break
				}
			}
			if err := redisClient.Close(); err != nil {
				b.Errorf("close Redis client: %v", err)
			}
		}
		cancel()
	})
	return app, ctx
}

func startApp(b *testing.B, app *stepharbor.App, ctx context.Context) {
	b.Helper()
	if err := app.Start(ctx); err != nil {
		b.Fatal(err)
	}
}

const benchmarkCPUIterations = 4096

func benchmarkCPU(value int) int {
	x := uint64(value + 1)
	for i := 0; i < benchmarkCPUIterations; i++ {
		x = x*2862933555777941757 + 3037000493
	}
	return int(x)
}

func benchmarkHandler(kind string) func(context.Context, int) (int, error) {
	return func(ctx context.Context, value int) (int, error) {
		switch kind {
		case "cpu":
			return benchmarkCPU(value), nil
		case "io":
			timer := time.NewTimer(250 * time.Microsecond)
			defer timer.Stop()
			select {
			case <-timer.C:
				return value + 1, nil
			case <-ctx.Done():
				return 0, ctx.Err()
			}
		default:
			return value + 1, nil
		}
	}
}

type runResult struct {
	elapsed time.Duration
	samples []time.Duration
}

func runConcurrent(b *testing.B, producers int, run func(uint64) error) runResult {
	b.Helper()
	if producers < 1 {
		producers = 1
	}

	var next atomic.Uint64
	var wg sync.WaitGroup
	var firstErr error
	var errOnce sync.Once
	start := make(chan struct{})
	samples := make([][]time.Duration, producers)

	for producer := 0; producer < producers; producer++ {
		wg.Add(1)
		go func(producer int) {
			defer wg.Done()
			<-start
			for {
				sequence := next.Add(1) - 1
				if sequence >= uint64(b.N) {
					return
				}

				var sampleStart time.Time
				if b.N <= 100 || sequence%4 == 0 {
					sampleStart = time.Now()
				}
				if err := run(sequence); err != nil {
					errOnce.Do(func() { firstErr = err })
					return
				}
				if !sampleStart.IsZero() {
					samples[producer] = append(samples[producer], time.Since(sampleStart))
				}
			}
		}(producer)
	}

	b.ResetTimer()
	started := time.Now()
	close(start)
	wg.Wait()
	elapsed := time.Since(started)
	b.StopTimer()

	if firstErr != nil {
		b.Fatal(firstErr)
	}
	merged := make([]time.Duration, 0)
	for _, producerSamples := range samples {
		merged = append(merged, producerSamples...)
	}
	return runResult{elapsed: elapsed, samples: merged}
}

func reportLatency(b *testing.B, samples []time.Duration) {
	b.Helper()
	if len(samples) == 0 {
		return
	}
	if len(samples) < 1000 {
		b.ReportMetric(float64(len(samples)), "latency-samples")
		return
	}
	sort.Slice(samples, func(i, j int) bool { return samples[i] < samples[j] })
	quantile := func(percentile float64) float64 {
		index := int(float64(len(samples)-1) * percentile)
		return float64(samples[index].Nanoseconds())
	}
	b.ReportMetric(quantile(0.50), "p50-ns")
	b.ReportMetric(quantile(0.95), "p95-ns")
	b.ReportMetric(quantile(0.99), "p99-ns")
	b.ReportMetric(float64(len(samples)), "latency-samples")
}

func reportThroughput(b *testing.B, elapsed time.Duration, operations float64, unit string) {
	b.Helper()
	if elapsed <= 0 {
		return
	}
	b.ReportMetric(operations/elapsed.Seconds(), unit)
}

func BenchmarkSingleTask(b *testing.B) {
	for _, backend := range []string{"memory", "postgres", "redis"} {
		workloads := []string{"noop"}
		if backend == "memory" {
			workloads = []string{"noop", "cpu", "io"}
		}
		for _, workers := range workerCounts {
			for _, workload := range workloads {
				name := fmt.Sprintf("%s/workers=%02d/workload=%s", backend, workers, workload)
				b.Run(name, func(b *testing.B) {
					app, ctx := openApp(b, backend, workers)
					handle, err := stepharbor.BindTask(app,
						fmt.Sprintf("bench-single-%s-%d-%s", backend, workers, workload),
						"1", benchmarkHandler(workload))
					if err != nil {
						b.Fatal(err)
					}
					startApp(b, app, ctx)
					expected := 2
					if workload == "cpu" {
						expected = benchmarkCPU(1)
					}
					producers := max(32, workers*4)
					result := runConcurrent(b, producers, func(sequence uint64) error {
						got, err := handle.Run(ctx, strconv.FormatUint(sequence+1, 10), 1)
						if err == nil && got != expected {
							return fmt.Errorf("unexpected task result %d, want %d", got, expected)
						}
						return err
					})
					reportThroughput(b, result.elapsed, float64(b.N), "tasks/s")
					reportLatency(b, result.samples)
				})
			}
		}
	}
}

func BenchmarkWorkflow(b *testing.B) {
	for _, backend := range []string{"memory", "postgres", "redis"} {
		b.Run(backend, func(b *testing.B) {
			const workers = 12
			app, ctx := openApp(b, backend, workers)
			name := "bench-workflow-" + backend
			plan, err := workflow.Flow(record.RecordOptions{}, name, "1",
				func(value int) int { return value },
				workflow.Transform("stage-1", func(_ context.Context, value int) (int, error) {
					return value + 1, nil
				}),
				workflow.Transform("stage-2", func(_ context.Context, value int) (int, error) {
					return value * 2, nil
				}),
				workflow.Transform("stage-3", func(_ context.Context, value int) (int, error) {
					return value - 1, nil
				}),
			)
			if err != nil {
				b.Fatal(err)
			}
			handle, err := stepharbor.Bind(app, plan)
			if err != nil {
				b.Fatal(err)
			}
			startApp(b, app, ctx)
			result := runConcurrent(b, 48, func(sequence uint64) error {
				value, err := handle.Run(ctx, strconv.FormatUint(sequence+1, 10), 21)
				if err == nil && value != 43 {
					return fmt.Errorf("unexpected workflow result %d", value)
				}
				return err
			})
			reportThroughput(b, result.elapsed, float64(b.N), "workflows/s")
			reportLatency(b, result.samples)
		})
	}
}

func BenchmarkSpawnJoin(b *testing.B) {
	const width = 128
	for _, backend := range []string{"memory", "postgres", "redis"} {
		for _, profile := range []struct {
			name      string
			resources scheduler.ResourceConfig
		}{
			{name: "default"},
			{name: "parallel", resources: scheduler.ResourceConfig{CPUSlots: 4, DatabaseSlots: 4, LiveSlots: 12}},
		} {
			b.Run(backend+"/"+profile.name, func(b *testing.B) {
				benchmarkSpawnJoin(b, backend, profile.resources, width, 1)
			})
		}
	}
}

// BenchmarkSpawnJoinScale exercises batch size and contention in the Memory adapter.
func BenchmarkSpawnJoinScale(b *testing.B) {
	resources := scheduler.ResourceConfig{CPUSlots: 4, DatabaseSlots: 4, LiveSlots: 12}
	for _, workload := range []struct {
		width, producers int
	}{{1, 1}, {2, 1}, {8, 1}, {32, 1}, {128, 4}, {1000, 1}} {
		name := fmt.Sprintf("memory/width=%04d/producers=%d", workload.width, workload.producers)
		b.Run(name, func(b *testing.B) {
			benchmarkSpawnJoin(b, "memory", resources, workload.width, workload.producers)
		})
	}
}

func benchmarkSpawnJoin(b *testing.B, backend string, resources scheduler.ResourceConfig, width, producers int) {
	b.Helper()
	app, ctx := openApp(b, backend, 12, resources)
	child, err := workflow.Flow(record.RecordOptions{}, "bench-child", "1", func(value int) int { return value },
		workflow.Compute("increment", func(_ context.Context, value int) (int, error) { return value + 1, nil }))
	if err != nil {
		b.Fatal(err)
	}
	handle, err := stepharbor.FanOut(app, "bench-join", "1", width, time.Minute,
		func(_ context.Context, first int) ([]int, error) {
			items := make([]int, width)
			for i := range items {
				items[i] = first + i
			}
			return items, nil
		}, child, func(_ context.Context, first int, results []int) (int, error) {
			if len(results) != width {
				return 0, fmt.Errorf("got %d results, want %d", len(results), width)
			}
			for i, value := range results {
				if value != first+i+1 {
					return 0, fmt.Errorf("result %d: got %d, want %d", i, value, first+i+1)
				}
			}
			return first, nil
		})
	if err != nil {
		b.Fatal(err)
	}
	startApp(b, app, ctx)
	result := runConcurrent(b, producers, func(sequence uint64) error {
		out, err := handle.Run(ctx, strconv.FormatUint(sequence+1, 10), int(sequence))
		if err == nil && (!out.Completed || out.Issued != width || out.Data != int(sequence)) {
			return fmt.Errorf("incomplete join: %+v", out)
		}
		return err
	})
	reportThroughput(b, result.elapsed, float64(b.N), "joins/s")
}

func BenchmarkSearchRounds(b *testing.B) {
	const rounds, width = 3, 64
	for _, backend := range []string{"memory", "postgres", "redis"} {
		b.Run(backend, func(b *testing.B) {
			app, ctx := openApp(b, backend, 12, scheduler.ResourceConfig{CPUSlots: 4, DatabaseSlots: 4, LiveSlots: 12})
			child, err := workflow.Flow(record.RecordOptions{}, "bench-evaluate", "1", func(value int) int { return value },
				workflow.Compute("evaluate", func(_ context.Context, value int) (int, error) { return value + 1, nil }))
			if err != nil {
				b.Fatal(err)
			}
			limit := search.Limits{MaxRounds: rounds, MaxPerRound: width, MaxCandidates: rounds * width, RoundTimeout: time.Minute}
			strategy := search.Strategy[int, int, int]{
				Generate: func(_ context.Context, start, n int) ([]int, error) {
					items := make([]int, n)
					for i := range items {
						items[i] = start + i
					}
					return items, nil
				},
				Update: func(_ context.Context, start int, rows []search.Evaluation[int, int]) (int, error) {
					if len(rows) != width {
						return 0, fmt.Errorf("got %d evaluations, want %d", len(rows), width)
					}
					for i, row := range rows {
						if row.Index != i || row.Candidate != start+i || row.Value != start+i+1 || row.Failed || row.Cancelled {
							return 0, fmt.Errorf("incorrect evaluation %d: %+v", i, row)
						}
					}
					return start + width, nil
				},
				Stop: func(int) bool { return false },
			}
			handle, err := stepharbor.BindSearch(app, "bench-search", "1", limit, strategy, child)
			if err != nil {
				b.Fatal(err)
			}
			startApp(b, app, ctx)
			result := runConcurrent(b, 1, func(sequence uint64) error {
				out, err := handle.Run(ctx, strconv.FormatUint(sequence+1, 10), int(sequence))
				if err == nil && (out.Status != search.RoundLimit || out.Round != rounds || out.Issued != rounds*width || out.Data != int(sequence)+rounds*width) {
					return fmt.Errorf("incomplete search: %+v", out)
				}
				return err
			})
			reportThroughput(b, result.elapsed, float64(b.N), "searches/s")
		})
	}
}

func BenchmarkBatch(b *testing.B) {
	for _, backend := range []string{"memory", "postgres", "redis"} {
		for _, workers := range []int{12} {
			for _, batchSize := range []int{1, 16, 64, 128} {
				name := fmt.Sprintf("%s/workers=%02d/batch=%03d", backend, workers, batchSize)
				b.Run(name, func(b *testing.B) {
					app, ctx := openApp(b, backend, workers)
					handle, err := stepharbor.BindTask(app,
						fmt.Sprintf("bench-batch-%s-%d-%d", backend, workers, batchSize),
						"1", benchmarkHandler("noop"))
					if err != nil {
						b.Fatal(err)
					}
					startApp(b, app, ctx)
					result := runConcurrent(b, 48, func(sequence uint64) error {
						base := sequence * uint64(batchSize)
						items := make([]stepharbor.Submission[int], batchSize)
						for i := range items {
							items[i] = stepharbor.Submission[int]{
								ID:    strconv.FormatUint(base+uint64(i)+1, 10),
								Input: i,
							}
						}
						if err := handle.SubmitBatch(ctx, items); err != nil {
							return err
						}
						for _, item := range items {
							if _, err := handle.Await(ctx, item.ID); err != nil {
								return err
							}
						}
						return nil
					})
					reportThroughput(b, result.elapsed, float64(b.N)*float64(batchSize), "tasks/s")
					b.ReportMetric(float64(batchSize), "items/batch")
					reportLatency(b, result.samples)
				})
			}
		}
	}
}

func dagPlan(name string, replaySafe bool) (*workflow.Plan[dag.Task[int, int], int], error) {
	sum := func(_ context.Context, task dag.Task[int, int]) (dag.Task[int, int], error) {
		for _, parent := range task.Parents {
			task.Input += parent.Value
		}
		return task, nil
	}
	stage := workflow.Transform("sum-parents", sum)
	if replaySafe {
		stage = workflow.Compute("sum-parents", sum)
	}
	return workflow.Flow(record.RecordOptions{}, name, "1", func(task dag.Task[int, int]) int { return task.Input }, stage)
}

func dagNodes(shape string, count int) []dag.Node[int] {
	nodes := make([]dag.Node[int], 0, count)
	if shape == "fanout" && count >= 3 {
		nodes = append(nodes, dag.Node[int]{ID: "root", Input: 1})
		parents := make([]string, 0, count-2)
		for i := 1; i < count-1; i++ {
			id := fmt.Sprintf("leaf-%04d", i)
			parents = append(parents, id)
			nodes = append(nodes, dag.Node[int]{
				ID:        id,
				Input:     1,
				DependsOn: []string{"root"},
			})
		}
		nodes = append(nodes, dag.Node[int]{
			ID:        "join",
			Input:     1,
			DependsOn: parents,
		})
		return nodes
	}

	for i := 0; i < count; i++ {
		node := dag.Node[int]{
			ID:    fmt.Sprintf("node-%04d", i),
			Input: 1,
		}
		if i > 0 {
			node.DependsOn = []string{fmt.Sprintf("node-%04d", i-1)}
		}
		nodes = append(nodes, node)
	}
	return nodes
}

func runDynamicDAG(ctx context.Context, handle *stepharbor.GraphHandle[int, int], id string, nodes []dag.Node[int]) error {
	if len(nodes) == 0 {
		return fmt.Errorf("DAG requires at least one node")
	}
	if err := handle.Create(ctx, id, nodes[:1]); err != nil {
		return err
	}
	for start := 1; start < len(nodes); start += 16 {
		end := min(start+16, len(nodes))
		if err := handle.Append(ctx, id, nodes[start:end]); err != nil {
			return err
		}
	}
	if err := handle.Seal(ctx, id); err != nil {
		return err
	}
	result, err := handle.Await(ctx, id)
	if err == nil && len(result.Values) != len(nodes) {
		return fmt.Errorf("DAG returned %d results for %d nodes", len(result.Values), len(nodes))
	}
	return err
}

func BenchmarkDAG(b *testing.B) {
	for _, backend := range []string{"memory", "postgres", "redis"} {
		for _, shape := range []string{"chain", "fanout"} {
			for _, nodeCount := range []int{10, 100, 500} {
				name := fmt.Sprintf("%s/static/%s/nodes=%03d", backend, shape, nodeCount)
				b.Run(name, func(b *testing.B) {
					benchmarkStaticDAG(b, backend, shape, nodeCount, 2, false)
				})
			}
		}
		for _, nodeCount := range []int{10, 100, 500} {
			name := fmt.Sprintf("%s/dynamic/chain/nodes=%03d", backend, nodeCount)
			b.Run(name, func(b *testing.B) {
				const workers = 12
				app, ctx := openApp(b, backend, workers)
				plan, err := dagPlan("bench-dynamic-dag-node-"+backend, false)
				if err != nil {
					b.Fatal(err)
				}
				handle, err := stepharbor.BindDAG(app, "bench-dynamic-dag-"+backend, "1",
					dag.Limits{MaxNodes: 1000, MaxParallel: workers}, plan)
				if err != nil {
					b.Fatal(err)
				}
				startApp(b, app, ctx)
				nodes := dagNodes("chain", nodeCount)
				result := runConcurrent(b, 2, func(sequence uint64) error {
					return runDynamicDAG(ctx, handle, strconv.FormatUint(sequence+1, 10), nodes)
				})
				reportThroughput(b, result.elapsed, float64(b.N), "graphs/s")
				reportThroughput(b, result.elapsed, float64(b.N)*float64(nodeCount), "nodes/s")
				reportLatency(b, result.samples)
			})
		}
	}
}

// BenchmarkDAGCompute isolates the replay-safe graph lease path.
func BenchmarkDAGCompute(b *testing.B) {
	for _, backend := range []string{"memory", "postgres", "redis"} {
		for _, shape := range []string{"chain", "fanout"} {
			for _, nodeCount := range []int{32, 128, 500} {
				name := fmt.Sprintf("%s/%s/nodes=%03d", backend, shape, nodeCount)
				b.Run(name, func(b *testing.B) {
					benchmarkStaticDAG(b, backend, shape, nodeCount, 1, true)
				})
			}
		}
	}
}

func benchmarkStaticDAG(b *testing.B, backend, shape string, nodeCount, producers int, replaySafe bool, resources ...scheduler.ResourceConfig) {
	b.Helper()
	const workers = 12
	app, ctx := openApp(b, backend, workers, resources...)
	plan, err := dagPlan("bench-dag-node-"+backend, replaySafe)
	if err != nil {
		b.Fatal(err)
	}
	handle, err := stepharbor.BindDAG(app, "bench-dag-"+backend, "1",
		dag.Limits{MaxNodes: 1000, MaxParallel: workers}, plan)
	if err != nil {
		b.Fatal(err)
	}
	startApp(b, app, ctx)
	nodes := dagNodes(shape, nodeCount)
	expected := make(map[string]int, len(nodes))
	for _, node := range nodes {
		value := node.Input
		for _, parent := range node.DependsOn {
			value += expected[parent]
		}
		expected[node.ID] = value
	}
	result := runConcurrent(b, producers, func(sequence uint64) error {
		result, err := handle.Run(ctx, strconv.FormatUint(sequence+1, 10), nodes)
		if err != nil {
			return err
		}
		if !maps.Equal(result.Values, expected) {
			return fmt.Errorf("wrong results for %s DAG with %d nodes", shape, nodeCount)
		}
		return nil
	})
	reportThroughput(b, result.elapsed, float64(b.N), "graphs/s")
	reportThroughput(b, result.elapsed, float64(b.N)*float64(nodeCount), "nodes/s")
	reportLatency(b, result.samples)
}

// BenchmarkDAGComputeParallel exercises multiple leased graphs on one resource coordinator.
func BenchmarkDAGComputeParallel(b *testing.B) {
	resources := scheduler.ResourceConfig{CPUSlots: 4, DatabaseSlots: 4, LiveSlots: 12}
	for _, shape := range []string{"chain", "fanout"} {
		for _, nodeCount := range []int{128, 500} {
			name := fmt.Sprintf("memory/%s/nodes=%03d", shape, nodeCount)
			b.Run(name, func(b *testing.B) {
				benchmarkStaticDAG(b, "memory", shape, nodeCount, 4, true, resources)
			})
		}
	}
}
