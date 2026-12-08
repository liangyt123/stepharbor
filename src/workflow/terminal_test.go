package workflow

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/liangyt123/stepharbor/src/queue"
)

type terminalReader struct {
	state              queue.JobState
	inspectErr         error
	loads, inspections int
	availableAt        int
}

func (r *terminalReader) LoadResult(_ context.Context, _ string, target any, _ func([]byte, any) error) error {
	r.loads++
	if r.availableAt > 0 && r.loads >= r.availableAt {
		*target.(*int) = 42
		return nil
	}
	return queue.ErrResultPending
}

func (r *terminalReader) InspectJob(context.Context, string) (queue.JobStatus, error) {
	r.inspections++
	return queue.JobStatus{State: r.state, LastError: "test failure"}, r.inspectErr
}

func TestAwaitTerminalStatus(t *testing.T) {
	p, err := inlinePlan(1, true)
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name               string
		reader             terminalReader
		want               error
		loads, inspections int
	}{
		{name: "success", reader: terminalReader{availableAt: 1}, loads: 1},
		{name: "completion race", reader: terminalReader{state: queue.JobDone, availableAt: 2}, loads: 2, inspections: 1},
		{name: "missing", reader: terminalReader{inspectErr: queue.ErrJobNotFound}, want: queue.ErrJobNotFound, loads: 1, inspections: 1},
		{name: "failed", reader: terminalReader{state: queue.JobFailed}, want: queue.ErrJobFailed, loads: 1, inspections: 1},
		{name: "cancelled", reader: terminalReader{state: queue.JobCancelled}, want: queue.ErrJobCancelled, loads: 1, inspections: 1},
		{name: "missing result", reader: terminalReader{state: queue.JobDone}, want: queue.ErrResultUnavailable, loads: 2, inspections: 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			r := &test.reader
			got, err := p.AwaitResult(ctx, r, "job", time.Hour)
			if !errors.Is(err, test.want) || test.want == nil && got != 42 || r.loads != test.loads || r.inspections != test.inspections {
				t.Fatalf("result=%d error=%v loads=%d inspections=%d", got, err, r.loads, r.inspections)
			}
		})
	}
}
