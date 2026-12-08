package search

import (
	"reflect"
	"testing"

	"github.com/liangyt123/stepharbor/src/dag"
)

func TestJoinBranchesUsesTailAndPreservesOrder(t *testing.T) {
	join := dag.Node[int]{ID: "join", DependsOn: []string{"plan", "previous"}}
	got := JoinBranches(join, []string{"a", "b"}, func(i int, id string) []dag.Node[int] {
		if i == 0 {
			return []dag.Node[int]{{ID: id + "-lemma", DependsOn: []string{"plan"}}, {ID: id, DependsOn: []string{"plan", id + "-lemma"}}}
		}
		return []dag.Node[int]{{ID: id, DependsOn: []string{"plan", "older"}}}
	})
	if len(got) != 4 || !reflect.DeepEqual(got[3].DependsOn, []string{"plan", "previous", "a", "b"}) || !reflect.DeepEqual(got[1].DependsOn, []string{"plan", "a-lemma"}) || !reflect.DeepEqual(got[2].DependsOn, []string{"plan", "older"}) {
		t.Fatalf("nodes=%+v", got)
	}
	if !reflect.DeepEqual(join.DependsOn, []string{"plan", "previous"}) {
		t.Fatal("join input mutated")
	}
	invalid := JoinBranches(join, []int{1}, func(int, int) []dag.Node[int] { return nil })
	if invalid == nil || len(invalid) != 0 {
		t.Fatal("invalid branch must produce a rejected expansion")
	}
}
