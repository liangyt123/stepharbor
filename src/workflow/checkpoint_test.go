package workflow

import (
	"bytes"
	"context"
	codec "github.com/liangyt123/stepharbor/plugins/codec/record"
	"github.com/liangyt123/stepharbor/src/queue"
	"testing"
)

func TestUnchangedCheckpointFusion(t *testing.T) {
	for _, mutate := range []bool{false, true} {
		p, err := Build(Spec[int, int]{Codec: codec.RecordOptions{}, Name: "keep", Version: "1", Start: "a", Result: func(n int) int { return n }, Steps: map[string]Step[int]{
			"a": {ReplaySafe: true, Next: []string{"b"}, Run: func(_ context.Context, _ StepContext, n int) (Outcome[int], error) {
				if mutate {
					return Continue(n + 1), nil
				}
				return Continue(n, WithUnchanged()), nil
			}},
			"b": {ReplaySafe: true, Next: []string{"c"}, Run: func(_ context.Context, _ StepContext, n int) (Outcome[int], error) {
				return Continue(n, WithUnchanged()), nil
			}},
			"c": {Run: func(_ context.Context, _ StepContext, n int) (Outcome[int], error) { return Complete(n), nil }},
		}})
		if err != nil {
			t.Fatal(err)
		}
		h, err := p.Handler(nil)
		if err != nil {
			t.Fatal(err)
		}
		input := []byte("123")
		change, err := h(context.Background(), queue.Job{Kind: "keep.a", Payload: input})
		if err != nil || change.Next != "keep.c" || change.KeepPayload == mutate {
			t.Fatalf("change=%+v err=%v", change, err)
		}
		if !mutate && !bytes.Equal(change.Payload, input) {
			t.Fatal("checkpoint rewritten")
		}
		var result int
		if err := codec.UnmarshalRecord(change.Payload, &result); err != nil {
			t.Fatal(err)
		}
		want := 123
		if mutate {
			want++
		}
		if result != want {
			t.Fatalf("result=%d want=%d", result, want)
		}
	}
}
func BenchmarkUnchangedCheckpoint(b *testing.B) {
	for _, keep := range []bool{false, true} {
		name := "rewrite"
		if keep {
			name = "keep"
		}
		b.Run(name, func(b *testing.B) {
			p, err := Build(Spec[[]byte, int]{Codec: codec.RecordOptions{}, Name: "bench", Version: "1", Start: "a", Result: func(s []byte) int { return len(s) }, Steps: map[string]Step[[]byte]{
				"a": {Next: []string{"b"}, Run: func(_ context.Context, _ StepContext, s []byte) (Outcome[[]byte], error) {
					if keep {
						return Continue(s, WithUnchanged()), nil
					}
					return Continue(s), nil
				}},
				"b": {Run: func(_ context.Context, _ StepContext, s []byte) (Outcome[[]byte], error) { return Complete(s), nil }},
			}})
			if err != nil {
				b.Fatal(err)
			}
			state := make([]byte, 64<<10)
			// Reproducible pseudo-random bytes exercise non-compressible state.
			var x uint32 = 12345
			for i := range state {
				x ^= x << 13
				x ^= x >> 17
				x ^= x << 5
				state[i] = byte(x)
			}
			payload, err := (codec.RecordOptions{}).Marshal(state)
			if err != nil {
				b.Fatal(err)
			}
			h, err := p.Handler(nil)
			if err != nil {
				b.Fatal(err)
			}
			job := queue.Job{Kind: "bench.a", Payload: payload}
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				if _, err := h(context.Background(), job); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
