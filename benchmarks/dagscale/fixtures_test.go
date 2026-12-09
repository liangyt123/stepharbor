package dagscale

import (
	"slices"
	"testing"
)

func TestTopologies(t *testing.T) {
	const nodes = 4_000
	wantEdges := map[string]int{
		"chain": nodes - 1, "fanout": nodes - 1, "fanin": nodes - 1,
		"layered": 2 * (nodes - layerWidth), "layered-dense": 16 * (nodes - layerWidth),
		"random": 2 * (nodes - layerWidth), "many-runs": nodes - nodes/runSize,
		"partitioned": nodes - partitionCount + 16*(partitionCount-1),
	}
	for _, shape := range shapes {
		t.Run(shape, func(t *testing.T) {
			g := buildGraph(shape, nodes)
			if len(g.children) != wantEdges[shape] {
				t.Fatalf("got %d edges, want %d", len(g.children), wantEdges[shape])
			}
			incoming := make([]uint32, nodes)
			for from := range g.incoming {
				var last uint32
				for _, to := range g.downstream(uint32(from)) {
					if to <= uint32(from) || to >= nodes || to <= last {
						t.Fatalf("invalid or duplicate edge %d -> %d", from, to)
					}
					last = to
					incoming[to]++
				}
			}
			if !slices.Equal(incoming, g.incoming) {
				t.Fatal("incoming counts differ from stored edges")
			}
			for _, partitions := range []uint32{1, partitionCount} {
				if got := g.schedule(partitions, partitionWidth(nodes, partitions)); got.completed != nodes || got.peakInFlight > parallelism {
					t.Fatalf("incomplete or unbounded schedule: %+v", got)
				}
			}
		})
	}
}

func TestChainAndStarsExposeDifferentReadyPressure(t *testing.T) {
	const nodes = 129
	cases := []struct {
		shape string
		want  scheduleStats
	}{
		{"chain", scheduleStats{completed: nodes, peakReady: 1, peakInFlight: 1, rounds: nodes}},
		{"fanout", scheduleStats{completed: nodes, peakReady: nodes - 1, peakInFlight: parallelism, rounds: 3}},
		{"fanin", scheduleStats{completed: nodes, peakReady: nodes - 1, peakInFlight: parallelism, rounds: 3}},
	}
	for _, tc := range cases {
		g := buildGraph(tc.shape, nodes)
		var wantPath uint32 = 2
		if tc.shape == "chain" {
			wantPath = nodes
		}
		if got := g.criticalPath(); got != wantPath {
			t.Errorf("%s: critical path has %d nodes, want %d", tc.shape, got, wantPath)
		}
		for _, partitions := range []uint32{1, partitionCount} {
			if got := g.schedule(partitions, partitionWidth(nodes, partitions)); got != tc.want {
				t.Errorf("%s with %d queues: got %+v, want %+v", tc.shape, partitions, got, tc.want)
			}
		}
	}
	if got := buildGraph("many-runs", 3*runSize).crossPartitionEdges(runSize); got != 0 {
		t.Fatalf("run-aligned placement produced %d cross-run edges", got)
	}
}

func TestReadyQueueReusesConsumedSpace(t *testing.T) {
	const width = 128
	var queue readyQueue
	for node := range uint32(width) {
		queue.push(node)
	}
	for node := range uint32(5000) {
		if got := queue.pop(); got != node {
			t.Fatalf("popped %d, want %d", got, node)
		}
		queue.push(node + width)
	}
	if capacity := cap(queue.nodes); capacity > 2*width {
		t.Fatalf("capacity grew to %d with only %d live nodes", capacity, width)
	}
}
