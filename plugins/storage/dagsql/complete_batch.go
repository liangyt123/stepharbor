package dagsql

import (
	"context"
	"slices"

	"gorm.io/gorm"

	"github.com/liangyt123/stepharbor/src/dag"
	"github.com/liangyt123/stepharbor/src/queue"
)

var _ queue.BatchApplier = workerStore{}

const (
	completionBatchSize  = 32 // CompleteBatchWithEffect transaction limit
	completionBatchBytes = 1 << 20
)

// PreferBatchApply lets Auto start on the route that amortizes the graph
// lock and scheduling writes. The Worker still adapts to sparse demand.
func (w workerStore) PreferBatchApply() bool { return true }

func (w workerStore) ApplyBatch(ctx context.Context, items []queue.ApplyItem) []error {
	err := make([]error, len(items))
	for start := 0; start < len(items); {
		first := items[start]
		bytes := len(first.Transition.Result)
		if !canGroupCompletion(first) || bytes > completionBatchBytes {
			err[start] = w.Apply(ctx, first.Job, first.Transition)
			start++
			continue
		}
		var ids [completionBatchSize]string
		ids[0] = first.Job.ID
		end := start + 1
		for end < len(items) && end-start < len(ids) {
			item := items[end]
			size := len(item.Transition.Result)
			if size > completionBatchBytes-bytes || !canGroupCompletion(item) || slices.Contains(ids[:end-start], item.Job.ID) {
				break
			}
			ids[end-start] = item.Job.ID
			bytes += size
			end++
		}
		if end == start+1 {
			err[start] = w.Apply(ctx, first.Job, first.Transition)
		} else {
			w.applyCompletions(ctx, items[start:end], ids[:end-start], err[start:end])
		}
		start = end
	}
	return err
}

func canGroupCompletion(item queue.ApplyItem) bool {
	change := item.Transition
	return item.Job.ID != "" && item.Job.Fence != 0 && !isRunJob(item.Job) && change.Complete && change.Effect == nil && change.Validate() == nil
}

func (w workerStore) applyCompletions(ctx context.Context, items []queue.ApplyItem, ids []string, outcomes []error) {
	// Run membership is immutable. Resolve it before taking any write locks:
	// a queue job's Subject need not equal its graph ID.
	var members []nodeRow
	err := w.graph.base.DB.WithContext(ctx).Table(w.graph.nodes).Select("id", "run_id").Where("id IN ?", ids).Find(&members).Error
	if err != nil {
		for i := range outcomes {
			outcomes[i] = err
		}
		return
	}
	runs := make(map[string]string, len(members))
	for _, node := range members {
		runs[node.ID] = node.RunID
	}
	for start := 0; start < len(items); {
		runID := runs[ids[start]]
		end := start + 1
		for runID != "" && end < len(items) && runs[ids[end]] == runID {
			end++
		}
		if end == start+1 {
			outcomes[start] = w.Apply(ctx, items[start].Job, items[start].Transition)
		} else {
			copy(outcomes[start:end], w.completeGroup(ctx, runID, items[start:end]))
		}
		start = end
	}
}

func (w workerStore) completeGroup(ctx context.Context, runID string, items []queue.ApplyItem) []error {
	var terminal string
	outcomes := w.graph.base.CompleteBatchWithEffect(ctx, items, func(tx queue.Transaction, accepted []queue.ApplyItem) error {
		db := tx.(*gorm.DB)
		run, err := w.graph.lockRun(db, runID)
		if err != nil {
			return err
		}
		var ids [completionBatchSize]string
		for i, item := range accepted {
			ids[i] = item.Job.ID
		}
		terminal, err = w.graph.finishNodes(db, &run, ids[:len(accepted)], dag.Succeeded, "")
		return err
	})
	if terminal != "" && slices.Contains(outcomes, nil) {
		w.graph.results.NotifyResult(terminal)
	}
	return outcomes
}
