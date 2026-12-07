package ristrettostore

import (
	"testing"
	"time"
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
