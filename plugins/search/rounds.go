package search

import (
	"fmt"

	"github.com/liangyt123/stepharbor/src/dag"
	"github.com/liangyt123/stepharbor/src/dag/model"
)

// RoundNodes builds a repeated, fixed topology. Roles in one phase run
// independently; each later phase sees all earlier outputs in its round.
// The next round's first phase depends only on the preceding final phase.
// Inputs are created by the caller. This does not schedule or execute work.
// Invalid or oversized templates return nil; BindDAG remains the authority
// for validating submitted graph limits.
func RoundNodes[Q any](rounds int, phases [][]string, input func(int, string) Q) []dag.Node[Q] {
	if rounds < 1 || rounds > 1000 || len(phases) == 0 || input == nil {
		return nil
	}
	count := 0
	seen := map[string]bool{}
	for _, phase := range phases {
		if len(phase) == 0 {
			return nil
		}
		for _, role := range phase {
			if !model.ValidID(fmt.Sprintf("r%02d-%s", rounds, role)) || role == "" || seen[role] {
				return nil
			}
			seen[role] = true
			count++
			if count > 1000/rounds {
				return nil
			}
		}
	}
	nodes := make([]dag.Node[Q], 0, rounds*count)
	var previous []string
	for round := 1; round <= rounds; round++ {
		var earlier []string
		for _, phase := range phases {
			deps := earlier
			if len(earlier) == 0 {
				deps = previous
			}
			current := make([]string, 0, len(phase))
			for _, role := range phase {
				id := fmt.Sprintf("r%02d-%s", round, role)
				nodes = append(nodes, dag.Node[Q]{ID: id, Input: input(round, role), DependsOn: append([]string(nil), deps...)})
				current = append(current, id)
			}
			earlier = append(earlier, current...)
			previous = current
		}
	}
	return nodes
}
