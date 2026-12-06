// Package rank provides typed ranking primitives with no reflection.
package rank

import "sort"

type ordered[T any] struct {
	items  []T
	better func(T, T) bool
}

func (s ordered[T]) Len() int {
	return len(s.items)
}

func (s ordered[T]) Less(i, j int) bool {
	return s.better(s.items[i], s.items[j])
}

func (s ordered[T]) Swap(i, j int) {
	s.items[i], s.items[j] = s.items[j], s.items[i]
}

// TopK orders items in place according to better and returns at most k.
// Supply a tie breaker when a deterministic order is required. The returned
// slice aliases items; no candidate copies or interface boxing per element.
func TopK[T any](items []T, k int, better func(T, T) bool) []T {
	if k <= 0 {
		return items[:0]
	}
	sort.Sort(ordered[T]{items: items, better: better})
	if len(items) > k {
		return items[:k]
	}
	return items
}

// InsertTopK adds one candidate to an already ordered bounded slice.
// Reuses backing storage when cap(items) >= k. Useful for small streaming K.
func InsertTopK[T any](items []T, value T, k int, better func(T, T) bool) []T {
	if k <= 0 {
		return items[:0]
	}
	if len(items) > k {
		items = items[:k]
	}
	at := len(items)
	for at > 0 && better(value, items[at-1]) {
		at--
	}
	if at == k {
		return items
	}
	if len(items) < k {
		items = append(items, value)
	}
	copy(items[at+1:], items[at:len(items)-1])
	items[at] = value
	return items
}
