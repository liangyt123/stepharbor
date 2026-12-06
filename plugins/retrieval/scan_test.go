package retrieval

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"testing"
)

func TestScanTopKMatchesFullSort(t *testing.T) {
	items := make([]int, 100)
	for i := range items {
		items[i] = (37 * i) % len(items)
	}
	source := MemorySource[string, int]{
		Items: items,
		Shard: func(_ string, item int) string { return strconv.Itoa(item % 5) },
	}
	for _, pageSize := range []int{1, 7, 100} {
		for _, concurrency := range []int{1, 3, 9} {
			cfg := ScanConfig[string, int]{
				PageSize: pageSize, Concurrency: concurrency,
				Eligible: func(_ context.Context, _ string, item int) (bool, error) { return item%3 == 0, nil },
				Score:    func(_ context.Context, _ string, item int) (float64, error) { return float64(item % 17), nil },
				Better: func(a, b Scored[int]) bool {
					if a.Score == b.Score {
						return a.Value < b.Value
					}
					return a.Score > b.Score
				},
			}
			want := make([]Scored[int], 0, len(items))
			for _, item := range items {
				if item%3 == 0 {
					want = append(want, Scored[int]{Value: item, Score: float64(item % 17)})
				}
			}
			slices.SortFunc(want, func(a, b Scored[int]) int {
				if a.Score == b.Score {
					return a.Value - b.Value
				}
				return int(b.Score - a.Score)
			})
			for _, k := range []int{1, 12, 120} {
				got, err := ScanTopK(context.Background(), source, "", k, cfg)
				if err != nil || !slices.Equal(got, want[:min(k, len(want))]) {
					t.Fatalf("page=%d concurrency=%d k=%d got=%v err=%v", pageSize, concurrency, k, got, err)
				}
			}
		}
	}
}

type pageSource struct {
	page func(string) ([]int, string, error)
}

func (pageSource) Shards(context.Context, string) ([]string, error) { return []string{"primary"}, nil }

func (s pageSource) Page(_ context.Context, _, _, cursor string, _ int) ([]int, string, error) {
	return s.page(cursor)
}

func TestScanTopKPaginationBoundaries(t *testing.T) {
	cfg := ScanConfig[string, int]{
		PageSize: 1,
		Score:    func(_ context.Context, _ string, i int) (float64, error) { return float64(i), nil },
		Better:   func(a, b Scored[int]) bool { return a.Score > b.Score },
	}
	t.Run("empty intermediate page", func(t *testing.T) {
		source := pageSource{page: func(cursor string) ([]int, string, error) {
			if cursor == "" {
				return nil, "next", nil
			}
			return []int{4}, "", nil
		}}
		got, err := ScanTopK(context.Background(), source, "", 1, cfg)
		if err != nil || len(got) != 1 || got[0].Value != 4 {
			t.Fatalf("got %v, %v", got, err)
		}
	})
	t.Run("nonadvancing cursor", func(t *testing.T) {
		source := pageSource{page: func(string) ([]int, string, error) { return nil, "same", nil }}
		if _, err := ScanTopK(context.Background(), source, "", 1, cfg); err == nil {
			t.Fatal("accepted a cursor that did not advance")
		}
	})
	t.Run("backend failure discards partial data", func(t *testing.T) {
		failed := errors.New("catalog unavailable")
		source := pageSource{page: func(cursor string) ([]int, string, error) {
			if cursor == "" {
				return []int{3}, "next", nil
			}
			return nil, "", failed
		}}
		if got, err := ScanTopK(context.Background(), source, "", 1, cfg); got != nil || !errors.Is(err, failed) {
			t.Fatalf("got %v, %v", got, err)
		}
	})
	t.Run("canceled empty scan", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if got, err := ScanTopK(ctx, MemorySource[string, int]{}, "", 1, cfg); got != nil || !errors.Is(err, context.Canceled) {
			t.Fatalf("got %v, %v", got, err)
		}
	})
}
