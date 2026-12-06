package main

import "testing"

func TestEqualityWitness(t *testing.T) {
	for _, tc := range []struct {
		e       Equality
		refuted bool
	}{
		{Equality{Domain: "Nat", Left: "x-y", Right: "x"}, true},
		{Equality{Domain: "Int", Left: "pow(x+1,2)", Right: "pow(x,2)+1"}, true},
		{Equality{Domain: "Nat", Left: "x-x", Right: "0"}, false},
		{Equality{Domain: "Int", Left: "x+y", Right: "y+x"}, false},
	} {
		_, w, err := inspectEquality(tc.e)
		if err != nil || (w != nil) != tc.refuted {
			t.Fatalf("%+v: witness=%+v err=%v", tc.e, w, err)
		}
	}
	e := Equality{Domain: "Int", Left: "x+1", Right: "1+x"}
	reverse := e
	reverse.Left, reverse.Right = e.Right, e.Left
	if equalityKey(e) != equalityKey(reverse) {
		t.Fatal("reversed equality not deduplicated")
	}
	if _, _, err := inspectEquality(Equality{Domain: "Int", Left: "pow(x,100)", Right: "0"}); err == nil {
		t.Fatal("unbounded exponent")
	}
}
