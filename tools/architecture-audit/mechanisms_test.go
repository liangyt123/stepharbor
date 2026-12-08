package main

import "testing"

func TestMechanismOracle(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, "go.mod", "module example.com/auditfixture\n\ngo 1.23.0\n")
	writeFixture(t, root, "src/queue/queue.go", `package queue
type JobState string
const Done JobState = "done"
type JobStatus struct { State JobState }
type Store interface { Apply() error; Transact() error }
`)
	writeFixture(t, root, "src/core/core.go", `package core
import (
	"encoding/json"
	"sync"
	"example.com/auditfixture/src/queue"
)
type Fake struct{}
func (Fake) Apply() error { return nil }
func first(s queue.Store, j queue.JobStatus, mu *sync.Mutex) {
	if j.State == queue.Done { _ = s.Apply() }
	_ = s.Transact()
	mu.Lock()
	defer mu.Unlock()
	_, _ = json.Marshal(j)
}
func second(s queue.Store, j queue.JobStatus) {
	if queue.Done == j.State { _ = s.Apply() }
	_ = Fake{}.Apply()
	_, _ = json.Marshal(j)
}
func other(j struct{ State string }) { _ = j.State == "done" }
`)
	report, err := scan(root, Limits{Complexity: 15, Lines: 100, Nesting: 4}, true, true)
	if err != nil {
		t.Fatal(err)
	}
	const p = "example.com/auditfixture/src/queue."
	want := map[string]int{}
	want["state-transition|"+p+"Store.Apply"] = 2
	want["persistence|"+p+"Store.Transact"] = 1
	want["state-predicate|"+p+"JobStatus.State == \"done\""] = 2
	want["concurrency|sync.Mutex.Lock"] = 1
	want["concurrency|sync.Mutex.Unlock"] = 1
	want["serialization|encoding/json.Marshal"] = 2
	for _, site := range report.Mechanisms.Sites {
		key := site.Category + "|" + site.Operation
		if want[key] == 0 || site.Line <= 0 || site.Column <= 0 {
			t.Fatalf("unexpected site: %+v", site)
		}
		want[key]--
	}
	for key, missing := range want {
		if missing != 0 {
			t.Errorf("missing %s: %d", key, missing)
		}
	}
	if len(report.Mechanisms.Sites) != 9 || len(report.Mechanisms.Groups) != 3 {
		t.Fatalf("wrong inventory: %+v", report.Mechanisms)
	}
	for _, group := range report.Mechanisms.Groups {
		if group.Owners != 2 || group.Sites != 2 || len(group.Packages) != 1 {
			t.Fatalf("wrong group: %+v", group)
		}
	}
	t.Log("mechanism oracle: 9 labeled sites, 3 repeated-operation groups")
}
