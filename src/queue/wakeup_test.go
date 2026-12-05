package queue

import (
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
