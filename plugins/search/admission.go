package search

// Keys is a caller-local candidate admission set. Initialize it before use.
// Keys can represent several exact aliases of the same candidate; callers
// decide what is safe to deduplicate. It owns no durable state or budget.
type Keys[K comparable] map[K]bool

// Admit atomically (within a single planner call) accepts all supplied keys
// only if none is already present. Rejected candidates register no aliases.
// It is not safe for concurrent mutation and is not a distributed lock.
func (s Keys[K]) Admit(keys ...K) bool {
	if s == nil || len(keys) == 0 {
		return false
	}
	for _, key := range keys {
		if s[key] {
			return false
		}
	}
	for _, key := range keys {
		s[key] = true
	}
	return true
}
