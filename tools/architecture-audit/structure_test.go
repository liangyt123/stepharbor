package main

import "testing"

func TestStructuralAuditOracle(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, "go.mod", "module example.com/auditfixture\n\ngo 1.23.0\n")
	writeFixture(t, root, "a.go", "package fixture\nfunc A(x int) int { y := x + 1; y *= 2; return y }\nfunc B(x int) int { y := x + 1; y *= 2; return y }\nfunc C(x int) int { y := x + 2; y *= 2; return y }\nfunc D(x int) int { return A(x) }\nfunc E(x int) int { return D(x) }\n")
	report, err := scan(root, Limits{Complexity: 15, Lines: 100, Nesting: 4}, true, true)
	if err != nil {
		t.Fatal(err)
	}
	const p = "example.com/auditfixture."
	groups := report.Structure.IdenticalBodies
	if len(groups) != 1 || len(groups[0].Members) != 2 ||
		groups[0].Members[0].Symbol != p+"A" || groups[0].Members[1].Symbol != p+"B" {
		t.Fatalf("wrong structure groups: %+v", groups)
	}
	chains := report.Structure.ForwardChains
	if len(chains) != 1 || len(chains[0].Members) != 3 || chains[0].Cycle ||
		chains[0].Members[0].Symbol != p+"E" || chains[0].Members[2].Symbol != p+"A" {
		t.Fatalf("wrong forwarding chains: %+v", chains)
	}
}

func TestMechanismOverlapOracle(t *testing.T) {
	sites := MechanismReport{Sites: []MechanismSite{
		{Package: "a", Category: "persistence", Operation: "write"},
		{Package: "a", Category: "serialization", Operation: "encode"},
		{Package: "a", Category: "state", Operation: "advance"},
		{Package: "b", Category: "persistence", Operation: "write"},
		{Package: "b", Category: "serialization", Operation: "encode"},
		{Package: "b", Category: "state", Operation: "fail"},
		{Package: "c", Category: "persistence", Operation: "write"},
	}}
	groups := mechanismOverlap(sites)
	if len(groups) != 1 || groups[0].Left != "a" || groups[0].Right != "b" ||
		len(groups[0].Shared) != 2 || len(groups[0].LeftOnly) != 1 || len(groups[0].RightOnly) != 1 {
		t.Fatalf("wrong overlap groups: %+v", groups)
	}
}
