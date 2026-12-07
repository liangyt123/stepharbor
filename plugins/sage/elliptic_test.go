package sage

import (
	"context"
	"os"
	"testing"
)

func ellipticRequests() []Request {
	return []Request{
		{"elliptic-subgroup", []int{7, 0, 3, 1, 2}},
		{"elliptic-subgroup", []int{7, 0, 1, 3, 0}},
		{"elliptic-inverse-polynomial", []int{7, 0, 3, 1, 2}},
		{"elliptic-inverse-polynomial", []int{7, 0, 1, 3, 0}},
		{"elliptic-division", []int{7, 0, 3, 3}},
		{"elliptic-division", []int{7, 0, 3, 4}},
		{"elliptic-division", []int{7, 0, 3, 5}},
		{"elliptic-double-fiber", []int{7, 0, 3, 1}},
	}
}

func TestEllipticRequestBounds(t *testing.T) {
	for _, req := range ellipticRequests() {
		if err := req.Validate(); err != nil {
			t.Fatalf("valid request %+v: %v", req, err)
		}
	}
	for _, req := range []Request{
		{"elliptic-subgroup", []int{7, 0, 3, 1, 1}},
		{"elliptic-subgroup", []int{7, 0, 3, 7, 2}},
		{"elliptic-inverse-polynomial", []int{7, 0, 0, 0, 0}},
		{"elliptic-division", []int{5, 1, 1, 5}},
		{"elliptic-division", []int{7, 0, 3, 6}},
		{"elliptic-double-fiber", []int{7, 0, 3, 7}},
	} {
		if req.Validate() == nil {
			t.Fatalf("invalid request accepted: %+v", req)
		}
	}
}

func TestRealSageElliptic(t *testing.T) {
	if os.Getenv("STEPHARBOR_SAGE_REAL") != "1" {
		t.Skip("requires installed SageMath")
	}
	client, err := Open(context.Background(), "sage")
	if err != nil {
		t.Fatal(err)
	}
	for _, req := range ellipticRequests() {
		receipt, err := client.Run(context.Background(), req)
		if err != nil {
			t.Fatalf("%+v: %v", req, err)
		}
		t.Logf("%+v", receipt)
	}
}
