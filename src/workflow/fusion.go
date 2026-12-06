package workflow

import "sort"

// compileFusion runs once on a validated, reachable graph. Only linear
// replay-safe edges may be elided. Counting all predecessors prevents
// crossing a join, including edges from non-replay-safe steps. Excluding
// edges to start also breaks cycles whose only external entry is start.
// Every other reachable cycle has an entry with multiple predecessors.
func compileFusion[S any](start string, steps map[string]Step[S], limit int) (map[string]string, [][]string) {
	if limit <= 1 {
		return nil, nil
	}
	incoming := make(map[string]int, len(steps))
	for _, step := range steps {
		for _, next := range step.Next {
			incoming[next]++
		}
	}
	edges := make(map[string]string)
	predecessor := make(map[string]bool)
	for name, step := range steps {
		if !step.ReplaySafe || step.Async != nil || len(step.Next) != 1 {
			continue
		}
		next := step.Next[0]
		target := steps[next]
		if next == start || incoming[next] != 1 || !target.ReplaySafe || target.Async != nil {
			continue
		}
		edges[name] = next
		predecessor[next] = true
	}
	heads := make([]string, 0, len(edges))
	for name := range edges {
		if !predecessor[name] {
			heads = append(heads, name)
		}
	}
	sort.Strings(heads)
	allowed := make(map[string]string, len(edges))
	var groups [][]string
	for _, head := range heads {
		for node := head; node != ""; {
			group := []string{node}
			next := edges[node]
			for len(group) < limit && next != "" {
				allowed[node] = next
				node = next
				group = append(group, node)
				next = edges[node]
			}
			if len(group) > 1 {
				groups = append(groups, group)
			}
			node = next
		}
	}
	return allowed, groups
}

// FusionGroups returns the deterministic, statically eligible multi-step
// groups in the execution plan. Groups never change durable step identities;
// runtime outcomes can still introduce boundaries within a group.
func (p *Plan[S, R]) FusionGroups() [][]string {
	groups := make([][]string, len(p.fusionGroups))
	for i, group := range p.fusionGroups {
		groups[i] = append([]string(nil), group...)
	}
	return groups
}
