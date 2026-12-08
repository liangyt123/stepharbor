package queue

import (
	"errors"
	"testing"
)

func TestWakeupBroadcast(t *testing.T) {
	var w Wakeup
	a, b := w.ReadySignal(), w.ReadySignal()
	w.Notify()
	for _, ch := range []<-chan struct{}{a, b} {
		select {
		case <-ch:
		default:
			t.Fatal("missed broadcast")
		}
	}
	c := w.ReadySignal()
	select {
	case <-c:
		t.Fatal("stale notification")
	default:
	}
	w.Notify()
	w.Notify()
	select {
	case <-c:
	default:
		t.Fatal("missed next broadcast")
	}
	var nilWakeup *Wakeup
	nilWakeup.Notify()
	if nilWakeup.ReadySignal() != nil {
		t.Fatal("nil wakeup enabled")
	}
}

func TestNotifyAppliedOnlyAcknowledged(t *testing.T) {
	var w Wakeup
	ready := w.ReadySignal()
	done, releaseDone := w.SubscribeResult("done")
	defer releaseDone()
	failed, releaseFailed := w.SubscribeResult("failed")
	defer releaseFailed()
	next, releaseNext := w.SubscribeResult("next")
	defer releaseNext()
	items := []ApplyItem{
		{Job: Job{ID: "done"}, Transition: Transition{Complete: true}},
		{Job: Job{ID: "failed"}, Transition: Transition{Complete: true}},
		{Job: Job{ID: "next"}, Transition: Transition{Next: "step"}},
	}
	failure := errors.New("unknown commit")
	w.NotifyApplied(items, []error{nil, failure, nil})
	for _, signal := range []<-chan struct{}{ready, done} {
		select {
		case <-signal:
		default:
			t.Fatal("missing acknowledgment notification")
		}
	}
	ready = w.ReadySignal()
	w.NotifyApplied(items[1:2], []error{failure})
	w.NotifyApplied(items, []error{nil})
	for _, signal := range []<-chan struct{}{ready, failed, next} {
		select {
		case <-signal:
			t.Fatal("unexpected notification")
		default:
		}
	}
	var disabled *Wakeup
	disabled.NotifyApplied(items, []error{nil, failure, nil})
}
