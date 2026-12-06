package artifact

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestFilesystemConcurrentPublication(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	s, err := NewFilesystem(root, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	data := bytes.Repeat([]byte{0, 255, 128, 7}, 16384)
	refs := make(chan Ref, 32)
	var wg sync.WaitGroup
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r, err := s.Put(ctx, bytes.NewReader(data), "application/octet-stream")
			if err != nil {
				t.Error(err)
				return
			}
			refs <- r
		}()
	}
	wg.Wait()
	close(refs)
	var ref Ref
	for r := range refs {
		if ref.SHA256 != "" && ref != r {
			t.Fatal("different references")
		}
		ref = r
	}
	if ref.Size != int64(len(data)) {
		t.Fatal(ref)
	}
	entries, err := os.ReadDir(root)
	if err != nil || len(entries) != 1 {
		t.Fatalf("entries=%v err=%v", entries, err)
	}
	reopened, err := NewFilesystem(root, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	r, err := reopened.Open(ctx, ref)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := io.ReadAll(r)
	r.Close()
	if err != nil || !bytes.Equal(raw, data) {
		t.Fatal("invalid content")
	}
	if err := os.WriteFile(filepath.Join(root, ref.SHA256), bytes.Repeat([]byte{1}, len(data)), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := reopened.Open(ctx, ref); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("corruption: %v", err)
	}
	if _, err := reopened.Put(ctx, bytes.NewReader(data), "application/octet-stream"); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("overwrote corrupt digest: %v", err)
	}
}

func TestFilesystemBounds(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	s, err := NewFilesystem(root, 8)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Put(ctx, bytes.NewReader(make([]byte, 9)), ""); !errors.Is(err, ErrTooLarge) {
		t.Fatal(err)
	}
	if _, err := s.Open(ctx, Ref{SHA256: "../secret", Size: 1}); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := s.Put(cancelled, bytes.NewReader(nil), ""); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(root)
	if err != nil || len(entries) != 0 {
		t.Fatalf("temporary file leaked: %v %v", entries, err)
	}
	ref, err := s.Put(ctx, bytes.NewReader(nil), "")
	if err != nil || ref.Size != 0 {
		t.Fatal(ref, err)
	}
	r, err := s.Open(ctx, ref)
	if err != nil {
		t.Fatal(err)
	}
	r.Close()
}
