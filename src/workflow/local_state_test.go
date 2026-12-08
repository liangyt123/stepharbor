package workflow

import (
	"context"
	"encoding/json"
	"sync/atomic"
	"testing"

	codec "github.com/liangyt123/stepharbor/plugins/codec/record"
	"github.com/liangyt123/stepharbor/src/queue"
)

var decodeCount atomic.Int64

type countedState struct{ Value int }

func (s *countedState) UnmarshalJSON(b []byte) error {
	decodeCount.Add(1)
	type plain countedState
	return json.Unmarshal(b, (*plain)(s))
}

func TestLocalStateReuseBoundaries(t *testing.T) {
	for _, tc := range []struct {
		name                    string
		effect, mismatch, retry bool
		want                    int64
	}{
		{"reuse", false, false, false, 1},
		{"effect", true, false, false, 2},
		{"checkpoint mismatch", false, true, false, 2},
		{"retry", false, false, true, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			decodeCount.Store(0)
			p, err := Build(Spec[countedState, int]{Name: "state", Version: "1", Start: "a", ReuseLocalState: true,
				Codec:  codec.RecordOptions{Encoding: codec.JSON, Compression: codec.None},
				Result: func(s countedState) int { return s.Value }, Steps: map[string]Step[countedState]{
					"a": {Next: []string{"b"}, Run: func(_ context.Context, _ StepContext, s countedState) (Outcome[countedState], error) {
						s.Value++
						out := Continue(s)
						if tc.effect {
							out.Effect = func(queue.Transaction) error { return nil }
						}
						return out, nil
					}},
					"b": {Run: func(_ context.Context, _ StepContext, s countedState) (Outcome[countedState], error) {
						return Complete(s), nil
					}},
				}})
			if err != nil {
				t.Fatal(err)
			}
			h, err := p.handler(nil, &localState[countedState]{})
			if err != nil {
				t.Fatal(err)
			}
			job := queue.Job{ID: "j", Kind: "state.a", Version: "1", Payload: []byte(`{"Value":1}`), Attempt: 1, Fence: 1}
			out, err := h(context.Background(), job)
			if err != nil {
				t.Fatal(err)
			}
			job.Kind, job.Payload, job.Generation, job.Fence = out.Next, out.Payload, 1, 3
			want := 2
			if tc.mismatch {
				job.Payload = []byte(`{"Value":99}`)
				want = 99
			}
			if tc.retry {
				job.Attempt = 2
			}
			out, err = h(context.Background(), job)
			if err != nil {
				t.Fatal(err)
			}
			var value int
			if err := codec.UnmarshalRecord(out.Result, &value); err != nil || value != want {
				t.Fatalf("value=%d want=%d err=%v", value, want, err)
			}
			if n := decodeCount.Load(); n != tc.want {
				t.Fatalf("decode count=%d want=%d", n, tc.want)
			}
		})
	}
}
