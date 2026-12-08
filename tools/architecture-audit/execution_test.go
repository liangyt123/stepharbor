package main

import "testing"

func TestExecutionPathOracle(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, "go.mod", "module example.com/auditfixture\n\ngo 1.23.0\n")
	writeFixture(t, root, "src/queue/queue.go", `package queue
type Store interface { Apply() error; Transact() error }
`)
	writeFixture(t, root, "a.go", `package fixture
import "example.com/auditfixture/src/queue"
func applyA(s queue.Store) { _ = s.Apply() }
func writeA(s queue.Store) { _ = s.Transact() }
func applyB(s queue.Store) { _ = s.Apply() }
func writeB(s queue.Store) { _ = s.Transact() }
func RouteA(s queue.Store) { applyA(s); writeA(s) }
func RouteB(s queue.Store) { applyB(s); writeB(s) }
func Shared(s queue.Store) { RouteA(s) }
func Reverse(s queue.Store) { writeA(s); applyA(s) }
func Exclusive(s queue.Store, flag bool) { if flag { applyA(s) } else { writeA(s) } }
func Repeat(s queue.Store) { RouteA(s); RouteA(s) }
func Async(s queue.Store) { go applyA(s); defer writeA(s) }
`)
	report, err := scan(root, Limits{Complexity: 15, Lines: 100, Nesting: 4}, true, true)
	if err != nil {
		t.Fatal(err)
	}
	execution := report.FunctionGraph.Execution
	if len(execution.Groups) != 1 {
		t.Fatalf("expected one duplicate operation sequence, got %+v", execution.Groups)
	}
	group := execution.Groups[0]
	if len(group.Operations) != 2 || len(group.Routes) != 2 {
		t.Fatalf("wrong duplicate group: %+v", group)
	}
	const p = "example.com/auditfixture."
	for _, route := range group.Routes {
		if route.Entry != p+"RouteA" && route.Entry != p+"RouteB" {
			t.Fatalf("shared, reverse or exclusive branch was counted: %+v", route)
		}
		for _, event := range route.Events {
			if len(event.Via) != 1 || event.Via[0].From != route.Entry || event.Site.Line <= 0 {
				t.Fatalf("missing call-chain evidence: %+v", event)
			}
		}
	}
	if len(execution.Repeats) != 1 || execution.Repeats[0].Trace.Entry != p+"Repeat" {
		t.Fatalf("wrong within-path repeats: %+v", execution.Repeats)
	}
	t.Log("execution oracle: two distinct cross-function routes, one within-route repeat, shared helper and exclusive branches excluded")
}
