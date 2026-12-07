package lean

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestNativeInputBoundary(t *testing.T) {
	for _, in := range []NativeInput{
		{Statement: "True", Operation: "formalize"},
		{Statement: "∀ n : ℕ, n + 0 = n", Operation: "prove", Recipe: "simp"},
		{Statement: "False", Operation: "refute", Recipe: "decide"},
	} {
		if err := in.Validate(); err != nil {
			t.Fatal(err)
		}
	}
	for _, in := range []NativeInput{
		{Statement: "", Operation: "formalize"},
		{Statement: "True\x00", Operation: "formalize"},
		{Statement: strings.Repeat("x", 8193), Operation: "formalize"},
		{Statement: "True", Operation: "prove", Recipe: "combine"},
		{Statement: "True", Operation: "formalize", Recipe: "simp"},
	} {
		if err := in.Validate(); err == nil {
			t.Fatalf("accepted %+v", in)
		}
	}
}

func TestNativeResultBinding(t *testing.T) {
	in := NativeInput{Statement: "True", Operation: "prove", Recipe: "simp"}
	image := "sha256:" + strings.Repeat("a", 64)
	valid := NativeResult{Status: "experimental", ProofStatus: "unverified", InputSHA256: fmt.Sprintf("%x", sha256.Sum256([]byte(in.Statement))), Statement: "True", ReplayStatus: "matched", Polarity: "prove", Recipe: "simp", Image: image, CandidateProofSHA256: strings.Repeat("b", 64)}
	raw, _ := json.Marshal(valid)
	if _, err := decodeNativeResult(string(raw), image, in); err != nil {
		t.Fatal(err)
	}
	for _, mutate := range []func(*NativeResult){
		func(r *NativeResult) { r.ProofStatus = "proved" },
		func(r *NativeResult) { r.InputSHA256 = "wrong" },
		func(r *NativeResult) { r.Polarity = "refute" },
		func(r *NativeResult) { r.Image = "wrong" },
		func(r *NativeResult) { r.Axioms = []string{"sorryAx"} },
		func(r *NativeResult) { r.ReplayStatus = "" },
	} {
		r := valid
		mutate(&r)
		raw, _ := json.Marshal(r)
		if _, err := decodeNativeResult(string(raw), image, in); err == nil {
			t.Fatalf("accepted %+v", r)
		}
	}
	if _, err := decodeNativeResult(string(raw)+"{}", image, in); err == nil {
		t.Fatal("accepted trailing data")
	}
}
