package cache

import (
	"context"
	"errors"
	"math"
	"math/rand"
	"sync"
	"sync/atomic"
	"time"

	"github.com/liangyt123/stepharbor/src/batch"
	"github.com/liangyt123/stepharbor/src/operation"
)

type State uint8

const (
	Miss State = iota
	Fresh
	Stale
)

// Policy defines the soft refresh boundary and the hard expiration boundary.
type Policy struct {
	SoftTTL time.Duration
	HardTTL time.Duration
}

func (p Policy) State(age time.Duration) State {
	if age < 0 || age >= p.HardTTL {
		return Miss
	}
	if age < p.SoftTTL {
		return Fresh
	}
	return Stale
}

type Entry[V any] struct {
	Value  V
	Loaded time.Time
}

type Event uint8

const (
	HitFresh Event = iota
	HitStale
	HitMiss
	RefreshDropped
	LoadError
	RefreshSampledOut
)

var ErrRefreshUnavailable = errors.New("cache refresh queue unavailable")

// Options delegates storage and batch loading to the caller. Lookup and
// Store must support concurrent access. Store should use the same HardTTL
// as Policy and may reject entries without failing the current load.
// Load must return an entry for every requested key (including negatives).
type Options[K comparable, V any] struct {
	Policy           Policy
	RefreshBuffer    int // bounded number of queued refresh keys
	RefreshTimeout   time.Duration
	RefreshWorkers   int
	RefreshBatchSize int
	RefreshBatchWait time.Duration
	RefreshRate      float64
	// RefreshRateSet distinguishes an explicit zero from the default rate of one.
	RefreshRateSet bool
	// RefreshGroup keeps keys from different logical loaders in separate batches.
	// Empty groups are treated as one shared batch.
	RefreshGroup func(K) string
	// LoadResource optionally shares resource admission across foreground
	// misses and background refreshes. Fresh hits never acquire permits.
	LoadResource operation.ResourcePolicy
	// Lower tiers have independent TTLs. A lower-tier hit is a new local
	// admission, not proof of global freshness. Use versioned immutable
	// values or a domain that accepts independent per-tier expiry.
	// Refresh bypasses tier lookups and updates the tiers from authority.
	Tiers        []BatchTier[K, V]
	OnCacheError func(error)
	Lookup       func(K) (Entry[V], bool)
	Load         func(context.Context, []K) (map[K]V, error)
	Store        func([]K, map[K]V, time.Time)
	Observe      func(Event)
}

// SWR shares loads for overlapping key sets, serves soft-stale entries,
// and batches hard misses. Storage eviction and value ownership remain
// explicit caller policies. Values should be treated as immutable.
type SWR[K comparable, V any] struct {
	options       Options[K, V]
	load          func(context.Context, []K) (map[K]V, error)
	refreshLoader *operation.Operation[[]K, map[K]V]
	flights       Group[K, V]
	refresh       chan refreshTask[K, V]
	mu            sync.Mutex
	stopped       bool
	started       bool
	cancel        context.CancelFunc
	done          chan struct{}
	counts        [6]atomic.Int64
	loads         atomic.Int64
}

type refreshTask[K comparable, V any] struct {
	flight *Flight[K, V]
	group  string
}

func NewSWR[K comparable, V any](options Options[K, V]) *SWR[K, V] {
	if options.Policy.SoftTTL <= 0 || options.Policy.HardTTL < options.Policy.SoftTTL ||
		options.RefreshBuffer < 1 || options.RefreshTimeout <= 0 || options.Lookup == nil ||
		options.Load == nil || options.Store == nil {
		panic("cache: invalid SWR options")
	}
	if options.RefreshWorkers <= 0 {
		options.RefreshWorkers = 4
	}
	if options.RefreshBatchSize <= 0 {
		options.RefreshBatchSize = 50
	}
	if options.RefreshBatchWait < 0 {
		panic("cache: negative SWR batch wait")
	}
	if options.RefreshBatchWait == 0 {
		options.RefreshBatchWait = 10 * time.Millisecond
	}
	if options.RefreshRate == 0 && !options.RefreshRateSet {
		options.RefreshRate = 1
	}
	if math.IsNaN(options.RefreshRate) || options.RefreshRate < 0 || options.RefreshRate > 1 {
		panic("cache: invalid SWR refresh rate")
	}
	c := &SWR[K, V]{
		options: options,
		refresh: make(chan refreshTask[K, V], options.RefreshBuffer),
		done:    make(chan struct{}),
	}
	// Count actual authority invocations, after resource admission.
	// Lower-tier hits and rejected admissions never reach this handler.
	authority := func(ctx context.Context, keys []K) (map[K]V, error) {
		c.loads.Add(1)
		return options.Load(ctx, keys)
	}
	loader, err := operation.New(operation.Config[[]K, map[K]V]{
		Name: "cache-load", Resource: options.LoadResource, Handle: authority,
	})
	if err != nil {
		panic(err)
	}
	load := loader.Execute
	refresh := authority
	refreshResource := options.LoadResource
	if len(options.Tiers) > 0 {
		reader, err := NewBatchReader(BatchPolicy[K, V]{
			Tiers:        options.Tiers,
			OnCacheError: options.OnCacheError,
			Load: func(ctx context.Context, keys []K) (map[K]V, error) {
				values, err := loader.Execute(ctx, keys)
				if err == nil {
					err = requireKeys(keys, values)
				}
				return values, err
			},
		})
		if err != nil {
			panic(err)
		}
		load = reader.GetMany
		refresh = reader.load
		refreshResource = nil
	}
	refreshLoader, err := operation.New(operation.Config[[]K, map[K]V]{
		Name: "cache-refresh", Timeout: options.RefreshTimeout,
		Resource: refreshResource, Handle: refresh,
	})
	if err != nil {
		panic(err)
	}
	// Direct operations allocate no background workers. Foreground loads
	// remain available before Run and after the refresh service stops.
	if err := loader.Start(context.Background()); err != nil {
		panic(err)
	}
	if err := refreshLoader.Start(context.Background()); err != nil {
		panic(err)
	}
	c.load, c.refreshLoader = load, refreshLoader
	return c
}

func (c *SWR[K, V]) observe(event Event) {
	c.counts[event].Add(1)
	if c.options.Observe != nil {
		c.options.Observe(event)
	}
}

// Get returns a single key using the same policy as GetMany.
func (c *SWR[K, V]) Get(ctx context.Context, key K) (V, error) {
	if err := ctx.Err(); err != nil {
		var zero V
		return zero, err
	}
	// Keep the common single-key fresh hit out of Fetch's batch machinery:
	// no dedup map, flight slices, or callback are needed for this case.
	if entry, ok := c.options.Lookup(key); ok && c.options.Policy.State(time.Since(entry.Loaded)) == Fresh {
		c.observe(HitFresh)
		return entry.Value, nil
	}
	var value V
	err := c.Fetch(ctx, []K{key}, func(_ K, v V) { value = v })
	return value, err
}

// GetMany deduplicates keys and returns results keyed by the original keys.
func (c *SWR[K, V]) GetMany(ctx context.Context, keys []K) (map[K]V, error) {
	result := make(map[K]V, len(keys))
	if err := c.Fetch(ctx, keys, func(k K, v V) { result[k] = v }); err != nil {
		return nil, err
	}
	return result, nil
}

// Fetch delivers each unique key at most once, on the calling goroutine.
// It avoids an intermediate result map when adapting an existing caller.
// A callback may receive partial results before an error; discard them if
// the domain operation requires an all-or-nothing result.
func (c *SWR[K, V]) Fetch(ctx context.Context, keys []K, consume func(K, V)) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	seen := make(map[K]bool, len(keys))
	var leaders, waiting, stale []*Flight[K, V]
	for _, key := range keys {
		if seen[key] {
			continue
		}
		seen[key] = true
		entry, ok := c.options.Lookup(key)
		state := Miss
		if ok {
			state = c.options.Policy.State(time.Since(entry.Loaded))
		}
		switch state {
		case Fresh:
			c.observe(HitFresh)
			consume(key, entry.Value)
		case Stale:
			c.observe(HitStale)
			consume(key, entry.Value)
			if c.options.RefreshRate < 1 && rand.Float64() >= c.options.RefreshRate {
				c.observe(RefreshSampledOut)
				continue
			}
			if f, owned := c.flights.Claim(key); owned {
				// A preceding load may have completed between lookup and Claim.
				if latest, found := c.options.Lookup(key); found && c.options.Policy.State(time.Since(latest.Loaded)) == Fresh {
					c.flights.Complete(f, latest.Value, nil)
				} else {
					stale = append(stale, f)
				}
			}
		default:
			c.observe(HitMiss)
			f, owned := c.flights.Claim(key)
			waiting = append(waiting, f)
			if owned {
				// Recheck after acquiring ownership to avoid a duplicate load
				// if a previous flight finished since the initial lookup.
				if latest, found := c.options.Lookup(key); found && c.options.Policy.State(time.Since(latest.Loaded)) == Fresh {
					c.flights.Complete(f, latest.Value, nil)
				} else {
					leaders = append(leaders, f)
				}
			}
		}
	}
	if len(stale) > 0 {
		c.offer(stale)
	}
	// Complete owned loads before waiting on other flights. Overlapping
	// batches cannot create a circular wait.
	c.fill(ctx, leaders, c.load)
	for _, f := range waiting {
		value, err := f.Wait(ctx)
		if err != nil {
			return err
		}
		consume(f.Key(), value)
	}
	return ctx.Err()
}

func (c *SWR[K, V]) reject(flights []*Flight[K, V], err error) {
	var zero V
	for _, f := range flights {
		c.flights.Complete(f, zero, err)
	}
}

func (c *SWR[K, V]) offer(flights []*Flight[K, V]) {
	var rejected []*Flight[K, V]
	c.mu.Lock()
	for _, f := range flights {
		group := ""
		if c.options.RefreshGroup != nil {
			group = c.options.RefreshGroup(f.Key())
		}
		if c.stopped {
			rejected = append(rejected, f)
			continue
		}
		select {
		case c.refresh <- refreshTask[K, V]{flight: f, group: group}:
		default:
			rejected = append(rejected, f)
		}
	}
	c.mu.Unlock()
	for _, f := range rejected {
		c.observe(RefreshDropped)
		c.reject([]*Flight[K, V]{f}, ErrRefreshUnavailable)
	}
}

func (c *SWR[K, V]) fill(ctx context.Context, flights []*Flight[K, V], load func(context.Context, []K) (map[K]V, error)) {
	if len(flights) == 0 {
		return
	}
	keys := make([]K, len(flights))
	for i, f := range flights {
		keys[i] = f.Key()
	}
	data, err := load(ctx, keys)
	if err == nil {
		err = requireKeys(keys, data)
	}
	if err != nil {
		c.observe(LoadError)
		c.reject(flights, err)
		return
	}
	c.options.Store(keys, data, time.Now())
	for _, f := range flights {
		c.flights.Complete(f, data[f.Key()], nil)
	}
}

func requireKeys[K comparable, V any](keys []K, values map[K]V) error {
	for _, key := range keys {
		if _, ok := values[key]; !ok {
			return errors.New("cache loader omitted requested key")
		}
	}
	return nil
}

// Start starts the single-use background refresh service. Foreground loads
// remain independent of its lifetime.
func (c *SWR[K, V]) Start(ctx context.Context) error {
	if ctx == nil {
		return errors.New("cache: refresh context is required")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.started || c.stopped {
		return errors.New("cache: refresh service already started or stopped")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	runCtx, cancel := context.WithCancel(ctx)
	c.started = true
	c.cancel = cancel
	go c.runRefresh(runCtx)
	return nil
}

// Run adapts the managed service to context-driven callers.
func (c *SWR[K, V]) Run(ctx context.Context) {
	if err := c.Start(ctx); err != nil {
		return
	}
	<-c.done
}

// Close stops refresh admission, cancels and joins refresh workers and
// releases queued flights. It does not disable synchronous cache loads.
func (c *SWR[K, V]) Close() {
	c.mu.Lock()
	c.stopped = true
	cancel := c.cancel
	started := c.started
	if !started {
		c.started = true
	}
	c.mu.Unlock()
	if !started {
		c.drainRefresh(context.Canceled)
		close(c.done)
	} else if cancel != nil {
		cancel()
	}
	<-c.done
}

func (c *SWR[K, V]) runRefresh(ctx context.Context) {
	var workers sync.WaitGroup
	for i := 0; i < c.options.RefreshWorkers; i++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			c.refreshWorker(ctx)
		}()
	}
	<-ctx.Done()
	c.mu.Lock()
	c.stopped = true
	c.mu.Unlock()
	workers.Wait()
	c.drainRefresh(ctx.Err())
	close(c.done)
}

func (c *SWR[K, V]) drainRefresh(err error) {
	for {
		select {
		case task := <-c.refresh:
			c.reject([]*Flight[K, V]{task.flight}, err)
		default:
			return
		}
	}
}

func (c *SWR[K, V]) refreshWorker(ctx context.Context) {
	batch.RunGrouped(ctx, c.refresh, batch.Options{
		MaxSize: c.options.RefreshBatchSize,
		MaxWait: c.options.RefreshBatchWait,
	}, func(a, b refreshTask[K, V]) bool {
		return a.group == b.group
	}, func(tasks []refreshTask[K, V]) {
		flights := make([]*Flight[K, V], len(tasks))
		for i, task := range tasks {
			flights[i] = task.flight
		}
		c.fill(ctx, flights, c.refreshLoader.Execute)
	}, func(tasks []refreshTask[K, V]) {
		var zero V
		for _, task := range tasks {
			c.flights.Complete(task.flight, zero, ctx.Err())
		}
	})
}

// SWRStats is a read-only snapshot of the cache's execution counters.
type SWRStats struct {
	Fresh, Stale, Miss, RefreshDropped, RefreshSampledOut, LoadErrors int64
	// Loads counts actual authoritative batch callbacks, including errors.
	// Tier hits and resource admission failures do not count.
	Loads int64
}

func (c *SWR[K, V]) Stats() SWRStats {
	if c == nil {
		return SWRStats{}
	}
	return SWRStats{
		Fresh:             c.counts[HitFresh].Load(),
		Stale:             c.counts[HitStale].Load(),
		Miss:              c.counts[HitMiss].Load(),
		RefreshDropped:    c.counts[RefreshDropped].Load(),
		RefreshSampledOut: c.counts[RefreshSampledOut].Load(),
		LoadErrors:        c.counts[LoadError].Load(),
		Loads:             c.loads.Load(),
	}
}
