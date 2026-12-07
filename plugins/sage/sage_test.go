package sage

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestBoundedRequests(t *testing.T) {
	for _, r := range []Request{{"integer-factor", []int{84}}, {"cyclic-action", []int{7, 4}}, {"elliptic-double", []int{5, 1, 1}}} {
		if err := r.Validate(); err != nil {
			t.Fatal(err)
		}
	}
	for _, r := range []Request{{"eval", []int{1}}, {"cyclic-action", []int{8, 2}}, {"elliptic-double", []int{9, 1, 1}}, {"elliptic-double", []int{5, 0, 0}}, {"integer-factor", []int{1000001}}} {
		if r.Validate() == nil {
			t.Fatalf("accepted %+v", r)
		}
	}
}

func TestLocalProtocol(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell fixture")
	}
	path := filepath.Join(t.TempDir(), "sage")
	script := "#!/bin/sh\nif [ \"$1\" = --version ]; then echo 'SageMath version fixture'; exit 0; fi\ncat >/dev/null\necho '{\"Size\":7,\"Kernel\":1,\"Image\":7,\"Order\":3,\"Cycles\":[[1,1],[3,2]],\"Factors\":[]}'\n"
	if err := os.WriteFile(path, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	c, err := Open(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	r, err := c.Run(context.Background(), Request{"cyclic-action", []int{7, 4}})
	if err != nil || string(r.Result["Order"]) != "3" || c.Identity() == "" {
		t.Fatalf("%+v %v", r, err)
	}
	if _, err := c.Run(context.Background(), Request{"eval", nil}); err == nil {
		t.Fatal("invalid operation executed")
	}
	if err := os.WriteFile(path, []byte("#!/bin/sh\necho '{}'\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Run(context.Background(), Request{"cyclic-action", []int{7, 4}}); err == nil {
		t.Fatal("incomplete reply accepted")
	}
}

func TestRealSage(t *testing.T) {
	if os.Getenv("STEPHARBOR_SAGE_REAL") != "1" {
		t.Skip("requires installed SageMath")
	}
	c, err := Open(context.Background(), "sage")
	if err != nil {
		t.Fatal(err)
	}
	for _, req := range []Request{{"integer-factor", []int{84}}, {"cyclic-action", []int{7, 4}}, {"elliptic-double", []int{5, 1, 1}}, {"elliptic-double", []int{7, 0, 1}}, {"linear-congruence", []int{6, 4, 10}}, {"polynomial-derivative", []int{3, 2, 5}}, {"polynomial-roots", []int{7, -1, 0, 1}}, {"polynomial-roots", []int{5, 0, 0}}, {"matrix-det", []int{2, 1, 2, 3, 4}}} {
		r, err := c.Run(context.Background(), req)
		if err != nil {
			t.Fatalf("%+v: %v", req, err)
		}
		t.Logf("%+v", r)
	}
}

func TestCaptureBound(t *testing.T) {
	var b limitedBuffer
	n, err := b.Write(make([]byte, 65537))
	if err != nil || n != 65537 || !b.overflow || b.buffer.Len() != 65536 {
		t.Fatal("output capture is not bounded")
	}
}

func TestCatalogContract(t *testing.T) {
	var d map[string]descriptor
	want := []string{"integer-factor", "cyclic-action", "elliptic-double", "linear-congruence", "polynomial-derivative", "polynomial-roots", "matrix-det", "elliptic-subgroup", "elliptic-inverse-polynomial", "elliptic-division", "elliptic-double-fiber", "polynomial-multivariate", "polynomial-resultant", "polynomial-groebner", "polynomial-elimination", "polynomial-system"}
	if err := json.Unmarshal([]byte(Catalog()), &d); err != nil || len(d) != len(want) {
		t.Fatalf("%v %+v", err, d)
	}
	for _, name := range want {
		entry, ok := d[name]
		if !ok || entry.Description == "" || len(entry.Bounds) == 0 || len(entry.Outputs) == 0 {
			t.Fatalf("missing or incomplete catalog operation %s", name)
		}
	}
	for _, r := range []Request{{"linear-congruence", []int{6, 4, 10}}, {"polynomial-derivative", []int{1}}, {"polynomial-roots", []int{7, -1, 0, 1}}, {"matrix-det", []int{2, 1, 2, 3, 4}}} {
		if err := r.Validate(); err != nil {
			t.Fatal(err)
		}
	}
	for _, r := range []Request{{"linear-congruence", []int{1, 2, 4097}}, {"polynomial-derivative", []int{1001}}, {"polynomial-roots", []int{9, 1}}, {"matrix-det", []int{2, 1, 2, 3}}, {"matrix-det", []int{4, 1}}} {
		if r.Validate() == nil {
			t.Fatalf("accepted %+v", r)
		}
	}
	for _, raw := range []string{`{"Solutions":[null]}`, `{"Solutions":[1.0]}`, `{"Solutions":null}`, `{"Roots":[]}`, `{"Solutions":[],"Extra":1}`} {
		var v Result
		if err := json.Unmarshal([]byte(raw), &v); err != nil {
			t.Fatal(err)
		}
		if validateResult("linear-congruence", v) == nil {
			t.Fatalf("accepted %s", raw)
		}
	}
	var v Result
	if err := json.Unmarshal([]byte(`{"Solutions":[4,9]}`), &v); err != nil || validateResult("linear-congruence", v) != nil {
		t.Fatalf("valid result rejected: %v", err)
	}
}
