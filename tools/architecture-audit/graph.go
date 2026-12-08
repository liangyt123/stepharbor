package main

import "sort"

type Component struct {
	ID       int
	Packages []string
	Depth    int
	Cyclic   bool
}

type Cycle struct {
	Packages []string
	Path     []string
	Edges    []Edge
}

// graphMetrics condenses strongly connected components into a DAG. Depth is
// the longest downstream path in that DAG, measured in component edges.
func graphMetrics(packages map[string]*Package, imports map[string]map[string]bool, edges []Edge) ([]Component, []Cycle) {
	names := make([]string, 0, len(packages))
	for name := range packages {
		names = append(names, name)
	}
	sort.Strings(names)

	adjacency := make(map[string][]string, len(names))
	for _, name := range names {
		packages[name].FanIn = 0
		packages[name].FanOut = 0
		packages[name].Depth = 0
		packages[name].Cyclic = false

		for target := range imports[name] {
			if packages[target] != nil {
				adjacency[name] = append(adjacency[name], target)
			}
		}
		sort.Strings(adjacency[name])
	}

	for _, name := range names {
		for _, target := range adjacency[name] {
			packages[name].FanOut++
			packages[target].FanIn++
		}
	}

	sccs := stronglyConnectedComponents(names, adjacency)
	sort.Slice(sccs, func(i, j int) bool {
		return sccs[i][0] < sccs[j][0]
	})

	componentOf := make(map[string]int, len(names))
	for id, members := range sccs {
		for _, name := range members {
			componentOf[name] = id
		}
	}

	dag := make([]map[int]bool, len(sccs))
	indegree := make([]int, len(sccs))
	for i := range dag {
		dag[i] = map[int]bool{}
	}
	for from, targets := range adjacency {
		fromID := componentOf[from]
		for _, target := range targets {
			toID := componentOf[target]
			if fromID == toID || dag[fromID][toID] {
				continue
			}
			dag[fromID][toID] = true
			indegree[toID]++
		}
	}

	queue := make([]int, 0, len(sccs))
	for id, degree := range indegree {
		if degree == 0 {
			queue = append(queue, id)
		}
	}
	topological := make([]int, 0, len(sccs))
	for head := 0; head < len(queue); head++ {
		id := queue[head]
		topological = append(topological, id)

		targets := make([]int, 0, len(dag[id]))
		for target := range dag[id] {
			targets = append(targets, target)
		}
		sort.Ints(targets)
		for _, target := range targets {
			indegree[target]--
			if indegree[target] == 0 {
				queue = append(queue, target)
			}
		}
	}

	depths := make([]int, len(sccs))
	for i := len(topological) - 1; i >= 0; i-- {
		id := topological[i]
		for target := range dag[id] {
			if candidate := 1 + depths[target]; candidate > depths[id] {
				depths[id] = candidate
			}
		}
	}

	components := make([]Component, 0, len(sccs))
	cycles := make([]Cycle, 0)
	for id, members := range sccs {
		cyclic := len(members) > 1
		if len(members) == 1 && dagHasSelfEdge(members[0], adjacency) {
			cyclic = true
		}

		components = append(components, Component{
			ID:       id,
			Packages: append([]string(nil), members...),
			Depth:    depths[id],
			Cyclic:   cyclic,
		})

		for _, name := range members {
			packages[name].Component = id
			packages[name].Depth = depths[id]
			packages[name].Cyclic = cyclic
		}

		if cyclic {
			path := findCyclePath(members, adjacency)
			cycles = append(cycles, Cycle{
				Packages: append([]string(nil), members...),
				Path:     path,
				Edges:    cycleEvidence(path, edges),
			})
		}
	}
	return components, cycles
}

func stronglyConnectedComponents(nodes []string, adjacency map[string][]string) [][]string {
	index := 0
	indices := make(map[string]int, len(nodes))
	lowlink := make(map[string]int, len(nodes))
	onStack := make(map[string]bool, len(nodes))
	stack := make([]string, 0, len(nodes))
	components := make([][]string, 0)

	var visit func(string)
	visit = func(node string) {
		indices[node] = index
		lowlink[node] = index
		index++
		stack = append(stack, node)
		onStack[node] = true

		for _, target := range adjacency[node] {
			if _, seen := indices[target]; !seen {
				visit(target)
				if lowlink[target] < lowlink[node] {
					lowlink[node] = lowlink[target]
				}
			} else if onStack[target] && indices[target] < lowlink[node] {
				lowlink[node] = indices[target]
			}
		}

		if lowlink[node] != indices[node] {
			return
		}

		component := make([]string, 0)
		for {
			last := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			onStack[last] = false
			component = append(component, last)
			if last == node {
				break
			}
		}
		sort.Strings(component)
		components = append(components, component)
	}

	for _, node := range nodes {
		if _, seen := indices[node]; !seen {
			visit(node)
		}
	}
	return components
}

func dagHasSelfEdge(node string, adjacency map[string][]string) bool {
	for _, target := range adjacency[node] {
		if target == node {
			return true
		}
	}
	return false
}

// findCyclePath uses reverse BFS from the lexicographically first package.
// It returns one deterministic representative cycle in O(V+E).
func findCyclePath(component []string, adjacency map[string][]string) []string {
	if len(component) == 0 {
		return nil
	}
	allowed := make(map[string]bool, len(component))
	reverse := make(map[string][]string, len(component))
	for _, name := range component {
		allowed[name] = true
	}
	for _, from := range component {
		for _, to := range adjacency[from] {
			if allowed[to] {
				reverse[to] = append(reverse[to], from)
			}
		}
	}
	for name := range reverse {
		sort.Strings(reverse[name])
	}

	start := component[0]
	nextToStart := map[string]string{}
	seen := map[string]bool{start: true}
	queue := []string{start}
	for head := 0; head < len(queue); head++ {
		current := queue[head]
		for _, predecessor := range reverse[current] {
			if seen[predecessor] {
				continue
			}
			seen[predecessor] = true
			nextToStart[predecessor] = current
			queue = append(queue, predecessor)
		}
	}

	for _, neighbor := range adjacency[start] {
		if !allowed[neighbor] {
			continue
		}
		if neighbor == start {
			return []string{start, start}
		}
		if _, reachesStart := nextToStart[neighbor]; !reachesStart {
			continue
		}

		path := []string{start, neighbor}
		current := neighbor
		for current != start {
			current = nextToStart[current]
			path = append(path, current)
		}
		return path
	}
	return nil
}

func cycleEvidence(path []string, edges []Edge) []Edge {
	if len(path) < 2 {
		return nil
	}
	type pair struct {
		from string
		to   string
	}
	first := make(map[pair]Edge, len(edges))
	for _, edge := range edges {
		key := pair{from: edge.From, to: edge.To}
		selected, exists := first[key]
		if !exists || edge.File < selected.File ||
			(edge.File == selected.File && edge.Line < selected.Line) {
			first[key] = edge
		}
	}

	result := make([]Edge, 0, len(path)-1)
	for i := 0; i+1 < len(path); i++ {
		if edge, ok := first[pair{from: path[i], to: path[i+1]}]; ok {
			result = append(result, edge)
		}
	}
	return result
}
