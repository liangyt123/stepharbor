package dagscale

import (
	"fmt"
	"math/bits"
	"math/rand/v2"
	"slices"
	"testing"
)

const (
	partitionCount = 16
	layerWidth     = 64
	runSize        = 1000
	parallelism    = 64
)

var shapes = []string{"chain", "fanout", "fanin", "layered", "layered-dense", "random", "partitioned", "many-runs"}

func partitionWidth(nodes, partitions uint32) uint32 {
	return (nodes + partitions - 1) / partitions
}

// visitEdges generates reproducible edges in topological node ID order.
func visitEdges(shape string, nodes uint32, visit func(from, to uint32)) {
	rng := rand.New(rand.NewPCG(42, 7))
	width := partitionWidth(nodes, partitionCount)
	for to := uint32(1); to < nodes; to++ {
		switch shape {
		case "chain":
			visit(to-1, to)
		case "fanout":
			visit(0, to)
		case "fanin":
			if to == nodes-1 {
				for from := range to {
					visit(from, to)
				}
			}
		case "layered", "layered-dense":
			if to >= layerWidth {
				start := (to/layerWidth - 1) * layerWidth
				column := to % layerWidth
				parents := uint32(2)
				if shape == "layered-dense" {
					parents = 16
				}
				for offset := range parents {
					visit(start+(column+offset)%layerWidth, to)
				}
			}
		case "random":
			if to >= layerWidth {
				first := rng.Uint32N(to)
				second := (first + 1 + rng.Uint32N(to-1)) % to
				visit(first, to)
				visit(second, to)
			}
		case "partitioned":
			if to%width != 0 {
				visit(to-1, to)
			}
			if to >= width && (to%width)%16 == 0 {
				visit(to-width, to)
			}
		case "many-runs":
			if to%runSize != 0 {
				visit(to-1, to)
			}
		default:
			panic("unknown topology: " + shape)
		}
	}
}

// Compact outgoing adjacency, with a single dependency counter per node.
type graph struct {
	offsets, children, incoming []uint32
}

func buildGraph(shape string, nodes uint32) graph {
	g := graph{offsets: make([]uint32, nodes+1), incoming: make([]uint32, nodes)}
	visitEdges(shape, nodes, func(from, to uint32) {
		g.offsets[from+1]++
		g.incoming[to]++
	})
	for i := 1; i < len(g.offsets); i++ {
		g.offsets[i] += g.offsets[i-1]
	}
	g.children = make([]uint32, g.offsets[nodes])
	next := slices.Clone(g.offsets[:nodes])
	visitEdges(shape, nodes, func(from, to uint32) {
		g.children[next[from]] = to
		next[from]++
	})
	return g
}

func (g graph) downstream(node uint32) []uint32 {
	return g.children[g.offsets[node]:g.offsets[node+1]]
}

func (g graph) release(node uint32, remaining []uint32, onReady func(uint32)) {
	for _, child := range g.downstream(node) {
		remaining[child]--
		if remaining[child] == 0 {
			onReady(child)
		}
	}
}

type readyQueue struct {
	nodes []uint32
	head  int
}

func (q *readyQueue) empty() bool { return q.head == len(q.nodes) }

func (q *readyQueue) push(node uint32) {
	if q.empty() {
		q.nodes = q.nodes[:0]
		q.head = 0
	} else if len(q.nodes) == cap(q.nodes) && q.head >= len(q.nodes)/2 {
		// Reuse space once copying the live items costs no more than
		// the number of items popped since the last compaction.
		q.nodes = q.nodes[:copy(q.nodes, q.nodes[q.head:])]
		q.head = 0
	}
	q.nodes = append(q.nodes, node)
}

func (q *readyQueue) pop() uint32 {
	node := q.nodes[q.head]
	q.head++
	return node
}

type scheduleStats struct {
	completed, peakReady, peakInFlight, rounds uint32
}

// schedule models zero-work tasks with a fixed number of permits. A round
// admits a batch, completes it, and releases its dependants in memory.
func (g graph) schedule(partitions, width uint32) scheduleStats {
	stats := scheduleStats{}
	queues := make([]readyQueue, partitions)
	remaining := slices.Clone(g.incoming)
	// One bit per queue. The simulator uses one or sixteen queues.
	var ready, nextPartition, nonempty uint32
	push := func(node uint32) {
		partition := node / width
		queues[partition].push(node)
		nonempty |= 1 << partition
		ready++
		stats.peakReady = max(stats.peakReady, ready)
	}
	for node, dependencies := range remaining {
		if dependencies == 0 {
			push(uint32(node))
		}
	}

	var batch [parallelism]uint32
	for ready != 0 {
		count := min(ready, parallelism)
		stats.peakInFlight = max(stats.peakInFlight, count)
		stats.rounds++
		for i := range count {
			partition := nextPartition
			if queues[partition].empty() {
				// Preserve round-robin order while skipping empty queues.
				available := nonempty & (^uint32(0) << nextPartition)
				if available == 0 {
					available = nonempty
				}
				partition = uint32(bits.TrailingZeros32(available))
			}
			batch[i] = queues[partition].pop()
			if queues[partition].empty() {
				nonempty &^= 1 << partition
			}
			nextPartition = (partition + 1) % partitions
		}
		ready -= count
		for _, node := range batch[:count] {
			g.release(node, remaining, push)
		}
		stats.completed += count
	}
	return stats
}

func (g graph) crossPartitionEdges(width uint32) uint32 {
	var count uint32
	for from := range g.incoming {
		for _, to := range g.downstream(uint32(from)) {
			if uint32(from)/width != to/width {
				count++
			}
		}
	}
	return count
}

// Node IDs are topological, so each node's longest path is final when visited.
func (g graph) criticalPath() uint32 {
	depth := make([]uint32, len(g.incoming))
	var longest uint32
	for node, parents := range depth {
		length := max(parents, 1)
		longest = max(longest, length)
		for _, child := range g.downstream(uint32(node)) {
			depth[child] = max(depth[child], length+1)
		}
	}
	return longest
}

func benchmarkGraphs(b *testing.B, run func(*testing.B, string, uint32)) {
	for _, nodes := range []uint32{10_000, 100_000, 1_000_000} {
		for _, shape := range shapes {
			b.Run(fmt.Sprintf("%s/nodes=%d", shape, nodes), func(b *testing.B) {
				run(b, shape, nodes)
			})
		}
	}
}

func reportGraph(b *testing.B, nodes uint32, edges int, unit string, count float64) {
	b.ReportMetric(float64(nodes), "nodes/graph")
	b.ReportMetric(float64(edges), "edges/graph")
	b.ReportMetric(count*float64(b.N)/b.Elapsed().Seconds(), unit)
}

func BenchmarkGraphBuild(b *testing.B) {
	benchmarkGraphs(b, func(b *testing.B, shape string, nodes uint32) {
		var g graph
		b.ReportAllocs()
		for b.Loop() {
			g = buildGraph(shape, nodes)
		}
		reportGraph(b, nodes, len(g.children), "nodes/s", float64(nodes))
	})
}

func BenchmarkDependencyRelease(b *testing.B) {
	benchmarkGraphs(b, func(b *testing.B, shape string, nodes uint32) {
		g := buildGraph(shape, nodes)
		counters := make([]uint32, nodes)
		var expected int
		for _, dependencies := range g.incoming {
			if dependencies != 0 {
				expected++
			}
		}
		b.ReportAllocs()
		for b.Loop() {
			b.StopTimer()
			copy(counters, g.incoming)
			b.StartTimer()
			released := 0
			for node := range nodes {
				g.release(node, counters, func(uint32) { released++ })
			}
			if released != expected {
				b.Fatalf("released %d nodes, want %d", released, expected)
			}
		}
		reportGraph(b, nodes, len(g.children), "edges/s", float64(len(g.children)))
	})
}

func BenchmarkReadyScheduling(b *testing.B) {
	benchmarkGraphs(b, func(b *testing.B, shape string, nodes uint32) {
		g := buildGraph(shape, nodes)
		criticalPath := g.criticalPath()
		minRounds := max(criticalPath, partitionWidth(nodes, parallelism))
		for _, partitions := range []uint32{1, partitionCount} {
			b.Run(fmt.Sprintf("queues=%d", partitions), func(b *testing.B) {
				width := partitionWidth(nodes, partitions)
				if shape == "many-runs" {
					// A run is the smallest unit placed on a queue.
					width = partitionWidth(width, runSize) * runSize
				}
				crossEdges := g.crossPartitionEdges(width)
				var stats scheduleStats
				b.ReportAllocs()
				for b.Loop() {
					stats = g.schedule(partitions, width)
					if stats.completed != nodes || stats.peakInFlight > parallelism || stats.rounds < minRounds {
						b.Fatalf("unexpected schedule: %+v", stats)
					}
				}
				reportGraph(b, nodes, len(g.children), "nodes/s", float64(nodes))
				b.ReportMetric(float64(crossEdges), "cross-edges/graph")
				b.ReportMetric(float64(stats.peakReady), "peak-ready")
				b.ReportMetric(float64(stats.peakInFlight), "peak-inflight")
				b.ReportMetric(float64(criticalPath), "critical-path-nodes")
				b.ReportMetric(float64(stats.rounds), "rounds/graph")
			})
		}
	})
}
