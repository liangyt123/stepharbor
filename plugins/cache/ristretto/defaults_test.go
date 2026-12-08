package ristrettostore

import (
	"context"
	"testing"
	"time"

	"github.com/liangyt123/stepharbor/plugins/cache"
)

func TestStoreSimpleDefaults(t *testing.T) {
	s, err := New(Config[string, int]{MaxCost: 100})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if s.config.HardTTL != time.Minute || s.config.Cost(42) != 1 || s.config.Key("key") != "key" {
		t.Fatal("unexpected defaults")
	}
	if !s.Put("answer", 42) {
		t.Fatal("write rejected")
	}
	if value, hit := s.Get("answer"); !hit || value != 42 {
		t.Fatalf("value=%d hit=%t", value, hit)
	}
	s.Delete("answer")
	if value, hit := s.Get("answer"); hit || value != 0 {
		t.Fatal("deleted value returned")
	}
}

func TestStoreDefaultsPreservePolicy(t *testing.T) {
	s, err := New(Config[string, string]{MaxCost: 2, HardTTL: time.Second, Cost: func(s string) int64 { return int64(len(s)) }})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if s.config.HardTTL != time.Second || s.Put("oversized", "abc") {
		t.Fatal("explicit policy ignored")
	}
	if _, hit := s.Get("oversized"); hit {
		t.Fatal("oversized value returned")
	}
	if s, err := New(Config[int, int]{MaxCost: 10}); err == nil {
		s.Close()
		t.Fatal("non-string key requires explicit encoder")
	}
	for _, cfg := range []Config[string, int]{{}, {MaxCost: 10, HardTTL: -time.Second}, {MaxCost: 10, NumCounters: -1}, {MaxCost: 10, BufferItems: -1}} {
		if s, err := New(cfg); err == nil {
			s.Close()
			t.Fatalf("accepted invalid configuration: %+v", cfg)
		}
	}
}

func TestScopedLoaderUsesStoreTTLDefault(t *testing.T) {
	load := func(_ context.Context, _ string, keys []string) (map[string]int, error) {
		result := make(map[string]int, len(keys))
		for _, key := range keys {
			result[key] = 42
		}
		return result, nil
	}
	cfg := Config[cache.ScopedKey[string, string], int]{
		Key:     func(k cache.ScopedKey[string, string]) string { return k.Scope + ":" + k.Key },
		MaxCost: 100,
	}
	loader, err := NewScopedLoader(30*time.Second, load, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer loader.Close()
	if loader.backend.config.HardTTL != time.Minute {
		t.Fatal("loader and store TTL defaults differ")
	}
	if value, err := loader.Get(context.Background(), "scope", "key"); err != nil || value != 42 {
		t.Fatalf("value=%d err=%v", value, err)
	}
}
