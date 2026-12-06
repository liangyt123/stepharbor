package retrieval

import (
	"context"
	"fmt"
	"sort"
)

// MemorySource adapts a small in-memory catalog to the paged source contract.
// It is useful for static catalogs and demos; large candidate pools should use
// an indexed external ShardedSource instead.
type MemorySource[Q, C any] struct {
	Items []C
	Shard func(Q, C) string
}

func (s MemorySource[Q, C]) Shards(_ context.Context, query Q) ([]string, error) {
	seen := make(map[string]struct{})
	for _, item := range s.Items {
		shard := "all"
		if s.Shard != nil {
			shard = s.Shard(query, item)
		}
		seen[shard] = struct{}{}
	}
	shards := make([]string, 0, len(seen))
	for shard := range seen {
		shards = append(shards, shard)
	}
	sort.Strings(shards)
	return shards, nil
}

func (s MemorySource[Q, C]) Page(_ context.Context, query Q, shard, cursor string, limit int) ([]C, string, error) {
	if limit < 1 {
		return nil, "", fmt.Errorf("retrieval: memory page limit must be positive")
	}
	start := 0
	if cursor != "" {
		if _, err := fmt.Sscan(cursor, &start); err != nil || start < 0 {
			return nil, "", fmt.Errorf("retrieval: invalid memory cursor %q", cursor)
		}
	}
	page := make([]C, 0, limit)
	for i := start; i < len(s.Items); i++ {
		item := s.Items[i]
		itemShard := "all"
		if s.Shard != nil {
			itemShard = s.Shard(query, item)
		}
		if itemShard == shard {
			page = append(page, item)
		}
		if len(page) == limit {
			if i+1 < len(s.Items) {
				return page, fmt.Sprint(i + 1), nil
			}
			return page, "", nil
		}
	}
	return page, "", nil
}
