// Package rediscache binds a Redis read-through cache to an authoritative loader.
package rediscache

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync/atomic"
	"time"

	"github.com/liangyt123/stepharbor/plugins/cache"

	"github.com/redis/go-redis/v9"
)

type config[V any] struct {
	prefix               string
	stream, node         string
	ttl, timeout         time.Duration
	keyLimit, valueLimit int
	readValid            func(V) bool
	load                 func(context.Context, string) (V, error)
}

type Option[V any] func(*config[V])

// WithPrefix selects a versioned key namespace.
func WithPrefix[V any](prefix string) Option[V] {
	return func(c *config[V]) { c.prefix = prefix }
}

func WithTTL[V any](ttl time.Duration) Option[V] {
	return func(c *config[V]) { c.ttl = ttl }
}

func WithLimits[V any](key, value int) Option[V] {
	return func(c *config[V]) { c.keyLimit, c.valueLimit = key, value }
}

func WithTimeout[V any](timeout time.Duration) Option[V] {
	return func(c *config[V]) { c.timeout = timeout }
}

// WithReadValidation can be stricter than the write eligibility policy.
func WithReadValidation[V any](valid func(V) bool) Option[V] {
	return func(c *config[V]) { c.readValid = valid }
}

// WithInvalidation publishes writes to a per-cache Redis Stream. Each process
// consumes the stream through its own group and evicts its local L1 entries.
func WithInvalidation[V any](stream, nodeID string) Option[V] {
	return func(c *config[V]) { c.stream, c.node = stream, nodeID }
}

// WithLoad enables single-key read-through. A tier-only cache needs no loader.
func WithLoad[V any](load func(context.Context, string) (V, error)) Option[V] {
	return func(c *config[V]) { c.load = load }
}

// Cache owns Redis storage policy and monitoring. The optional loader is
// independent of the tier used by the authoritative batch reader.
type Cache[V any] struct {
	client               *redis.Client
	cfg                  config[V]
	cacheable            func(V) bool
	reader               *cache.Reader[string, V]
	hits, misses, errors atomic.Int64
}

func New[V any](client *redis.Client, cacheable func(V) bool, options ...Option[V]) *Cache[V] {
	cfg := config[V]{ttl: time.Minute, timeout: 25 * time.Millisecond, keyLimit: 128, valueLimit: 16 << 10, readValid: cacheable}
	for _, option := range options {
		option(&cfg)
	}
	if cacheable == nil || cfg.readValid == nil || cfg.ttl <= 0 || cfg.timeout <= 0 || cfg.keyLimit <= 0 || cfg.valueLimit <= 0 || (client != nil && cfg.prefix == "") || (cfg.stream == "") != (cfg.node == "") {
		panic("redis cache: invalid loader configuration")
	}
	c := &Cache[V]{client: client, cfg: cfg, cacheable: cacheable}
	if cfg.load != nil {
		c.reader = cache.BindReader(cache.ReadPolicy[string, V]{Lookup: c.lookup, Load: cfg.load, Fill: c.fill})
	}
	return c
}

func (c *Cache[V]) Get(ctx context.Context, key string) (V, error) {
	if c.reader == nil {
		var zero V
		return zero, errors.New("redis cache: Get requires WithLoad")
	}
	return c.reader.Get(ctx, key)
}

// Tier adapts Redis to a composable cache level. MGET and pipelined SET keep
// batch behavior; a surrounding BatchReader can place an in-process tier ahead
// of Redis and the authoritative loader after it.
func (c *Cache[V]) Tier() cache.BatchTier[string, V] {
	return cache.BatchTier[string, V]{Lookup: c.lookupMany, Fill: c.fillMany}
}

// TierWithKey adapts Redis to another key type such as cache.ScopedKey. The
// encoder must produce unique Redis keys for all keys in the namespace.
func TierWithKey[K comparable, V any](c *Cache[V], encode func(K) string) cache.BatchTier[K, V] {
	if encode == nil {
		panic("redis cache: tier key encoder is required")
	}
	return cache.BatchTier[K, V]{
		Lookup: func(ctx context.Context, keys []K) (map[K]V, error) {
			encoded := make([]string, len(keys))
			byEncoded := make(map[string]K, len(keys))
			for i, key := range keys {
				encoded[i] = encode(key)
				byEncoded[encoded[i]] = key
			}
			values, err := c.lookupMany(ctx, encoded)
			if err != nil {
				return nil, err
			}
			result := make(map[K]V, len(values))
			for encodedKey, value := range values {
				if key, ok := byEncoded[encodedKey]; ok {
					result[key] = value
				}
			}
			return result, nil
		},
		Fill: func(ctx context.Context, values map[K]V) error {
			encoded := make(map[string]V, len(values))
			for key, value := range values {
				encoded[encode(key)] = value
			}
			return c.fillMany(ctx, encoded)
		},
	}
}

func (c *Cache[V]) lookupMany(ctx context.Context, keys []string) (map[string]V, error) {
	values := make(map[string]V, len(keys))
	if c.client == nil || len(keys) == 0 {
		return values, nil
	}
	validKeys := make([]string, 0, len(keys))
	redisKeys := make([]string, 0, len(keys))
	for _, key := range keys {
		if len(key) > c.cfg.keyLimit {
			c.misses.Add(1)
			continue
		}
		validKeys = append(validKeys, key)
		redisKeys = append(redisKeys, c.cfg.prefix+key)
	}
	if len(redisKeys) == 0 {
		return values, nil
	}
	op, cancel := context.WithTimeout(ctx, c.cfg.timeout)
	defer cancel()
	rawValues, err := c.client.MGet(op, redisKeys...).Result()
	if err != nil {
		c.errors.Add(1)
		return nil, err
	}
	for i, raw := range rawValues {
		if raw == nil {
			c.misses.Add(1)
			continue
		}
		var data []byte
		switch v := raw.(type) {
		case string:
			data = []byte(v)
		case []byte:
			data = v
		default:
			c.errors.Add(1)
			c.misses.Add(1)
			continue
		}
		var value V
		if len(data) > c.cfg.valueLimit || json.Unmarshal(data, &value) != nil || !c.cfg.readValid(value) {
			c.errors.Add(1)
			c.misses.Add(1)
			continue
		}
		values[validKeys[i]] = value
		c.hits.Add(1)
	}
	return values, nil
}

func (c *Cache[V]) fillMany(ctx context.Context, values map[string]V) error {
	if c.client == nil || len(values) == 0 {
		return nil
	}
	op, cancel := context.WithTimeout(ctx, c.cfg.timeout)
	defer cancel()
	queue := func(pipe redis.Pipeliner) error {
		for key, value := range values {
			if len(key) > c.cfg.keyLimit || !c.cacheable(value) {
				continue
			}
			data, marshalErr := json.Marshal(value)
			if marshalErr != nil || len(data) > c.cfg.valueLimit {
				continue
			}
			pipe.Set(op, c.cfg.prefix+key, data, c.cfg.ttl)
			if c.cfg.stream != "" {
				pipe.XAdd(op, &redis.XAddArgs{Stream: c.cfg.stream, MaxLen: 100_000, Approx: true, Values: map[string]any{"key": key, "origin": c.cfg.node}})
			}
		}
		return nil
	}
	var err error
	if c.cfg.stream != "" {
		_, err = c.client.TxPipelined(op, queue)
	} else {
		_, err = c.client.Pipelined(op, queue)
	}
	if err != nil {
		c.errors.Add(1)
	}
	return err
}

func (c *Cache[V]) lookup(ctx context.Context, key string) (V, bool) {
	var value V
	if c.client == nil || len(key) > c.cfg.keyLimit {
		return value, false
	}
	op, cancel := context.WithTimeout(ctx, c.cfg.timeout)
	raw, err := c.client.Get(op, c.cfg.prefix+key).Bytes()
	cancel()
	if err == nil {
		if len(raw) <= c.cfg.valueLimit && json.Unmarshal(raw, &value) == nil && c.cfg.readValid(value) {
			c.hits.Add(1)
			return value, true
		}
		c.errors.Add(1)
	} else if err != redis.Nil {
		c.errors.Add(1)
	}
	c.misses.Add(1)
	var zero V
	return zero, false
}

func (c *Cache[V]) fill(ctx context.Context, key string, value V) {
	_ = c.fillMany(ctx, map[string]V{key: value})
}

type Stats struct {
	Hits, Misses, Errors int64
}

func (c *Cache[V]) Stats() Stats {
	return Stats{c.hits.Load(), c.misses.Load(), c.errors.Load()}
}

func (c *Cache[V]) WriteMetrics(out io.Writer, name string) {
	s := c.Stats()
	fmt.Fprintf(out, "%s_hits_total %d\n%s_misses_total %d\n%s_errors_total %d\n", name, s.Hits, name, s.Misses, name, s.Errors)
}
