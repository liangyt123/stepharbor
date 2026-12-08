package orchestration

import . "github.com/liangyt123/stepharbor/src/orchestration"

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"testing"
	"time"
)

var zeroTreeDeadline time.Time

// Keep algorithmic boundary coverage fast and deterministic. The real
// adapters are exercised independently by TestTreeCancellationIntegration.
type treeFixture struct {
	groups map[string][]treeGroup
	done   map[string]int
	fault  string
	err    error
}

func (s *treeFixture) listTreeGroups(ctx context.Context, parent, after string) ([]treeGroup, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var page []treeGroup
	for _, row := range s.groups[parent] {
		if row.ID > after {
			page = append(page, row)
		}
	}
	sort.Slice(page, func(i, j int) bool { return page[i].ID < page[j].ID })
	return page[:min(len(page), treePageSize)], nil
}

func (s *treeFixture) Cancel(ctx context.Context, group Group, _ string) (int, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if group.ID == s.fault {
		return 0, s.err
	}
	s.done[group.ID]++
	return 1, nil
}

func TestTreeTraversalPageBoundaries(t *testing.T) {
	for _, count := range []int{0, 1, treePageSize - 1, treePageSize, treePageSize + 1, 2 * treePageSize, 2*treePageSize + 1} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			s := &treeFixture{groups: make(map[string][]treeGroup), done: make(map[string]int)}
			for i := range count {
				g := NewGroup("root", uint64(i), 0, zeroTreeDeadline)
				s.groups["root"] = append(s.groups["root"], treeGroup{ID: g.ID, Expected: 2})
				for j := range 2 {
					child := g.ChildID(j)
					nested := NewGroup(child, 0, 0, zeroTreeDeadline)
					s.groups[child] = []treeGroup{{ID: nested.ID, Expected: 1}}
				}
			}
			if err := cancelDescendants(context.Background(), s, "root", "stop"); err != nil {
				t.Fatal(err)
			}
			if len(s.done) != count*3 {
				t.Fatalf("visited %d groups, want %d", len(s.done), count*3)
			}
			for id, n := range s.done {
				if n != 1 {
					t.Fatalf("group %s visited %d times", id, n)
				}
			}
		})
	}
}

func TestTreeTraversalDeepAndInterrupted(t *testing.T) {
	const depth = 256
	s := &treeFixture{groups: make(map[string][]treeGroup), done: make(map[string]int)}
	parent := "root"
	for i := range depth {
		g := NewGroup(parent, 0, 0, zeroTreeDeadline)
		s.groups[parent] = []treeGroup{{ID: g.ID, Expected: 1}}
		parent = g.ChildID(0)
		if i == 127 {
			s.fault = g.ID
		}
	}
	s.err = errors.New("injected storage failure")
	if err := cancelDescendants(context.Background(), s, "root", "stop"); !errors.Is(err, s.err) {
		t.Fatalf("expected interruption, got %v", err)
	}
	if len(s.done) != 127 {
		t.Fatalf("traversal continued beyond failed group: %d", len(s.done))
	}
	s.fault = ""
	if err := cancelDescendants(context.Background(), s, "root", "stop"); err != nil {
		t.Fatal(err)
	}
	if len(s.done) != depth {
		t.Fatalf("recovery missed descendants: %d/%d", len(s.done), depth)
	}
}

func TestTreeTraversalCancelledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	g := NewGroup("root", 0, 0, zeroTreeDeadline)
	s := &treeFixture{
		groups: map[string][]treeGroup{"root": {{ID: g.ID, Expected: 1}}},
		done:   make(map[string]int),
	}
	if err := cancelDescendants(ctx, s, "root", "stop"); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation, got %v", err)
	}
	if len(s.done) != 0 {
		t.Fatal("cancelled traversal touched storage")
	}
}
