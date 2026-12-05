package queue

// A GroupedEffect is one immutable value for an independent database-only
// operation. The group identity is private and shared by one constructor.
// The application must not mutate values after submitting a transition.
type GroupedEffect struct {
	group *effectGroup
	value any
}
type effectGroup struct {
	run func(Transaction, []any) error
}
type effectValue[T any] struct{ value T }

// NewEffectGroup builds a typed operation factory. Reuse the returned factory
// across jobs; different factories are never combined, even with the same
// function. The callback receives all values in order and must commit only
// through the supplied transaction. Failure rolls back the enclosing batch.
func NewEffectGroup[T any](run func(Transaction, []T) error) func(T) *GroupedEffect {
	if run == nil {
		panic("queue: nil effect group")
	}
	g := &effectGroup{run: func(tx Transaction, values []any) error {
		typed := make([]T, len(values))
		for i, v := range values {
			typed[i] = v.(effectValue[T]).value
		}
		return run(tx, typed)
	}}
	return func(value T) *GroupedEffect { return &GroupedEffect{group: g, value: effectValue[T]{value: value}} }
}

// Apply is the ordinary one-item fallback, including non-batching stores.
func (e *GroupedEffect) Apply(tx Transaction) error {
	return e.group.run(tx, []any{e.value})
}

// RunBatchEffects combines adjacent matching operation groups after all
// corresponding fences and result writes have been validated. Plain
// callbacks preserve order and act as barriers; empty effects are ignored.
// The caller must roll back the transaction if any callback fails.
func RunBatchEffects(tx Transaction, changes []Transition) error {
	var group *effectGroup
	values := make([]any, 0, len(changes))
	flush := func() error {
		if group == nil {
			return nil
		}
		err := group.run(tx, values)
		clear(values)
		values = values[:0]
		group = nil
		return err
	}
	for _, change := range changes {
		if change.Effect == nil {
			continue
		}
		e := change.GroupedEffect
		if e == nil {
			if err := flush(); err != nil {
				return err
			}
			if err := change.Effect(tx); err != nil {
				return err
			}
			continue
		}
		if group != e.group {
			if err := flush(); err != nil {
				return err
			}
			group = e.group
		}
		values = append(values, e.value)
	}
	return flush()
}
