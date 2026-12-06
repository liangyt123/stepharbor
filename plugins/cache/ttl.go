package cache

import (
	"sync"
	"time"
)

type ttlEntry[V any] struct {
	value   V
	expires time.Time
}

// TTLMap is a small typed cache for a bounded key space. Expiration is
// checked on access; callers with unbounded keys should use a size-limited
// backing cache instead. Zero value is usable. Values are not copied.
type TTLMap[K comparable, V any] struct {
	mu      sync.Mutex
	entries map[K]ttlEntry[V]
}

func (m *TTLMap[K, V]) Get(key K) (V, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	entry, ok := m.entries[key]
	if ok && time.Now().Before(entry.expires) {
		return entry.value, true
	}
	delete(m.entries, key)
	var zero V
	return zero, false
}

func (m *TTLMap[K, V]) Put(key K, value V, ttl time.Duration) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if ttl <= 0 {
		delete(m.entries, key)
		return
	}
	if m.entries == nil {
		m.entries = make(map[K]ttlEntry[V])
	}
	m.entries[key] = ttlEntry[V]{value: value, expires: time.Now().Add(ttl)}
}

func (m *TTLMap[K, V]) Clear() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.entries = nil
}
