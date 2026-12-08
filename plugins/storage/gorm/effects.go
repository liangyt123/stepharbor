package gorm

import "github.com/liangyt123/stepharbor/src/queue"

func runBatchEffects(tx queue.Transaction, items []queue.ApplyItem, ids []int, errs []error) error {
	var changes []queue.Transition
	for _, i := range ids {
		if (errs == nil || errs[i] == nil) && items[i].Transition.Effect != nil {
			changes = append(changes, items[i].Transition)
		}
	}
	if len(changes) == 0 {
		return nil
	}
	return queue.RunBatchEffects(tx, changes)
}
