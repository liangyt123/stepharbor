package search

import "testing"

func TestHistoryObservations(t *testing.T) {
	items := []StateKey{
		{ID: "a", Fingerprint: "one"},
		{ID: "b", ParentID: "a", Fingerprint: "two"},
		{ID: "c", ParentID: "b", Fingerprint: "one"},
		{ID: "d", ParentID: "c", Fingerprint: "one"},
		{ID: "e", ParentID: "a"},
	}
	h := NewHistory(items, func(key StateKey) StateKey { return key })
	a := h.Observe(items[0], 4)
	if a.Visits != 2 || a.HasParent || a.Repeated || a.Stagnant || a.AncestorCycle {
		t.Fatalf("root=%+v", a)
	}
	b := h.Observe(items[1], 4)
	if b.Visits != 1 || !b.HasParent || b.Parent.ID != "a" || b.Repeated || b.Stagnant || b.AncestorCycle {
		t.Fatalf("progress=%+v", b)
	}
	c := h.Observe(items[2], 4)
	if !c.Repeated || c.Stagnant || !c.AncestorCycle {
		t.Fatalf("cycle=%+v", c)
	}
	d := h.Observe(items[3], 4)
	if !d.Repeated || !d.Stagnant || !d.AncestorCycle {
		t.Fatalf("stagnant=%+v", d)
	}
	e := h.Observe(items[4], 4)
	if e.Repeated || e.Stagnant || e.AncestorCycle {
		t.Fatalf("empty fingerprint=%+v", e)
	}
}

func TestHistoryBoundedBrokenLinks(t *testing.T) {
	items := []StateKey{
		{ID: "a", ParentID: "b", Fingerprint: "one"},
		{ID: "b", ParentID: "a", Fingerprint: "two"},
		{ID: "c", ParentID: "missing", Fingerprint: "one"},
	}
	h := NewHistory(items, func(key StateKey) StateKey { return key })
	if result := h.Observe(items[0], 0); result.AncestorCycle {
		t.Fatalf("ancestor bound ignored: %+v", result)
	}
	if result := h.Observe(items[0], 2); !result.AncestorCycle {
		t.Fatalf("cycle not observed: %+v", result)
	}
	if result := h.Observe(items[2], 4); result.HasParent || !result.Repeated || result.AncestorCycle {
		t.Fatalf("broken link=%+v", result)
	}
}
