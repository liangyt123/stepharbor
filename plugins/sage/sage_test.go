package sage

import (
	"context"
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
	if err != nil || r.Result.Order != 3 || c.Identity() == "" {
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
	for _, req := range []Request{{"integer-factor", []int{84}}, {"cyclic-action", []int{7, 4}}, {"elliptic-double", []int{5, 1, 1}}, {"elliptic-double", []int{7, 0, 1}}} {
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
