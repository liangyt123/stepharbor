// Package worker runs durable queue handlers with bounded workers and leases.
package worker

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/liangyt123/stepharbor/internal/ctxwait"
	"github.com/liangyt123/stepharbor/src/queue"
	"github.com/liangyt123/stepharbor/src/recovery"
	"github.com/liangyt123/stepharbor/src/scheduler"
	"github.com/liangyt123/stepharbor/src/tracing"
)

type Handler func(context.Context, queue.Job) (queue.Transition, error)

// Middleware wraps one durable handler invocation, including retries and
// callback resumes. It must not alter job identity or bypass persistence.
// A replay-safe fused sequence is one invocation, not one per logical step.
type Middleware func(Handler) Handler

type Observation struct {
	Kind     string
	Duration time.Duration
	Err      error
}

type Config struct {
	Store     queue.Store
	Resources *scheduler.Resources
	Notifier  queue.Notifier
	Outbox    *queue.OutboxConfig
	Kind      string
	Version   string
	Handler   Handler
	// Middleware wraps execution attempts in declaration order.
	Middleware []Middleware
	// LocalHandler creates a private sequential handler for one acknowledged
	// continuation window. It is never shared across claims or goroutines.
	LocalHandler func() Handler
	Concurrency  int
	// Performance is the normal tuning entry point. Omit it for Auto.
	Performance        PerformanceProfile
	Lease              time.Duration
	Timeout            time.Duration
	Poll               time.Duration // maximum idle polling delay
	Recovery           recovery.Policy
	Tracer             tracing.Tracer
	Propagator         tracing.Propagator
	OnError            func(error)
	Observe            func(Observation)
	ObservePersistence func(PersistenceBatch)

	// Scheduling overrides advanced claim and continuation policy.
	// Leave zero to derive settings from concurrency and runtime defaults.
	Scheduling SchedulingPolicy

	// Persistence contains advanced tuning; Performance remains the default entry.
	Persistence PersistencePolicy
}

// SchedulingPolicy contains advanced execution tuning, not business inputs.
type SchedulingPolicy struct {
	ClaimBatch    int
	PollMin       time.Duration
	MaxLocalSteps int
}

// PersistencePolicy groups advanced durable write execution overrides.
// The zero value delegates to the configured performance profile.
type PersistencePolicy struct {
	ApplyBatch          int           // explicit 1 disables batching
	ApplyDelay          time.Duration // defaults to 500 microseconds
	AdaptiveApply       bool
	DisableBatchAdvance bool
	DisableBatchEffects bool
	AdaptiveAdvance     bool
	PersistenceShards   int // defaults to one; maximum 16
}

type Worker struct {
	cfg             Config
	autoPersistence bool
}

// New creates a worker that claims and executes durable jobs.
// New creates a worker that claims and executes durable jobs.
func New(cfg Config) (*Worker, error) {
	if cfg.Store == nil || cfg.Kind == "" || cfg.Version == "" || cfg.Handler == nil {
		return nil, errors.New("worker: store, kind, version, and handler are required")
	}
	if status, ok := cfg.Store.(queue.OutboxStatus); ok && status.OutboxEnabled() && cfg.Outbox == nil {
		return nil, errors.New("worker: enabled store outbox requires an outbox config")
	}
	if cfg.Outbox != nil {
		if cfg.Notifier == nil {
			return nil, errors.New("worker: outbox requires a notifier")
		}
		if _, ok := cfg.Store.(queue.OutboxStore); !ok {
			return nil, errors.New("worker: store does not support outbox")
		}
		if status, ok := cfg.Store.(queue.OutboxStatus); ok && !status.OutboxEnabled() {
			return nil, errors.New("worker: store outbox is disabled")
		}
	}

	autoPersistence, err := normalizeWorkerConfig(&cfg)
	if err != nil {
		return nil, err
	}
	if err := configureHandlerMiddleware(&cfg); err != nil {
		return nil, err
	}
	return &Worker{cfg: cfg, autoPersistence: autoPersistence}, nil
}

func normalizeWorkerConfig(cfg *Config) (bool, error) {
	applyWorkerDefaults(cfg)
	if cfg.Scheduling.PollMin <= 0 || cfg.Scheduling.PollMin > cfg.Poll {
		return false, errors.New("worker: invalid polling limits")
	}
	autoPersistence, err := normalizePersistenceConfig(cfg)
	if err != nil {
		return false, err
	}
	cfg.Recovery = cfg.Recovery.Normalized()
	if err := validateWorkerLimits(*cfg); err != nil {
		return false, err
	}
	return autoPersistence, nil
}

func applyWorkerDefaults(cfg *Config) {
	if cfg.Concurrency == 0 {
		cfg.Concurrency = 1
	}
	if cfg.Scheduling.ClaimBatch == 0 {
		cfg.Scheduling.ClaimBatch = cfg.Concurrency
	}
	if cfg.Lease == 0 {
		cfg.Lease = 30 * time.Second
	}
	if cfg.Timeout == 0 {
		cfg.Timeout = 20 * time.Second
	}
	if cfg.Poll == 0 {
		cfg.Poll = 100 * time.Millisecond
	}
	if cfg.Scheduling.PollMin == 0 {
		cfg.Scheduling.PollMin = min(2*time.Millisecond, cfg.Poll)
	}
}

func normalizePersistenceConfig(cfg *Config) (bool, error) {
	autoPersistence := automaticPersistence(*cfg)
	if err := normalizePersistence(cfg); err != nil {
		return false, err
	}
	if cfg.Persistence.ApplyDelay == 0 {
		cfg.Persistence.ApplyDelay = 500 * time.Microsecond
	}
	if err := validateApplyBatch(*cfg); err != nil {
		return false, err
	}
	if cfg.Persistence.PersistenceShards == 0 {
		cfg.Persistence.PersistenceShards = 1
	}
	if err := validatePersistenceShards(*cfg); err != nil {
		return false, err
	}
	if cfg.Scheduling.MaxLocalSteps == 0 {
		cfg.Scheduling.MaxLocalSteps = 4
	}
	if cfg.Scheduling.MaxLocalSteps < 1 || cfg.Scheduling.MaxLocalSteps > 64 {
		return false, errors.New("worker: invalid local continuation limit")
	}
	return autoPersistence, nil
}

func validateApplyBatch(cfg Config) error {
	if cfg.Persistence.ApplyBatch < 1 || cfg.Persistence.ApplyBatch > cfg.Concurrency ||
		cfg.Persistence.ApplyDelay < 0 || cfg.Persistence.ApplyDelay > cfg.Lease/10 {
		return errors.New("worker: invalid apply batch limits")
	}
	return nil
}

func validatePersistenceShards(cfg Config) error {
	if cfg.Persistence.PersistenceShards < 1 || cfg.Persistence.PersistenceShards > 16 ||
		cfg.Persistence.PersistenceShards > cfg.Concurrency {
		return errors.New("worker: invalid persistence shards")
	}
	return nil
}

func validateWorkerLimits(cfg Config) error {
	if cfg.Concurrency < 1 || cfg.Concurrency > 1000 ||
		cfg.Scheduling.ClaimBatch < 1 || cfg.Scheduling.ClaimBatch > cfg.Concurrency ||
		cfg.Lease < 300*time.Millisecond || cfg.Lease > 24*time.Hour ||
		cfg.Timeout <= 0 || cfg.Poll <= 0 || cfg.Recovery.Validate() != nil {
		return errors.New("worker: invalid worker limits")
	}
	return nil
}

func configureHandlerMiddleware(cfg *Config) error {
	for _, middleware := range cfg.Middleware {
		if middleware == nil {
			return errors.New("worker: nil middleware")
		}
	}
	cfg.Middleware = append([]Middleware(nil), cfg.Middleware...)
	wrap := func(handler Handler) Handler {
		if handler == nil {
			return nil
		}
		for i := len(cfg.Middleware) - 1; i >= 0; i-- {
			handler = cfg.Middleware[i](handler)
			if handler == nil {
				return nil
			}
		}
		return handler
	}
	cfg.Handler = wrap(cfg.Handler)
	if cfg.Handler == nil {
		return errors.New("worker: middleware returned nil handler")
	}
	if local := cfg.LocalHandler; local != nil && len(cfg.Middleware) != 0 {
		cfg.LocalHandler = func() Handler { return wrap(local()) }
	}
	return nil
}

// RunOption configures the execution lifetime without changing worker policy.
type RunOption func(*runConfig)
type runConfig struct{ drain <-chan struct{} }

// WithDrain stops claiming new work when the signal closes, while allowing
// claimed jobs to reach their durable boundary with renewals still alive.
func WithDrain(drain <-chan struct{}) RunOption {
	return func(c *runConfig) { c.drain = drain }
}

// Run starts the worker and joins all claimed work. Context cancellation
// immediately stops execution; WithDrain instead stops admission first.
func (w *Worker) Run(ctx context.Context, options ...RunOption) {
	config := parseRunOptions(options)
	executionCtx, claimCtx, stopExecution, stopClaim := workerContexts(ctx, config.drain)
	defer stopExecution()
	defer stopClaim()

	var workers sync.WaitGroup
	w.startOutbox(executionCtx, &workers)
	applier := w.startApplyBatcher(executionCtx, &workers)
	leases := w.startLeaseManager(executionCtx, &workers)
	w.loop(claimCtx, executionCtx, config.drain, applier, leases)
	stopExecution()
	workers.Wait()
}

func parseRunOptions(options []RunOption) runConfig {
	var config runConfig
	for _, option := range options {
		if option == nil {
			panic("worker: nil run option")
		}
		option(&config)
	}
	return config
}

func workerContexts(ctx context.Context, drain <-chan struct{}) (context.Context, context.Context, context.CancelFunc, context.CancelFunc) {
	executionCtx := scheduler.WithScope(ctx, nil)
	executionCtx, stopExecution := context.WithCancel(executionCtx)
	claimCtx, stopClaim := context.WithCancel(executionCtx)
	if drain != nil {
		select {
		case <-drain:
			stopClaim()
		default:
			go func() {
				select {
				case <-drain:
					stopClaim()
				case <-claimCtx.Done():
				}
			}()
		}
	}
	return executionCtx, claimCtx, stopExecution, stopClaim
}

func (w *Worker) startOutbox(ctx context.Context, workers *sync.WaitGroup) {
	if w.cfg.Outbox == nil {
		return
	}
	workers.Add(1)
	go func() {
		defer workers.Done()
		store := w.cfg.Store.(queue.OutboxStore)
		if err := queue.RunOutbox(ctx, store, w.cfg.Notifier, *w.cfg.Outbox); err != nil && ctx.Err() == nil {
			w.report(fmt.Errorf("worker: outbox: %w", err))
		}
	}()
}

const opportunisticDirectCompletions = 2

func (w *Worker) startApplyBatcher(ctx context.Context, workers *sync.WaitGroup) *applyBatcher {
	store, ok := w.cfg.Store.(queue.BatchApplier)
	if !ok || (w.cfg.Persistence.ApplyBatch <= 1 && !w.autoPersistence) {
		return nil
	}
	size := w.cfg.Persistence.ApplyBatch
	opportunistic := false
	if w.autoPersistence {
		size = min(16, w.cfg.Concurrency)
		if local, ok := store.(interface{ OpportunisticBatchApply() bool }); ok {
			opportunistic = local.OpportunisticBatchApply()
			if opportunistic && (w.cfg.Concurrency <= opportunisticDirectCompletions ||
				w.cfg.Resources != nil && w.cfg.Resources.Stats().LiveLimit <= opportunisticDirectCompletions) {
				return nil
			}
		}
	}
	applier := newApplyBatcher(store, size, w.cfg.Persistence.ApplyDelay, w.cfg.Concurrency)
	if w.autoPersistence {
		// An adapter can amortize a shared transaction effect across jobs.
		// Use its preferred starting route until Auto measures both paths.
		if opportunistic {
			applier.opportunistic, applier.delay = true, 0
		} else {
			preference, ok := store.(interface{ PreferBatchApply() bool })
			applier.controller = newPersistenceController(ok && preference.PreferBatchApply())
		}
	}
	applier.shards = make([]*applyBatcher, w.cfg.Persistence.PersistenceShards)
	for i := range applier.shards {
		lane := applier
		if i > 0 {
			lane = newApplyBatcher(store, w.cfg.Persistence.ApplyBatch, w.cfg.Persistence.ApplyDelay, w.cfg.Concurrency)
		}
		lane.resources = w.cfg.Resources
		lane.adaptive = !applier.opportunistic && (w.cfg.Persistence.AdaptiveApply || w.autoPersistence)
		lane.observe = w.cfg.ObservePersistence
		applier.shards[i] = lane
		workers.Add(1)
		go func(lane *applyBatcher) {
			defer workers.Done()
			lane.run(ctx)
		}(lane)
	}
	return applier
}

func (w *Worker) startLeaseManager(ctx context.Context, workers *sync.WaitGroup) *leaseManager {
	leases := newLeaseManager(w.cfg.Store, w.cfg.Lease)
	workers.Add(1)
	go func() {
		defer workers.Done()
		leases.run(ctx)
	}()
	return leases
}

// loop maintains a rolling window of claimed jobs. Only the claim loop
// mutates inFlight; completions return capacity after releasing resources.
func (w *Worker) loop(ctx, executionCtx context.Context, drain <-chan struct{}, applier *applyBatcher, leases *leaseManager) {
	var active sync.WaitGroup
	defer active.Wait()
	finished := make(chan struct{}, w.cfg.Concurrency)
	inFlight := 0
	idleDelay := w.cfg.Scheduling.PollMin
	idle := false
	probe, _ := w.cfg.Store.(queue.ReadyProbe)
	readySignal := w.readySignal
	if source, ok := w.cfg.Store.(queue.RoutedReadySource); ok && w.cfg.Notifier == nil {
		var release func()
		readySignal, release = source.SubscribeReady(w.cfg.Kind, w.cfg.Version)
		defer release()
	}

	for ctx.Err() == nil {
		inFlight = drainFinished(finished, inFlight)
		select {
		case <-drain:
			return
		default:
		}
		if inFlight == w.cfg.Concurrency {
			select {
			case <-ctx.Done():
				return
			case <-finished:
				inFlight--
			}
			continue
		}

		ready := readySignal()
		limit := min(w.cfg.Scheduling.ClaimBatch, w.cfg.Concurrency-inFlight)
		jobs, err := w.claimJobs(ctx, idle, ready, limit, probe)
		if err != nil {
			if !w.handleClaimError(ctx, err) {
				return
			}
			continue
		}
		if len(jobs) == 0 {
			idle = true
			var keepGoing bool
			keepGoing, idle, idleDelay, inFlight = w.waitIdle(ctx, ready, finished, idleDelay, inFlight)
			if !keepGoing {
				return
			}
			continue
		}

		idle = false
		idleDelay = w.cfg.Scheduling.PollMin
		inFlight = w.dispatchJobs(executionCtx, jobs, applier, leases, &active, finished, inFlight)
	}
}

func drainFinished(finished <-chan struct{}, inFlight int) int {
	for inFlight > 0 {
		select {
		case <-finished:
			inFlight--
		default:
			return inFlight
		}
	}
	return inFlight
}

func (w *Worker) readySignal() <-chan struct{} {
	if w.cfg.Notifier != nil {
		return nil
	}
	if source, ok := w.cfg.Store.(queue.ReadySource); ok {
		return source.ReadySignal()
	}
	return nil
}

func (w *Worker) claimJobs(ctx context.Context, idle bool, ready <-chan struct{}, limit int, probe queue.ReadyProbe) ([]queue.Job, error) {
	claim := func(capacity int) ([]queue.Job, error) {
		if idle && probe != nil && w.cfg.Notifier == nil {
			select {
			case <-ready: // a local notification bypasses the probe
			default:
				ok, err := probe.HasReady(ctx, w.cfg.Kind, w.cfg.Version)
				if err != nil || !ok {
					return nil, err
				}
			}
		}
		return w.cfg.Store.Claim(ctx, w.cfg.Kind, w.cfg.Version, capacity, w.cfg.Lease)
	}
	if w.cfg.Resources == nil {
		return claim(limit)
	}
	return scheduler.ClaimReserved(ctx, w.cfg.Resources, limit, func(capacity func() int) ([]queue.Job, error) {
		var claimed []queue.Job
		err := w.cfg.Resources.Database(ctx, func() error {
			var claimErr error
			claimed, claimErr = claim(capacity())
			return claimErr
		})
		return claimed, err
	})
}

func (w *Worker) handleClaimError(ctx context.Context, err error) bool {
	if ctx.Err() != nil {
		return false
	}
	if !errors.Is(err, queue.ErrNoJobs) {
		w.report(fmt.Errorf("worker: claim: %w", err))
	}
	return ctxwait.Wait(ctx, w.cfg.Poll)
}

func (w *Worker) waitIdle(ctx context.Context, ready <-chan struct{}, finished <-chan struct{}, idleDelay time.Duration, inFlight int) (bool, bool, time.Duration, int) {
	if w.cfg.Notifier != nil {
		if err := w.cfg.Notifier.Wait(ctx, w.cfg.Kind, w.cfg.Version, idleDelay); err != nil && ctx.Err() == nil {
			w.report(fmt.Errorf("worker: wait for notification: %w", err))
			if !ctxwait.Wait(ctx, idleDelay) {
				return false, true, idleDelay, inFlight
			}
		}
		return true, true, nextPollDelay(idleDelay, w.cfg.Poll), inFlight
	}

	timer := time.NewTimer(idleDelay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false, true, idleDelay, inFlight
	case <-ready:
		return true, false, w.cfg.Scheduling.PollMin, inFlight
	case <-finished:
		return true, false, w.cfg.Scheduling.PollMin, inFlight - 1
	case <-timer.C:
		return true, true, nextPollDelay(idleDelay, w.cfg.Poll), inFlight
	}
}

func (w *Worker) dispatchJobs(executionCtx context.Context, jobs []queue.Job, applier *applyBatcher, leases *leaseManager, active *sync.WaitGroup, finished chan<- struct{}, inFlight int) int {
	for _, job := range jobs {
		inFlight++
		active.Add(1)
		go func(job queue.Job) {
			defer active.Done()
			defer func() { finished <- struct{}{} }()
			if w.cfg.Resources != nil {
				started := w.cfg.Resources.RunReserved(executionCtx, func(scoped context.Context) {
					w.processManaged(scoped, job, applier, leases)
				})
				if !started {
					w.releaseUnstarted(executionCtx, job)
				}
			} else {
				w.processManaged(executionCtx, job, applier, leases)
			}
		}(job)
	}
	return inFlight
}

func (w *Worker) process(ctx context.Context, job queue.Job, applier *applyBatcher) {
	w.processManaged(ctx, job, applier, nil)
}

func (w *Worker) processManaged(ctx context.Context, job queue.Job, applier *applyBatcher, leases *leaseManager) {
	store, ok := w.cfg.Store.(queue.ContinuationStore)
	if !ok || w.cfg.Outbox != nil || !store.SupportsContinuation() {
		store = nil
	}
	handler := w.cfg.Handler
	if store != nil && w.cfg.Scheduling.MaxLocalSteps > 1 && w.cfg.LocalHandler != nil {
		if local := w.cfg.LocalHandler(); local != nil {
			handler = local
		}
	}
	for step := 1; ; step++ {
		if ctx.Err() != nil {
			// The initial claim or acknowledged continuation has not
			// entered its next handler. No persistence is in flight for
			// this fence.
			w.releaseUnstarted(ctx, job)
			return
		}
		if step > 1 && !time.Now().Before(job.LeaseUntil) {
			return
		}
		var advance queue.ContinuationStore
		if step < w.cfg.Scheduling.MaxLocalSteps {
			advance = store
		}
		next := w.processStep(ctx, job, applier, advance, leases, handler)
		if next == nil {
			return
		}
		job = *next
	}
}

func (w *Worker) releaseUnstarted(ctx context.Context, job queue.Job) {
	store, ok := w.cfg.Store.(queue.LeaseReleaser)
	if !ok || job.Fence == 0 {
		return
	}
	cleanup, cancel := context.WithTimeout(scheduler.WithScope(context.WithoutCancel(ctx), nil), time.Second)
	defer cancel()
	err := w.cfg.Resources.Database(cleanup, func() error {
		return store.ReleaseUnstarted(cleanup, job)
	})
	if err != nil && !errors.Is(err, queue.ErrLeaseLost) {
		w.report(fmt.Errorf("worker: release unstarted job %s: %w", job.ID, err))
	}
}

func (w *Worker) acceptsKind(kind string) bool {
	if prefix, wildcard := strings.CutSuffix(w.cfg.Kind, ".*"); wildcard {
		return strings.HasPrefix(kind, prefix+".")
	}
	return w.cfg.Kind == kind
}

func (w *Worker) processStep(ctx context.Context, job queue.Job, applier *applyBatcher, advance queue.ContinuationStore, leases *leaseManager, handler Handler) (next *queue.Job) {
	// The lease must survive handler completion and queueing for persistence.
	// Handler and persistence each have bounded deadlines; renewal failure
	// cancels both through their common lease context.
	leaseCtx, cancelLease := context.WithCancel(ctx)
	defer cancelLease()
	jobCtx, cancelHandler := context.WithTimeout(leaseCtx, w.cfg.Timeout)
	defer cancelHandler()
	if w.cfg.Propagator != nil {
		jobCtx = w.cfg.Propagator.Extract(jobCtx, tracing.Carrier{TraceParent: job.TraceParent, TraceState: job.TraceState})
	}
	jobCtx, endSpan := tracing.Start(jobCtx, w.cfg.Tracer, "workflow/"+job.Kind)
	finishRenewal := w.startRenewal(leaseCtx, cancelLease, job, leases)

	persisted := false
	defer func() {
		err := finishRenewal()
		cancelLease()
		if err != nil && !persisted && ctx.Err() == nil {
			w.report(fmt.Errorf("worker: renew job %s: %w", job.ID, err))
		}
	}()

	started := time.Now()
	transition, runErr := handler(jobCtx, job)
	if runErr == nil {
		runErr = jobCtx.Err()
	}
	endSpan(runErr)
	cancelHandler()
	if leaseCtx.Err() != nil {
		return
	}
	if runErr == nil {
		runErr = transition.Validate()
	}
	if w.cfg.Observe != nil {
		w.cfg.Observe(Observation{Kind: job.Kind, Duration: time.Since(started), Err: runErr})
	}

	persistCtx, cancelPersist := context.WithTimeout(leaseCtx, w.cfg.Timeout)
	defer cancelPersist()
	route, release := w.selectPersistenceRoute(transition, runErr, advance, applier)
	defer release()

	var terminalFailure bool
	var err error
	next, persisted, terminalFailure, err = w.persistTransition(
		ctx, persistCtx, job, transition, runErr, advance, applier, route,
	)
	if err != nil && !persisted && ctx.Err() == nil {
		w.report(fmt.Errorf("worker: persist job %s: %w", job.ID, err))
	}
	if terminalFailure {
		w.report(fmt.Errorf("worker: job %s (%s@%s) failed after attempt %d: %w", job.ID, job.Kind, job.Version, job.Attempt, runErr))
	}
	return next
}

func (w *Worker) startRenewal(leaseCtx context.Context, cancelLease context.CancelFunc, job queue.Job, leases *leaseManager) func() error {
	if leases != nil {
		return leases.register(leaseCtx, cancelLease, job)
	}
	// Direct execution in tests retains the standalone renewal path.
	renewStop := make(chan struct{})
	renewDone := make(chan error, 1)
	go w.renew(leaseCtx, cancelLease, job, renewStop, renewDone)
	return func() error {
		close(renewStop)
		cancelLease()
		return <-renewDone
	}
}

type persistenceMode uint8

const (
	persistImmediately persistenceMode = iota
	persistInBatch
	persistAdvanceBatch
)

type persistenceRoute struct {
	willAdvance bool
	mode        persistenceMode
	ticket      persistenceTicket
}

func (w *Worker) selectPersistenceRoute(transition queue.Transition, runErr error, advance queue.ContinuationStore, applier *applyBatcher) (persistenceRoute, func()) {
	route := persistenceRoute{willAdvance: w.willAdvance(runErr, transition, advance)}
	if applier != nil && applier.opportunistic {
		if runErr == nil && transition.Complete && transition.Effect == nil {
			// Two writers can proceed without a dispatcher hop. Additional
			// arrivals share the dispatcher, which drains without a timer.
			if applier.pending.Add(1) > opportunisticDirectCompletions {
				route.mode = persistInBatch
			}
			return route, func() { applier.pending.Add(-1) }
		}
		return route, func() {}
	}
	isolated, release := w.beginAdaptiveAdvance(runErr, applier)
	supportsBatchAdvance := w.setFixedBatchRoute(&route, transition, runErr, applier, isolated)
	w.setAutomaticBatchRoute(&route, transition, runErr, applier, supportsBatchAdvance)
	return route, release
}

func (w *Worker) willAdvance(runErr error, transition queue.Transition, advance queue.ContinuationStore) bool {
	return runErr == nil && advance != nil && transition.Next != "" && w.acceptsKind(transition.Next)
}

func (w *Worker) beginAdaptiveAdvance(runErr error, applier *applyBatcher) (bool, func()) {
	if applier == nil || runErr != nil || !w.cfg.Persistence.AdaptiveAdvance {
		return false, func() {}
	}
	isolated := applier.pending.Add(1) == 1
	return isolated, func() { applier.pending.Add(-1) }
}

func (w *Worker) setFixedBatchRoute(route *persistenceRoute, transition queue.Transition, runErr error, applier *applyBatcher, isolated bool) bool {
	if applier == nil {
		return false
	}
	canBatch := transition.Spawn == nil &&
		(transition.Effect == nil || (transition.BatchEffect && !w.cfg.Persistence.DisableBatchEffects))
	_, supportsBatchAdvance := w.cfg.Store.(queue.BatchAdvancer)
	if route.willAdvance && canBatch && supportsBatchAdvance &&
		!w.cfg.Persistence.DisableBatchAdvance && !(isolated && transition.Effect == nil) {
		route.mode = persistAdvanceBatch
	} else if runErr == nil && !route.willAdvance && canBatch {
		route.mode = persistInBatch
	}
	return supportsBatchAdvance
}

func (w *Worker) setAutomaticBatchRoute(route *persistenceRoute, transition queue.Transition, runErr error, applier *applyBatcher, supportsBatchAdvance bool) {
	if applier == nil || applier.controller == nil || runErr != nil {
		return
	}
	// Auto explores only effect-free, non-Wait transitions. Explicit
	// effects and waits retain isolated transaction semantics.
	route.mode = persistImmediately
	if transition.Spawn != nil || transition.Effect != nil || transition.Wait != nil {
		return
	}
	if route.willAdvance && !supportsBatchAdvance {
		return
	}
	route.ticket = applier.controller.admit(route.willAdvance, time.Now())
	if route.ticket.batch() {
		route.mode = persistInBatch
		if route.willAdvance {
			route.mode = persistAdvanceBatch
		}
	}
}

func (w *Worker) persistTransition(ctx, persistCtx context.Context, job queue.Job, transition queue.Transition, runErr error, advance queue.ContinuationStore, applier *applyBatcher, route persistenceRoute) (next *queue.Job, persisted, terminalFailure bool, err error) {
	commit := func() error {
		if route.mode == persistAdvanceBatch {
			leased, commitErr := applier.submitAdvance(persistCtx, queue.ApplyItem{Job: job, Transition: transition}, w.cfg.Lease)
			if commitErr == nil {
				next = &leased
			}
			return commitErr
		}
		if route.mode == persistInBatch {
			// Only the batch dispatcher acquires a database permit.
			return applier.submit(persistCtx, queue.ApplyItem{Job: job, Transition: transition})
		}
		var failed bool
		next, failed, err = w.persistDirect(persistCtx, job, transition, runErr, advance, route.willAdvance)
		terminalFailure = failed
		return err
	}
	if park := scheduler.Wait(ctx, scheduler.PhaseDatabase); park != nil {
		err = park(commit)
	} else {
		err = commit()
	}
	persisted = err == nil
	route.ticket.finish(time.Now(), persisted, ctx.Err() != nil)
	return next, persisted, terminalFailure, err
}

func (w *Worker) persistDirect(ctx context.Context, job queue.Job, transition queue.Transition, runErr error, advance queue.ContinuationStore, willAdvance bool) (*queue.Job, bool, error) {
	var next *queue.Job
	terminalFailure := false
	err := w.cfg.Resources.Database(ctx, func() error {
		if w.cfg.ObservePersistence != nil && runErr == nil {
			started := time.Now()
			defer func() {
				w.cfg.ObservePersistence(PersistenceBatch{Advance: willAdvance, Direct: true, Size: 1, Capacity: 1, Duration: time.Since(started)})
			}()
		}
		if runErr != nil {
			decision := w.cfg.Recovery.Decide(job.Attempt, runErr, time.Now())
			if decision.Fail {
				err := w.cfg.Store.Fail(ctx, job, runErr)
				terminalFailure = err == nil
				return err
			}
			return w.cfg.Store.Retry(ctx, job, decision.RetryAt, runErr)
		}
		if willAdvance {
			leased, err := advance.Advance(ctx, job, transition, w.cfg.Lease)
			if err == nil {
				next = &leased
			}
			return err
		}
		return w.cfg.Store.Apply(ctx, job, transition)
	})
	return next, terminalFailure, err
}

func (w *Worker) renew(ctx context.Context, cancelJob context.CancelFunc, job queue.Job, stop <-chan struct{}, done chan<- error) {
	interval := w.cfg.Lease / 3
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-stop:
			done <- nil
			return
		case <-ctx.Done():
			done <- nil
			return
		case <-ticker.C:
			renewCtx, cancel := context.WithTimeout(ctx, interval)
			err := w.cfg.Store.Renew(renewCtx, job, w.cfg.Lease)
			cancel()
			if err != nil {
				cancelJob()
				done <- err
				return
			}
		}
	}
}

func (w *Worker) report(err error) {
	if w.cfg.OnError != nil {
		w.cfg.OnError(err)
	}
}

// nextPollDelay backs off empty claims without overflow and resets on work.
func nextPollDelay(current, maximum time.Duration) time.Duration {
	if current >= maximum-current {
		return maximum
	}
	return current * 2
}
