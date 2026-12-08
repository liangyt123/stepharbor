package main

import (
	"context"
	"fmt"
	"time"

	"github.com/liangyt123/stepharbor"
	recordcodec "github.com/liangyt123/stepharbor/plugins/codec/record"
)

type summary struct {
	Total, Valid, Sum int
	Batches           int64
	Elapsed           time.Duration
}

// Process bounded windows with the existing Operation and Application.
// The source generates deterministic input; the sink verifies every result.
func runETL(ctx context.Context, storage stepharbor.Storage, phases []int, onPhase func(int, time.Duration)) (summary, error) {
	var result summary
	app, err := stepharbor.Open(ctx, stepharbor.Config{Storage: storage, Workers: 8, RecordCodec: recordcodec.RecordOptions{}})
	if err != nil {
		return result, err
	}
	defer app.Close()
	handle, mem, metrics, err := bindETL(app)
	if err != nil {
		return result, err
	}
	if err := app.Start(ctx); err != nil {
		return result, err
	}
	start := time.Now()
	for _, size := range phases {
		phaseStart := time.Now()
		for offset := 0; offset < size; {
			count := min(16, size-offset)
			items := make([]stepharbor.Submission[record], 0, count)
			for j := 0; j < count; j++ {
				id := result.Total + j
				raw := fmt.Sprintf(" %d ", id)
				if id%7 == 0 {
					raw = "invalid"
				}
				items = append(items, stepharbor.Submission[record]{ID: fmt.Sprint(id), Input: record{ID: id, Raw: raw}})
			}
			if err := handle.SubmitBatch(ctx, items); err != nil {
				return result, err
			}
			for j := 0; j < count; j++ {
				id := result.Total + j
				r, err := handle.Await(ctx, fmt.Sprint(id))
				if err != nil {
					return result, err
				}
				if r.ID != id || r.Raw != "" || r.Valid != (id%7 != 0) {
					return result, fmt.Errorf("invalid record: %+v", r)
				}
				if r.Valid {
					if r.Value != id*2 {
						return result, fmt.Errorf("wrong transform: %+v", r)
					}
					result.Valid++
					result.Sum += r.Value
				}
			}
			result.Total += count
			offset += count
		}
		if onPhase != nil {
			onPhase(size, time.Since(phaseStart))
		}
	}
	result.Elapsed = time.Since(start)
	result.Batches = metrics.Batches.Load()
	if used, _ := mem.Stats(); used != 0 {
		return result, fmt.Errorf("memory permit leaked: %d", used)
	}
	if metrics.Items.Load() != int64(result.Total) || result.Batches < 1 {
		return result, fmt.Errorf("batch accounting mismatch")
	}
	return result, nil
}
