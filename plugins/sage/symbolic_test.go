package sage

import (
	"context"
	"os"
	"testing"
)

func symbolicRequests() []Request {
	// f=x-y and g=x^2-1 in the catalog's dense coefficient order.
	args := []int{7, 0, -1, 0, 0, 1, 0, 0, 0, 0, 0, -1, 0, 0, 0, 0, 0, 0, 1, 0, 0}
	return []Request{
		{"polynomial-multivariate", append(append([]int(nil), args...), 2)},
		{"polynomial-resultant", args},
		{"polynomial-groebner", args},
		{"polynomial-elimination", args},
		{"polynomial-system", args},
		{"polynomial-groebner", make([]int, 21)},
	}
}

func TestSymbolicBounds(t *testing.T) {
	requests := symbolicRequests()
	requests[len(requests)-1].Args[0] = 7
	for _, req := range requests {
		if err := req.Validate(); err != nil {
			t.Fatalf("%+v: %v", req, err)
		}
	}
	for _, req := range []Request{
		{"polynomial-resultant", []int{7, 1, 2}},
		{"polynomial-system", append([]int{37}, make([]int, 20)...)},
		{"polynomial-groebner", append([]int{9}, make([]int, 20)...)},
		{"polynomial-multivariate", append(append([]int{7}, make([]int, 20)...), 3)},
	} {
		if req.Validate() == nil {
			t.Fatalf("invalid request accepted: %+v", req)
		}
	}
}

func TestRealSageSymbolic(t *testing.T) {
	if os.Getenv("STEPHARBOR_SAGE_REAL") != "1" {
		t.Skip("requires installed SageMath")
	}
	client, err := Open(context.Background(), "sage")
	if err != nil {
		t.Fatal(err)
	}
	requests := symbolicRequests()
	requests[len(requests)-1].Args[0] = 7
	for _, req := range requests {
		if _, err := client.Run(context.Background(), req); err != nil {
			t.Fatalf("%+v: %v", req, err)
		}
	}
}
