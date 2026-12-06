package dag

import (
	"context"
	"testing"

	"stepharbor/src/search"
)

func TestDependencyValidation(t *testing.T) {
	cases := [][]Node[int]{
		nil,
		{{ID: "a"}, {ID: "a"}},
		{{ID: "a", DependsOn: []string{"a"}}},
		{{ID: "a", DependsOn: []string{"b"}}, {ID: "b", DependsOn: []string{"a"}}},
		{{ID: "a"}, {ID: "b", DependsOn: []string{"a", "a"}}},
		{{ID: "a", DependsOn: []string{"missing"}}},
	}
	for _, nodes := range cases {
		if _, err := index(Initial[int, int](nodes).Nodes, 10); err == nil {
			t.Fatalf("accepted invalid graph: %+v", nodes)
		}
	}
}

func TestReadyAndFailedDependencies(t *testing.T) {
	ctx := context.Background()
	s := Initial[int, int]([]Node[int]{
		{ID: "a"}, {ID: "b"}, {ID: "c", DependsOn: []string{"a", "b"}},
		{ID: "d", DependsOn: []string{"c"}}, {ID: "e", DependsOn: []string{"b"}},
	})
	p := strategy[int, int](Limits{MaxNodes: 5}, nil)
	ready, err := p.Generate(ctx, s, 2)
	if err != nil || len(ready) != 2 || ready[0].ID != "a" || ready[1].ID != "b" {
		t.Fatalf("ready=%+v err=%v", ready, err)
	}
	s, err = p.Update(ctx, s, []search.Evaluation[Task[int, int], int]{
		{Candidate: ready[0], Failed: true, Error: "failed"}, {Candidate: ready[1], Value: 7},
	})
	if err != nil || s.Done || s.Nodes[2].Status != Blocked || s.Nodes[3].Status != Blocked {
		t.Fatalf("state=%+v err=%v", s, err)
	}
	ready, err = p.Generate(ctx, s, 2)
	if err != nil || len(ready) != 1 || ready[0].ID != "e" || ready[0].Parents[0].Value != 7 {
		t.Fatalf("ready=%+v err=%v", ready, err)
	}
	s, err = p.Update(ctx, s, []search.Evaluation[Task[int, int], int]{{Candidate: ready[0], Value: 9}})
	if err != nil || !s.Done || s.Nodes[4].Value != 9 {
		t.Fatalf("state=%+v err=%v", s, err)
	}
}

func TestExpansionRejectsDuplicateAndBudget(t *testing.T) {
	for _, added := range [][]Node[int]{
		{{ID: "a"}}, {{ID: "b"}, {ID: "c"}},
		{{ID: "b", DependsOn: []string{"b"}}},
	} {
		s := Initial[int, int]([]Node[int]{{ID: "a"}})
		p := strategy(Limits{MaxNodes: 2}, func(context.Context, []Record[int, int], []Record[int, int]) ([]Node[int], error) {
			return added, nil
		})
		_, err := p.Update(context.Background(), s, []search.Evaluation[Task[int, int], int]{{Candidate: Task[int, int]{ID: "a"}}})
		if err == nil || s.Nodes[0].Status != Pending {
			t.Fatalf("invalid expansion: %+v, err=%v", added, err)
		}
	}
}
