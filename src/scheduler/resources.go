package scheduler

import (
	"context"
	"errors"
	"sync/atomic"
	"time"
)

const MaxNetworkSlots = 1024
const MaxLiveSlots = 4096
const MaxDatabaseSlots = 16

// Phase identifies the work currently performed while owning a CPU permit.
type Phase string

const (
	PhaseCPUWait  Phase = "cpu_wait"
	PhaseCompute  Phase = "compute"
	PhaseDatabase Phase = "database"
	PhaseBatch    Phase = "batch"
	PhaseModel    Phase = "model"
	PhaseOther    Phase = "other"
)

var resourcePhases = [...]Phase{PhaseCPUWait, PhaseCompute, PhaseDatabase, PhaseBatch, PhaseModel, PhaseOther}

// ResourceConfig sets bounded CPU, network, database, and live-job capacity.
type ResourceConfig struct {
	CPUSlots      int
	NetworkSlots  int
	DatabaseSlots int
	LiveSlots     int
	ShardedCPU    bool
	ComputeOnly   bool
}

type phaseCounters struct {
	current atomic.Int64
	timeUS  atomic.Int64
}

// ResourceStats is a consistent-enough point-in-time snapshot for diagnostics.
type ResourceStats struct {
	NetworkLimit, NetworkUsed                  int
	NetworkPeak, NetworkCalls                  int64
	NetworkWait, NetworkTime                   time.Duration
	LiveLimit, LiveUsed                        int
	CPULimit, CPUUsed                          int
	CPUSharded                                 bool
	CPUWait                                    time.Duration
	FreshCPUWait, ResumeCPUWait                time.Duration
	FreshCPUAcquires, ResumeCPUAcquires        int64
	DatabaseLimit, DatabaseUsed, DatabaseCalls int
	DatabaseWait, DatabaseTime                 time.Duration
	Phases                                     []PhaseStats
}

// PhaseStats reports how many live jobs are in a resource phase and their
// accumulated residence time.
type PhaseStats struct {
	Phase   Phase
	Current int64
	Time    time.Duration
}

// Resources coordinates bounded permits. A job keeps its live permit while
// Scope temporarily parks its CPU permit around database, network, or batch IO.
type Resources struct {
	cpu, network, live, database                  chan struct{}
	cpuShards                                     *ShardedCPU
	networkWaitUS, networkTimeUS                  atomic.Int64
	networkCalls, inFlight, peakInflight          atomic.Int64
	cpuWaitUS, freshWaitUS, resumeWaitUS          atomic.Int64
	freshAcquires, resumeAcquires                 atomic.Int64
	databaseCalls, databaseWaitUS, databaseTimeUS atomic.Int64
	phases                                        [len(resourcePhases)]phaseCounters
	sharded                                       bool
	computeOnly                                   bool
}

// Validate checks explicit resource limits without silently clamping them.
// Zero means use the existing defaults.
func (cfg ResourceConfig) Validate() error {
	if cfg.CPUSlots < 0 || cfg.NetworkSlots < 0 || cfg.NetworkSlots > MaxNetworkSlots ||
		cfg.DatabaseSlots < 0 || cfg.DatabaseSlots > MaxDatabaseSlots ||
		cfg.LiveSlots < 0 || cfg.LiveSlots > MaxLiveSlots {
		return errors.New("scheduler: invalid resource limits")
	}
	return nil
}

// Normalized applies the coordinator's default and safety limits.
func (cfg ResourceConfig) Normalized() ResourceConfig {
	if cfg.CPUSlots < 1 {
		cfg.CPUSlots = 1
	}
	if cfg.NetworkSlots < 1 {
		cfg.NetworkSlots = 1
	}
	if cfg.NetworkSlots > MaxNetworkSlots {
		cfg.NetworkSlots = MaxNetworkSlots
	}
	if cfg.DatabaseSlots < 1 {
		cfg.DatabaseSlots = 1
	}
	if cfg.DatabaseSlots > MaxDatabaseSlots {
		cfg.DatabaseSlots = MaxDatabaseSlots
	}
	if cfg.LiveSlots <= 0 {
		cfg.LiveSlots = cfg.CPUSlots + cfg.NetworkSlots
	}
	if cfg.LiveSlots > MaxLiveSlots {
		cfg.LiveSlots = MaxLiveSlots
	}
	return cfg
}

// NewResources applies bounded defaults and creates the resource coordinator.
func NewResources(cfg ResourceConfig) *Resources {
	cfg = cfg.Normalized()
	r := &Resources{
		cpu:         make(chan struct{}, cfg.CPUSlots),
		network:     make(chan struct{}, cfg.NetworkSlots),
		live:        make(chan struct{}, cfg.LiveSlots),
		database:    make(chan struct{}, cfg.DatabaseSlots),
		sharded:     cfg.ShardedCPU,
		computeOnly: cfg.ComputeOnly,
	}
	for range cfg.LiveSlots {
		r.live <- struct{}{}
	}
	if cfg.ShardedCPU {
		r.cpuShards = NewShardedCPU(cfg.CPUSlots)
	}
	return r
}

func acquirePermit(ctx context.Context, sem chan struct{}) bool {
	if ctx.Err() != nil {
		return false
	}
	if ctx.Done() == nil {
		sem <- struct{}{}
		return true
	}
	select {
	case <-ctx.Done():
		return false
	case sem <- struct{}{}:
		if ctx.Err() != nil {
			<-sem
			return false
		}
		return true
	}
}

// Reserve obtains one live-job permit, blocking until available or canceled.
func (r *Resources) Reserve(ctx context.Context) bool {
	if ctx.Err() != nil {
		return false
	}
	if ctx.Done() == nil {
		<-r.live
		return true
	}
	select {
	case <-ctx.Done():
		return false
	case <-r.live:
		if ctx.Err() != nil {
			r.Release()
			return false
		}
		return true
	}
}

// TryReserve obtains a live-job permit without waiting.
func (r *Resources) TryReserve() bool {
	select {
	case <-r.live:
		return true
	default:
		return false
	}
}

// LivePermits allows selecting on live capacity alongside other events.
// Receiving a value reserves a permit. The caller must consume it with
// RunReserved or return it through Release, including after cancellation.
func (r *Resources) LivePermits() <-chan struct{} { return r.live }

// Release returns one live-job permit.
func (r *Resources) Release() { r.live <- struct{}{} }

// ClaimReserved reserves capacity before fetching work. The callback can
// expand its budget lazily, without acquiring permits for a single recovery.
// The caller receives one live permit per returned item and must consume it
// with RunReserved or Release. Errors and unused capacity return all permits.
func ClaimReserved[T any](ctx context.Context, r *Resources, limit int, claim func(func() int) ([]T, error)) (items []T, err error) {
	if !r.Reserve(ctx) {
		return nil, ctx.Err()
	}
	held := 1
	transferred := 0
	defer func() {
		for held > transferred {
			r.Release()
			held--
		}
	}()
	expand := func() int {
		for held < limit && ctx.Err() == nil && r.TryReserve() {
			held++
		}
		return held
	}
	items, err = claim(expand)
	if err != nil {
		return nil, err
	}
	if len(items) > held {
		return nil, errors.New("scheduler: claim exceeded reserved capacity")
	}
	transferred = len(items)
	return items, nil
}

// RunReserved consumes one previously reserved live permit, even if CPU
// acquisition is canceled. The callback receives the execution scope.
// The result reports whether the callback was entered.
func (r *Resources) RunReserved(ctx context.Context, run func(context.Context)) bool {
	defer r.Release()
	if r.computeOnly {
		if ctx.Err() != nil {
			return false
		}
		run(ctx)
		return true
	}
	scope, ok := r.Enter(ctx)
	if !ok {
		return false
	}
	defer scope.Leave()
	run(WithScope(ctx, scope))
	return true
}

// Compute limits only explicit CPU work in compute-only mode. Legacy
// callers already hold a CPU permit for the full execution scope.
func (r *Resources) Compute(ctx context.Context, fn func()) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if r == nil || !r.computeOnly {
		fn()
		return nil
	}
	scope, ok := r.Enter(ctx)
	if !ok {
		return ctx.Err()
	}
	defer scope.Leave()
	fn()
	return nil
}

// Enter obtains a CPU permit and begins accounting the compute phase.
func (r *Resources) Enter(ctx context.Context) (*Scope, bool) {
	started := time.Now()
	phase := r.phase(PhaseCPUWait)
	phase.current.Add(1)
	shard, ok := r.acquireCPU(ctx, false)
	phase.timeUS.Add(time.Since(started).Microseconds())
	phase.current.Add(-1)
	if !ok {
		return nil, false
	}
	r.phase(PhaseCompute).current.Add(1)
	scope := &Scope{resources: r, phase: PhaseCompute, since: time.Now(), shard: shard, lifetime: ctx}
	scope.owned.Store(true)
	return scope, true
}

// ScopeFrom returns the current resource scope, if one was attached to ctx.
func ScopeFrom(ctx context.Context) *Scope {
	scope, _ := ctx.Value(scopeKey{}).(*Scope)
	return scope
}

// WithScope attaches scope to ctx for code that shares a job's resource budget.
func WithScope(ctx context.Context, scope *Scope) context.Context {
	return context.WithValue(ctx, scopeKey{}, scope)
}

type scopeKey struct{}

// ErrScopeState indicates a nested Park or use after Leave.
var ErrScopeState = errors.New("scheduler: scope does not own a CPU permit")

// Park temporarily releases the CPU permit while fn performs blocking IO.
// The permit is reacquired before Park returns, even if fn fails or panics,
// unless the execution lifetime has ended. In that case the scope is closed.
// The caller must stop executing work when the lifetime is canceled.
func (s *Scope) Park(phase Phase, fn func() error) (err error) {
	if !s.owned.CompareAndSwap(true, false) {
		return ErrScopeState
	}
	s.switchPhase(phase)
	s.resources.releaseCPU(s.shard)
	defer func() {
		s.switchPhase(PhaseCPUWait)
		shard, ok := s.resources.acquireCPU(s.lifetime, true)
		if !ok {
			s.finishPhase()
			if err == nil {
				err = s.lifetime.Err()
			}
			return
		}
		s.shard = shard
		s.switchPhase(PhaseCompute)
		s.owned.Store(true)
	}()
	if err := s.lifetime.Err(); err != nil {
		return err
	}
	return fn()
}

// Database acquires the bounded database lane for an actual storage call.
// It does not park CPU: callers owning a scope must use Scope.Database or
// park before invoking it. A batch collector must not hold a permit while
// waiting for submissions.
func (r *Resources) Database(ctx context.Context, fn func() error) error {
	if r == nil {
		return fn()
	}
	started := time.Now()
	if !acquirePermit(ctx, r.database) {
		return ctx.Err()
	}
	r.databaseWaitUS.Add(time.Since(started).Microseconds())
	defer func() { <-r.database }()
	if err := ctx.Err(); err != nil {
		return err
	}
	r.databaseCalls.Add(1)
	started = time.Now()
	defer func() { r.databaseTimeUS.Add(time.Since(started).Microseconds()) }()
	return fn()
}

// Database acquires the bounded database lane while the CPU permit is parked.
func (s *Scope) Database(ctx context.Context, fn func() error) error {
	return s.Park(PhaseDatabase, func() error { return s.resources.Database(ctx, fn) })
}

// Network acquires the global network lane and records wait and service time.
func (r *Resources) Network(ctx context.Context, fn func() error) error {
	started := time.Now()
	if !acquirePermit(ctx, r.network) {
		return ctx.Err()
	}
	r.networkWaitUS.Add(time.Since(started).Microseconds())
	current := r.inFlight.Add(1)
	for peak := r.peakInflight.Load(); current > peak; peak = r.peakInflight.Load() {
		if r.peakInflight.CompareAndSwap(peak, current) {
			break
		}
	}
	r.networkCalls.Add(1)
	started = time.Now()
	defer func() {
		r.networkTimeUS.Add(time.Since(started).Microseconds())
		r.inFlight.Add(-1)
		<-r.network
	}()
	return fn()
}

// Network parks the job CPU permit while performing one bounded network call.
func (s *Scope) Network(ctx context.Context, fn func() error) error {
	return s.Park(PhaseModel, func() error { return s.resources.Network(ctx, fn) })
}

// NetworkStage composes optional keyed model lanes with the global network lane.
func (r *Resources) NetworkStage(ctx context.Context, lanes *Lanes[string], stage string, fn func() error) error {
	call := func() error { return r.Network(ctx, fn) }
	if lanes != nil && stage != "" {
		call = func() error { return lanes.Do(ctx, stage, func() error { return r.Network(ctx, fn) }) }
	}
	if scope := ScopeFrom(ctx); scope != nil {
		return scope.Park(PhaseModel, call)
	}
	return call()
}

// Wait returns a batch-wait callback that parks CPU while a submitter waits.
// It returns nil when ctx has no job resource scope.
func Wait(ctx context.Context, phase Phase) func(func() error) error {
	scope := ScopeFrom(ctx)
	if scope == nil {
		return nil
	}
	return func(fn func() error) error { return scope.Park(phase, fn) }
}

// Stats returns resource counters for metrics and diagnostics.
func (r *Resources) Stats() ResourceStats {
	stats := ResourceStats{
		NetworkLimit: cap(r.network), NetworkUsed: int(r.inFlight.Load()),
		NetworkPeak: r.peakInflight.Load(), NetworkCalls: r.networkCalls.Load(),
		NetworkWait: time.Duration(r.networkWaitUS.Load()) * time.Microsecond,
		NetworkTime: time.Duration(r.networkTimeUS.Load()) * time.Microsecond,
		LiveLimit:   cap(r.live), LiveUsed: cap(r.live) - len(r.live), CPULimit: cap(r.cpu),
		CPUSharded: r.sharded, CPUWait: time.Duration(r.cpuWaitUS.Load()) * time.Microsecond,
		FreshCPUWait:     time.Duration(r.freshWaitUS.Load()) * time.Microsecond,
		ResumeCPUWait:    time.Duration(r.resumeWaitUS.Load()) * time.Microsecond,
		FreshCPUAcquires: r.freshAcquires.Load(), ResumeCPUAcquires: r.resumeAcquires.Load(),
		DatabaseLimit: cap(r.database), DatabaseUsed: len(r.database), DatabaseCalls: int(r.databaseCalls.Load()),
		DatabaseWait: time.Duration(r.databaseWaitUS.Load()) * time.Microsecond,
		DatabaseTime: time.Duration(r.databaseTimeUS.Load()) * time.Microsecond,
		Phases:       make([]PhaseStats, 0, len(resourcePhases)),
	}
	stats.CPUUsed = len(r.cpu)
	if r.cpuShards != nil {
		stats.CPUUsed = r.cpuShards.Used()
	}
	for i, phase := range resourcePhases {
		stats.Phases = append(stats.Phases, PhaseStats{Phase: phase,
			Current: r.phases[i].current.Load(), Time: time.Duration(r.phases[i].timeUS.Load()) * time.Microsecond})
	}
	return stats
}

// NetworkSlots reports the configured global network concurrency limit.
func (r *Resources) NetworkSlots() int { return cap(r.network) }

func (r *Resources) phase(phase Phase) *phaseCounters {
	switch phase {
	case PhaseCPUWait:
		return &r.phases[0]
	case PhaseCompute:
		return &r.phases[1]
	case PhaseDatabase:
		return &r.phases[2]
	case PhaseBatch:
		return &r.phases[3]
	case PhaseModel:
		return &r.phases[4]
	default:
		return &r.phases[5]
	}
}

func (r *Resources) acquireCPU(ctx context.Context, resume bool) (int, bool) {
	started := time.Now()
	shard := -1
	var ok bool
	if r.cpuShards != nil {
		shard, ok = r.cpuShards.Acquire(ctx)
	} else {
		ok = acquirePermit(ctx, r.cpu)
	}
	if ok {
		elapsed := time.Since(started).Microseconds()
		r.cpuWaitUS.Add(elapsed)
		if resume {
			r.resumeWaitUS.Add(elapsed)
			r.resumeAcquires.Add(1)
		} else {
			r.freshWaitUS.Add(elapsed)
			r.freshAcquires.Add(1)
		}
	}
	return shard, ok
}

func (r *Resources) releaseCPU(shard int) {
	if r.cpuShards != nil {
		r.cpuShards.Release(shard)
	} else {
		<-r.cpu
	}
}

func (s *Scope) switchPhase(phase Phase) {
	s.resources.phase(s.phase).timeUS.Add(time.Since(s.since).Microseconds())
	s.resources.phase(s.phase).current.Add(-1)
	s.phase, s.since = phase, time.Now()
	s.resources.phase(phase).current.Add(1)
}

func (s *Scope) finishPhase() {
	s.resources.phase(s.phase).timeUS.Add(time.Since(s.since).Microseconds())
	s.resources.phase(s.phase).current.Add(-1)
}

// Leave records the final phase and returns the scope's CPU permit.
func (s *Scope) Leave() {
	if !s.owned.CompareAndSwap(true, false) {
		return
	}
	s.finishPhase()
	s.resources.releaseCPU(s.shard)
}

// Scope owns one CPU permit for a live job and may temporarily park it.
// A scope belongs to one execution goroutine; do not share it or call Leave
// from inside a parked callback. Nested Park is rejected.
type Scope struct {
	resources *Resources
	phase     Phase
	since     time.Time
	shard     int
	owned     atomic.Bool
	lifetime  context.Context
}
