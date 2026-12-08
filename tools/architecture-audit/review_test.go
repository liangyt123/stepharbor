package main

import "testing"

func TestArchitectureReviewOracle(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, "go.mod", "module example.com/auditfixture\n\ngo 1.23.0\n")
	writeFixture(t, root, "src/core/core.go", `package core

import "example.com/auditfixture/tools/support"

type A interface { Run(x int) error }
type B interface { Run(y int) error }
type Different interface { Run(string) error }
type Empty interface{}
type Alias = A

func used(x int) int { return x }
func Exposed(x int) int { return used(x) }
func Called(x int) int { return used(x) }
func altered(x int) int { return used(x+1) }
func swapped(x, y int) int { return add(y,x) }
func add(x,y int) int { return x+y }
func deadA() { deadB() }
func deadB() { deadA() }
func registered() {}
var callback = registered
func viaMethod() {}
type Worker struct{}
func (Worker) Run() { viaMethod() }
func supportUse() { support.Run() }
func init() { _ = callback; supportUse(); altered(1); swapped(1,2) }
`)
	writeFixture(t, root, "tools/support/support.go", "package support\nfunc Run() {}\n")
	writeFixture(t, root, "examples/client/client.go", "package client\nimport \"example.com/auditfixture/src/core\"\nfunc Entry() { core.Called(1) }\n")
	report, err := scan(root, Limits{Complexity: 15, Lines: 100, Nesting: 4}, true, true)
	if err != nil {
		t.Fatal(err)
	}
	const p = "example.com/auditfixture/src/core."
	want := map[string]bool{}
	for _, key := range []string{
		"api-no-cross-package-reference|" + p + "Exposed",
		"api-no-cross-package-reference|example.com/auditfixture/examples/client.Entry",
		"private-function-unreached-candidate|" + p + "deadA",
		"private-function-unreached-candidate|" + p + "deadB",
		"exact-forwarder-candidate|" + p + "Exposed",
		"exact-forwarder-candidate|" + p + "Called",
		"exact-forwarder-candidate|" + p + "deadA",
		"exact-forwarder-candidate|" + p + "deadB",
		"exact-forwarder-candidate|" + p + "supportUse",
		"identical-interface-method-set|" + p + "A",
		"runtime-support-dependency|example.com/auditfixture/src/core -> example.com/auditfixture/tools/support",
	} {
		want[key] = true
	}
	tp, fp := 0, 0
	for _, finding := range report.Review {
		key := finding.Rule + "|" + finding.Symbol
		if !want[key] {
			t.Errorf("unexpected review finding: %+v", finding)
			fp++
			continue
		}
		delete(want, key)
		tp++
		if finding.Rule == "identical-interface-method-set" &&
			(len(finding.Related) != 1 || finding.Related[0].Symbol != p+"B") {
			t.Fatalf("wrong interface group: %+v", finding)
		}
	}
	t.Logf("architecture review oracle: TP=%d FP=%d FN=%d", tp, fp, len(want))
	if len(want) != 0 || fp != 0 {
		t.Fatalf("review oracle missing=%v false positives=%d", want, fp)
	}
	for _, finding := range report.Findings {
		if finding.Hard {
			t.Fatalf("review-only findings changed gate: %+v", finding)
		}
	}
}
