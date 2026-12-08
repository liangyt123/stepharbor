package main

import "testing"

func TestDownstreamMechanismOracle(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, "go.mod", "module example.com/consumer\n\ngo 1.23.0\n\nrequire github.com/liangyt123/stepharbor v0.0.0\nreplace github.com/liangyt123/stepharbor => ./framework\n")
	writeFixture(t, root, "framework/go.mod", "module github.com/liangyt123/stepharbor\n\ngo 1.23.0\n")
	writeFixture(t, root, "framework/src/queue/queue.go", `package queue
type JobStatus struct { State string }
type Store interface { Apply() error }
`)
	writeFixture(t, root, "consumer.go", `package consumer
import "github.com/liangyt123/stepharbor/src/queue"
func first(s queue.Store, j queue.JobStatus) { if j.State == "done" { _ = s.Apply() } }
func second(s queue.Store, j queue.JobStatus) { if "done" == j.State { _ = s.Apply() } }
type Fake struct{}
func (Fake) Apply() error { return nil }
func other() { _ = Fake{}.Apply() }
`)
	report, err := scan(root, Limits{Complexity: 15, Lines: 100, Nesting: 4}, false, true)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]int{"state-transition|" + frameworkModule + "/src/queue.Store.Apply": 2, "state-predicate|" + frameworkModule + "/src/queue.JobStatus.State == \"done\"": 2}
	for _, site := range report.Mechanisms.Sites {
		key := site.Category + "|" + site.Operation
		if want[key] == 0 {
			t.Fatalf("unexpected observation: %+v", site)
		}
		want[key]--
	}
	for key, count := range want {
		if count != 0 {
			t.Errorf("missing %s: %d", key, count)
		}
	}
	if len(report.Mechanisms.Groups) != 2 {
		t.Fatal(report.Mechanisms.Groups)
	}
}
