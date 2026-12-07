package worker

import (
	"github.com/liangyt123/stepharbor/src/queue"
	"testing"
	"time"
)

func TestPersistenceGroupsStableAndBarriers(t *testing.T) {
	makeCall := func(id string, lease time.Duration) applyCall {
		return applyCall{lease: lease, item: queue.ApplyItem{Job: queue.Job{ID: id}}}
	}
	a, b, c, d := makeCall("a", time.Second), makeCall("b", 0), makeCall("c", time.Second), makeCall("d", 0)
	input := []applyCall{a, b, c, d}
	check := func(want string) {
		t.Helper()
		var got string
		for _, call := range groupPersistenceCalls(nil, input) {
			got += call.item.Job.ID
		}
		if got != want {
			t.Fatalf("got %s want %s", got, want)
		}
	}
	check("acbd")
	input[3].item.Job.ID = "a"
	check("abca")
	input[3] = d
	input[1].item.Transition.Wait = &queue.Wait{Key: "wait", Deadline: time.Now()}
	check("abcd")
}
