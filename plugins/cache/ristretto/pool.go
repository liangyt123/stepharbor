package ristrettostore

import (
	"errors"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/dgraph-io/ristretto"
)

// PoolConfig controls the shared admission budget. Event callbacks may run
// concurrently and must not reenter the cache.
type PoolConfig struct {
	NumCounters        int64
	MaxCost            int64
	BufferItems        int64
	IgnoreInternalCost bool
	OnReject           func()
	OnEvict            func()
}

// Pool shares a single cost budget across independently typed namespaces.
type Pool struct {
	cache *ristretto.Cache
	next  atomic.Uint64
}

// NewPool requires a positive cost budget. Zero tuning parameters select
// the framework defaults; explicitly negative parameters remain invalid.
func NewPool(cfg PoolConfig) (*Pool, error) {
	if cfg.MaxCost <= 0 || cfg.NumCounters < 0 || cfg.BufferItems < 0 {
		return nil, errors.New("ristretto pool: positive cost budget and nonnegative tuning parameters are required")
	}
	if cfg.NumCounters == 0 {
		cfg.NumCounters = 20000
	}
	if cfg.BufferItems == 0 {
		cfg.BufferItems = 64
	}
	config := &ristretto.Config{
		NumCounters: cfg.NumCounters, MaxCost: cfg.MaxCost, BufferItems: cfg.BufferItems,
		IgnoreInternalCost: cfg.IgnoreInternalCost,
	}
	if cfg.OnReject != nil {
		config.OnReject = func(*ristretto.Item) { cfg.OnReject() }
	}
	if cfg.OnEvict != nil {
		config.OnEvict = func(*ristretto.Item) { cfg.OnEvict() }
	}
	backend, err := ristretto.NewCache(config)
	if err != nil {
		return nil, err
	}
	return &Pool{cache: backend}, nil
}

// Namespace provides typed access to one key space within a Pool.
type Namespace[V any] struct {
	pool   *Pool
	prefix string
}

// Bind creates an independent namespace. Keep it for the lifetime of the
// corresponding data source and reuse it on every request.
func Bind[V any](pool *Pool) Namespace[V] {
	return Namespace[V]{pool: pool, prefix: strconv.FormatUint(pool.next.Add(1), 10) + ":"}
}

type namespaceValue[V any] struct{ value V }

func (n Namespace[V]) Get(key string) (V, bool) {
	value, found := n.pool.cache.Get(n.prefix + key)
	if !found {
		var zero V
		return zero, false
	}
	typed, ok := value.(namespaceValue[V])
	return typed.value, ok
}

// SetWithTTL queues an asynchronous write. True means the buffer accepted
// the write; the cost policy may still reject it.
func (n Namespace[V]) SetWithTTL(key string, value V, cost int64, ttl time.Duration) bool {
	return n.pool.cache.SetWithTTL(n.prefix+key, namespaceValue[V]{value}, cost, ttl)
}

// Delete invalidates a key in this namespace.
func (n Namespace[V]) Delete(key string) { n.pool.cache.Del(n.prefix + key) }

// Wait waits for queued writes to be processed.
func (p *Pool) Wait() { p.cache.Wait() }

// Close releases the backing cache after its users have stopped.
func (p *Pool) Close() { p.cache.Close() }
