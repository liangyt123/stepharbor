// Package search supplies optional, deterministic candidate-selection
// policies. It owns no workflow, workers, persistence, or domain scoring.
package search

import "github.com/liangyt123/stepharbor/src/rank"

// Branch contains a caller-scored candidate. Visits is the number of prior
// explorations; lower visits are preferred for the optional exploration slot.
type Branch[T any] struct {
	Value  T
	Score  int
	Visits int
}

type BeamConfig struct {
	Min   int
	Max   int
	Widen bool
}

// Beam returns a bounded, deterministic frontier without mutating input.
// Width grows with competition and an optional caller-supplied signal.
// One final slot can be replaced by a less-visited candidate. Unselected
// branches are deferred, not logically disproven. Invalid bounds yield nil.
func Beam[T any](branches []Branch[T], cfg BeamConfig) []T {
	if cfg.Min <= 0 || cfg.Max < cfg.Min || len(branches) == 0 {
		return nil
	}
	type indexed struct {
		branch Branch[T]
		index  int
	}
	ordered := make([]indexed, len(branches))
	for i, b := range branches {
		ordered[i] = indexed{b, i}
	}
	ordered = rank.TopK(ordered, len(ordered), func(a, b indexed) bool {
		if a.branch.Score != b.branch.Score {
			return a.branch.Score > b.branch.Score
		}
		return a.index < b.index
	})
	width := min(len(ordered), cfg.Max, cfg.Min+len(ordered)/3)
	if cfg.Widen && width < min(len(ordered), cfg.Max) {
		width++
	}
	out := make([]T, width)
	for i := range out {
		out[i] = ordered[i].branch.Value
	}
	if len(ordered) > width {
		explore := width - 1
		for i := width; i < len(ordered); i++ {
			if ordered[i].branch.Visits < ordered[explore].branch.Visits {
				explore = i
			}
		}
		out[width-1] = ordered[explore].branch.Value
	}
	return out
}

// Interleave visits bounded candidate groups in round-robin order. Only
// accepted candidates consume limit; the caller owns deduplication and
// validation. Returns the number of unoffered items after the limit.
// It performs no evaluation, scheduling or asynchronous work.
func Interleave[T any](groups [][]T, limit int, accept func(T) bool) int {
	total, longest := 0, 0
	for _, group := range groups {
		total += len(group)
		longest = max(longest, len(group))
	}
	if limit <= 0 || accept == nil {
		return total
	}
	offered, accepted := 0, 0
	for offset := 0; offset < longest; offset++ {
		for _, group := range groups {
			if offset >= len(group) {
				continue
			}
			if accepted >= limit {
				return total - offered
			}
			offered++
			if accept(group[offset]) {
				accepted++
			}
		}
	}
	return 0
}
