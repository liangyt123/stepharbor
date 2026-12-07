package matching_test

import (
	"context"
	"fmt"
	"sort"
	"testing"

	"github.com/liangyt123/stepharbor/plugins/matching"
)

func ExampleNewRanker() {
	type project struct {
		name      string
		skill     string
		openSlots int
	}
	retrieve := func(_ context.Context, _ string) ([]project, error) {
		return []project{
			{name: "Docs", skill: "writing", openSlots: 2},
			{name: "Mentoring", skill: "go", openSlots: 1},
			{name: "Tools", skill: "go", openSlots: 3},
		}, nil
	}
	eligible := func(_ context.Context, skill string, projects []project) ([]project, error) {
		result := projects[:0]
		for _, item := range projects {
			if item.skill == skill && item.openSlots > 0 {
				result = append(result, item)
			}
		}
		return result, nil
	}
	rank := func(_ context.Context, _ string, projects []project) ([]project, error) {
		sort.SliceStable(projects, func(i, j int) bool {
			return projects[i].openSlots > projects[j].openSlots
		})
		return projects, nil
	}
	pipeline := matching.NewRanker(retrieve, eligible, rank)
	results, err := pipeline.Match(context.Background(), "go")
	if err != nil {
		panic(err)
	}
	for _, item := range results {
		fmt.Println(item.name)
	}
	// Output:
	// Tools
	// Mentoring
}

func TestRankerStopsWhenAStageRemovesAllCandidates(t *testing.T) {
	steps := []matching.Refine[int, int]{
		func(context.Context, int, []int) ([]int, error) { return []int{}, nil },
		func(context.Context, int, []int) ([]int, error) {
			t.Fatal("ran a stage after candidates were exhausted")
			return nil, nil
		},
	}
	ranker := matching.NewRanker(func(context.Context, int) ([]int, error) {
		return []int{42}, nil
	}, steps...)
	steps[0] = nil
	got, err := ranker.Match(context.Background(), 0)
	if err != nil || len(got) != 0 {
		t.Fatalf("match: %v, %v", got, err)
	}
}
