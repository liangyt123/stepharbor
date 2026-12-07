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

func TestFiniteCyclicEquality(t *testing.T) {
	e := Equality{Domain: "ZMod", Modulus: 7, Left: "2*(4*x)", Right: "x"}
	statement, witness, err := inspectEquality(e)
	if err != nil || witness != nil || statement != "∀ x : ZMod 7, ((2 : ZMod 7) * ((4 : ZMod 7) * x)) = x" {
		t.Fatalf("statement=%q witness=%+v error=%v", statement, witness, err)
	}
	e.Modulus = 8
	if _, w, err := inspectEquality(e); err != nil || w == nil {
		t.Fatalf("expected modular counterexample: %+v %v", w, err)
	}
	e.Left, e.Right, e.Modulus = "x-1", "x+6", 7
	if _, w, err := inspectEquality(e); err != nil || w != nil {
		t.Fatalf("modular subtraction mismatch: %+v %v", w, err)
	}
	for _, bad := range []Equality{
		{Domain: "ZMod", Modulus: 0, Left: "x", Right: "x"},
		{Domain: "ZMod", Modulus: 258, Left: "x", Right: "x"},
		{Domain: "Nat", Modulus: 7, Left: "x", Right: "x"},
	} {
		if _, _, err := inspectEquality(bad); err == nil {
			t.Fatalf("accepted invalid modulus: %+v", bad)
		}
	}
}
