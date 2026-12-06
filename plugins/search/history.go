package search

// StateKey identifies a caller-defined search state and its predecessor.
// Fingerprint may be an approximation. The policy never treats equal
// fingerprints as logical equivalence or proof that a branch is impossible.
type StateKey struct {
	ID          string
	ParentID    string
	Fingerprint string
}

type historyEntry[T any] struct {
	key   StateKey
	value T
}

// History indexes a bounded snapshot of the caller's durable search history.
// Observe records fingerprints in the supplied order, so callers can limit
// duplicate detection to currently eligible branches. Rebuild it on each
// planning round; it owns no durable state or concurrency.
type History[T any] struct {
	describe func(T) StateKey
	byID     map[string]historyEntry[T]
	visits   map[string]int
	seen     map[string]bool
}

func NewHistory[T any](items []T, describe func(T) StateKey) *History[T] {
	h := &History[T]{describe: describe, byID: make(map[string]historyEntry[T], len(items)), visits: map[string]int{}, seen: map[string]bool{}}
	for _, item := range items {
		key := describe(item)
		h.byID[key.ID] = historyEntry[T]{key: key, value: item}
		if key.ParentID != "" {
			h.visits[key.ParentID]++
		}
	}
	return h
}

// StateObservation describes historical branch activity without making a
// domain-specific pruning decision. An empty fingerprint conveys no evidence.
type StateObservation[T any] struct {
	Visits        int
	Parent        T
	HasParent     bool
	Repeated      bool
	Stagnant      bool
	AncestorCycle bool
}

// Observe compares the current candidate with already observed candidates,
// its direct parent, and at most maxAncestors earlier predecessors. Broken
// links or malformed cycles cannot cause an unbounded traversal.
func (h *History[T]) Observe(item T, maxAncestors int) StateObservation[T] {
	key := h.describe(item)
	out := StateObservation[T]{Visits: h.visits[key.ID]}
	if key.Fingerprint != "" {
		out.Repeated = h.seen[key.Fingerprint]
		h.seen[key.Fingerprint] = true
	}
	if parent, ok := h.byID[key.ParentID]; ok {
		out.Parent, out.HasParent = parent.value, true
		out.Stagnant = key.Fingerprint != "" && key.Fingerprint == parent.key.Fingerprint
		ancestorID := parent.key.ParentID
		for depth := 0; depth < maxAncestors && ancestorID != ""; depth++ {
			ancestor, ok := h.byID[ancestorID]
			if !ok {
				break
			}
			if key.Fingerprint != "" && key.Fingerprint == ancestor.key.Fingerprint {
				out.AncestorCycle = true
				break
			}
			ancestorID = ancestor.key.ParentID
		}
	}
	return out
}
