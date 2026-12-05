package batch

// Align returns results in request order, preserving per-key failures.
// A query-level failure invalidates the entire batch. Missing keys are
// handled by the caller's policy; clone isolates mutable result values.
func Align[K comparable, V any](keys []K, values map[K]Result[V], queryErr, missingErr error, clone func(V) V) []Result[V] {
	results := make([]Result[V], len(keys))
	for i, key := range keys {
		if queryErr != nil {
			results[i].Err = queryErr
			continue
		}
		value, ok := values[key]
		if !ok {
			value.Err = missingErr
		}
		if clone != nil {
			value.Value = clone(value.Value)
		}
		results[i] = value
	}
	return results
}
