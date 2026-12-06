package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRankingOnlyPermutes(t *testing.T) {
	a, b := polynomialFixture(coverage[0], 0), polynomialFixture(coverage[1], 1)
	candidates := []Candidate{{Polynomial: &a}, {Polynomial: &b}}
	for _, tc := range []struct {
		order []int
		ok    bool
	}{{[]int{1, 0}, true}, {[]int{1, 1}, false}, {[]int{2, 0}, false}, {[]int{0}, false}} {
		out, err := orderPolynomials(context.Background(), func(context.Context, string) (modelReply, error) { return modelReply{Order: tc.order}, nil }, candidates)
		if (err == nil) != tc.ok || (tc.ok && (out[0].Polynomial != &b || out[1].Polynomial != &a)) {
			t.Fatalf("order=%v out=%v err=%v", tc.order, out, err)
		}
	}
}
func TestJevCoverageBoundsAndFallback(t *testing.T) {
	for _, tc := range []struct {
		goal, width string
		probability float64
		ok          bool
	}{{coverage[0], "1", .9, true}, {"unknown", "1", .9, false}, {coverage[0], "4", .9, false}, {coverage[0], "1", .1, false}} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/v1/systemone" || r.Method != http.MethodPost {
				t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			}
			fmt.Fprintf(w, `{"Answers":{"goal":{"Type":"choice","Choice":%q,"Probabilities":{%q:%g}},"width":{"Type":"choice","Choice":%q,"Probabilities":{%q:0.9}}}}`, tc.goal, tc.goal, tc.probability, tc.width, tc.width)
		}))
		g, n, _, err := chooseCoverage(context.Background(), server.URL, coverage[:1], 3)
		if (err == nil) != tc.ok || (tc.ok && (g != tc.goal || n != 1)) {
			t.Fatalf("goal=%s width=%d err=%v", g, n, err)
		}
		server.Close()
	}
	// Unavailable JevAny must retain the exact deterministic coverage policy.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusServiceUnavailable) }))
	defer server.Close()
	s := &State{}
	out, err := polynomialCandidates(context.Background(), Config{Benchmark: "coverage", JevURL: server.URL}, s, 2, func(context.Context, string) (modelReply, error) {
		return modelReply{Polynomials: []Polynomial{polynomialFixture(coverage[0], 0)}}, nil
	})
	if err != nil || len(out) != 1 || s.Decisions[0].Source != "coverage-rules-fallback" {
		t.Fatalf("%v %+v %v", out, s.Decisions, err)
	}
}
