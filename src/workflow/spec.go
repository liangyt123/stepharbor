// Package workflow declares and validates typed, durable workflow graphs.
package workflow

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"html/template"
	"maps"
	"strings"
	"time"

	"github.com/liangyt123/stepharbor/src/codec"
	"github.com/liangyt123/stepharbor/src/operation"
	"github.com/liangyt123/stepharbor/src/queue"
	"github.com/liangyt123/stepharbor/src/tracing"
)

type StepContext struct {
	JobID, Subject string
	Attempt        int
	Generation     uint64
	ReplayCount    int
	WaitKey        string
	WaitDeadline   time.Time
	Event          []byte
	HasEvent       bool
	TimedOut       bool
}

type Outcome[S any] struct {
	Spawn *queue.Spawn
	State S
	// KeepState declares State is unchanged from this step's input, including
	// nested maps, slices and pointers. It permits checkpoint reuse only when
	// all fused steps also preserve state. Do not set it after mutation.
	KeepState     bool
	Next          string
	Complete      bool
	Wait          *queue.Wait
	Effect        func(queue.Transaction) error
	BatchEffect   bool
	GroupedEffect *queue.GroupedEffect
}

// OutcomeOption carries execution policy independently of the state type.
// Options are applied in declaration order; the last effect wins.
type OutcomeOption struct {
	unchanged bool
	effectSet bool
	effect    func(queue.Transaction) error
	batch     bool
	grouped   *queue.GroupedEffect
}

// WithUnchanged reuses the input checkpoint. Never use after mutation.
func WithUnchanged() OutcomeOption { return OutcomeOption{unchanged: true} }

// EffectOption commits a transaction effect with the transition.
func EffectOption(effect func(queue.Transaction) error) OutcomeOption {
	return OutcomeOption{effectSet: true, effect: effect}
}

// BatchEffectOption opts into shared rollback for independent database effects.
func BatchEffectOption(effect func(queue.Transaction) error) OutcomeOption {
	return OutcomeOption{effectSet: true, effect: effect, batch: true}
}

// GroupedEffectOption permits bulk execution with a one-item fallback.
func GroupedEffectOption(effect *queue.GroupedEffect) OutcomeOption {
	return OutcomeOption{effectSet: true, effect: effect.Apply, batch: true, grouped: effect}
}

func withOutcome[S any](out Outcome[S], options []OutcomeOption) Outcome[S] {
	for _, option := range options {
		if option.unchanged {
			out.KeepState = true
		}
		if option.effectSet {
			out.Effect, out.BatchEffect, out.GroupedEffect = option.effect, option.batch, option.grouped
		}
	}
	return out
}

func Continue[S any](state S, options ...OutcomeOption) Outcome[S] {
	return withOutcome(Outcome[S]{State: state}, options)
}
func GoTo[S any](state S, next string, options ...OutcomeOption) Outcome[S] {
	return withOutcome(Outcome[S]{State: state, Next: next}, options)
}
func Complete[S any](state S, options ...OutcomeOption) Outcome[S] {
	return withOutcome(Outcome[S]{State: state, Complete: true}, options)
}
func Wait[S any](state S, key string, deadline time.Time, options ...OutcomeOption) Outcome[S] {
	return withOutcome(Outcome[S]{State: state, Wait: &queue.Wait{Key: key, Deadline: deadline}}, options)
}

type Async[S any] struct {
	Start     func(context.Context, StepContext, S, string) error
	OnEvent   func(context.Context, StepContext, S, []byte) (Outcome[S], error)
	OnTimeout func(context.Context, StepContext, S) (Outcome[S], error)
	EventKey  func(StepContext, S) string
	Timeout   time.Duration
}

type Step[S any] struct {
	// ReplaySafe opts a synchronous step into in-memory chaining. It must
	// have no external side effects and tolerate replay from a prior checkpoint.
	// State must round-trip losslessly through the codec. Handlers must
	// tolerate shared attempt/timeout metadata and not depend on an
	// intermediate checkpoint, wall clock, or changing external data.
	ReplaySafe bool
	Next       []string
	Run        func(context.Context, StepContext, S) (Outcome[S], error)
	Async      *Async[S]
}

// OperationStep adapts a reusable typed operation into a workflow stage.
// The operation must be registered with the service lifecycle before workers run.
func OperationStep[S, Q, R any](next []string, op *operation.Operation[Q, R], input func(S) Q, apply func(S, R) (Outcome[S], error)) Step[S] {
	var execute func(context.Context, Q) (R, error)
	if op != nil {
		execute = op.Execute
	}
	return CallStep(next, execute, input, apply, errors.New("workflow: operation, input projection, and result handler are required"))
}

// CallStep adapts a typed synchronous call without starting a new execution
// lifecycle. The caller supplies its configuration error to preserve domain
// diagnostics. Only the applied state is returned to the durable workflow.
func CallStep[S, Q, R any](next []string, call func(context.Context, Q) (R, error), input func(S) Q, apply func(S, R) (Outcome[S], error), invalid error) Step[S] {
	return Step[S]{Next: append([]string(nil), next...), Run: func(ctx context.Context, _ StepContext, state S) (Outcome[S], error) {
		if call == nil || input == nil || apply == nil {
			if invalid == nil {
				return Outcome[S]{}, errors.New("workflow: call, input projection, and result handler are required")
			}
			return Outcome[S]{}, invalid
		}
		result, err := call(ctx, input(state))
		if err != nil {
			return Outcome[S]{}, err
		}
		return apply(state, result)
	}}
}

type Spec[S, R any] struct {
	Name, Version  string
	Start          string
	Steps          map[string]Step[S]
	Result         func(S) R
	Propagator     tracing.Propagator
	Codec          codec.RecordCodec
	MaxInlineSteps int // zero defaults to 8; one disables chaining
	// InlinePolicy optionally narrows the compiled ReplaySafe permissions.
	// Changing checkpoint policy for deployed work requires a new version.
	InlinePolicy InlinePolicy
	// ReuseLocalState opts into typed state reuse after an acknowledged Next.
	// State must round-trip losslessly through the selected codec, and handlers
	// must not retain/mutate state after returning. See the durability guide.
	ReuseLocalState bool
}

type Plan[S, R any] struct {
	name, version, start string
	steps                map[string]Step[S]
	result               func(S) R
	propagator           tracing.Propagator
	encoding             codec.RecordCodec
	reuseLocalState      bool
	execution            compiledExecution
}

var mermaidPage = template.Must(template.New("workflow").Parse(`<!doctype html>
<html lang="zh"><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>Workflow</title><style>body{font:16px system-ui;margin:2rem;color:#182230}main{max-width:1100px;margin:auto}.mermaid{overflow:auto}details{margin-top:2rem}pre{padding:1rem;background:#f4f6f8;border-radius:8px}</style>
<main><h1>Workflow 流程图</h1><pre class="mermaid">{{.}}</pre><details><summary>Mermaid 源码</summary><pre>{{.}}</pre></details></main>
<script type="module">import mermaid from 'https://cdn.jsdelivr.net/npm/mermaid@12/dist/mermaid.esm.min.mjs';mermaid.initialize({startOnLoad:true,securityLevel:'strict'});</script></html>`))

// MermaidHTML renders the validated workflow graph and includes its source.
// If the browser cannot load Mermaid, the source remains available on the page.
func (p *Plan[S, R]) MermaidHTML() []byte {
	var page bytes.Buffer
	_ = mermaidPage.Execute(&page, p.Mermaid())
	return page.Bytes()
}

func Build[S, R any](spec Spec[S, R]) (*Plan[S, R], error) {
	if err := validateSpecHeader(&spec); err != nil {
		return nil, err
	}
	steps, err := cloneAndValidateSteps(spec.Steps)
	if err != nil {
		return nil, err
	}
	if err := validateWorkflowGraph(spec.Start, steps); err != nil {
		return nil, err
	}
	if err := validateRecordCodec(spec.Codec); err != nil {
		return nil, err
	}
	execution := analyzeExecution(steps, spec.MaxInlineSteps)
	if err := execution.applyPolicy(spec.InlinePolicy); err != nil {
		return nil, err
	}
	return &Plan[S, R]{
		name: spec.Name, version: spec.Version, start: spec.Start,
		steps: steps, result: spec.Result, propagator: spec.Propagator,
		encoding: spec.Codec, reuseLocalState: spec.ReuseLocalState,
		execution: execution,
	}, nil
}

func validateSpecHeader[S, R any](spec *Spec[S, R]) error {
	if !validName(spec.Name) || len(spec.Name) > 64 || spec.Version == "" ||
		len(spec.Version) > 128 || !validName(spec.Start) || spec.Result == nil || len(spec.Steps) == 0 {
		return errors.New("workflow: name, version, start, steps, and result are required")
	}
	if spec.MaxInlineSteps < 0 || spec.MaxInlineSteps > 64 {
		return errors.New("workflow: max inline steps must be between 0 and 64")
	}
	if spec.MaxInlineSteps == 0 {
		spec.MaxInlineSteps = 8
	}
	return nil
}

func cloneAndValidateSteps[S any](declared map[string]Step[S]) (map[string]Step[S], error) {
	steps := make(map[string]Step[S], len(declared))
	for name, step := range declared {
		if !validName(name) || (step.Run == nil) == (step.Async == nil) {
			return nil, fmt.Errorf("workflow: step %q must have one handler", name)
		}
		if step.Async != nil && (step.Async.Start == nil || step.Async.OnEvent == nil ||
			step.Async.OnTimeout == nil || step.Async.Timeout <= 0) {
			return nil, fmt.Errorf("workflow: async step %q requires start, event, timeout handlers and a positive timeout", name)
		}
		if step.ReplaySafe && step.Async != nil {
			return nil, fmt.Errorf("workflow: async step %q cannot be replay-safe inline", name)
		}
		step.Next = append([]string(nil), step.Next...)
		if step.Async != nil {
			async := *step.Async
			step.Async = &async
		}
		steps[name] = step
	}
	return steps, nil
}

func validateWorkflowGraph[S any](start string, steps map[string]Step[S]) error {
	if _, ok := steps[start]; !ok {
		return fmt.Errorf("workflow: start step %q is not declared", start)
	}
	for name, step := range steps {
		seen := make(map[string]bool, len(step.Next))
		for _, next := range step.Next {
			if _, ok := steps[next]; !ok {
				return fmt.Errorf("workflow: step %q points to unknown step %q", name, next)
			}
			if seen[next] {
				return fmt.Errorf("workflow: duplicate edge %q -> %q", name, next)
			}
			seen[next] = true
		}
	}
	if !reachable(start, steps) {
		return errors.New("workflow: every declared step must be reachable from start")
	}
	return nil
}

func validateRecordCodec(recordCodec codec.RecordCodec) error {
	if recordCodec == nil {
		return errors.New("workflow: record codec is required")
	}
	if validator, ok := recordCodec.(interface{ Validate() error }); ok {
		return validator.Validate()
	}
	return nil
}

func (p *Plan[S, R]) Name() string     { return p.name }
func (p *Plan[S, R]) Version() string  { return p.version }
func (p *Plan[S, R]) Start() string    { return p.start }
func (p *Plan[S, R]) Result(state S) R { return p.result(state) }

func (p *Plan[S, R]) Execute(ctx context.Context, name string, info StepContext, state S) (Outcome[S], error) {
	step, ok := p.steps[name]
	if !ok {
		return Outcome[S]{}, fmt.Errorf("workflow: unknown step %q", name)
	}
	outcome, err := runStepHandler(ctx, name, step, info, state)
	if err != nil {
		return Outcome[S]{}, err
	}
	if err := validateOutcome(outcome); err != nil {
		return Outcome[S]{}, err
	}
	return resolveOutcome(name, step, outcome)
}

func runStepHandler[S any](ctx context.Context, name string, step Step[S], info StepContext, state S) (Outcome[S], error) {
	if step.Async != nil {
		return executeAsync(ctx, name, step, info, state)
	}
	return step.Run(ctx, info, state)
}

func validateOutcome[S any](outcome Outcome[S]) error {
	if outcome.Complete && (outcome.Next != "" || outcome.Wait != nil) ||
		outcome.Wait != nil && outcome.Next != "" {
		return errors.New("workflow: outcome selects conflicting transitions")
	}
	if outcome.Wait != nil && (outcome.Wait.Key == "" || outcome.Wait.Deadline.IsZero()) {
		return errors.New("workflow: wait requires key and deadline")
	}
	return nil
}

func resolveOutcome[S any](name string, step Step[S], outcome Outcome[S]) (Outcome[S], error) {
	if outcome.Complete || outcome.Wait != nil {
		return outcome, nil
	}
	if outcome.Next == "" {
		switch len(step.Next) {
		case 0:
			outcome.Complete = true
			return outcome, nil
		case 1:
			outcome.Next = step.Next[0]
		default:
			return Outcome[S]{}, fmt.Errorf("workflow: branching step %q must select a next step", name)
		}
	}
	for _, allowed := range step.Next {
		if outcome.Next == allowed {
			return outcome, nil
		}
	}
	return Outcome[S]{}, fmt.Errorf("workflow: undeclared transition %q -> %q", name, outcome.Next)
}

// CallbackKey identifies a durable visit, not a lease attempt. A retry of
// the same visit reuses its idempotency key; a new visit or replay does not.
func CallbackKey(jobID, step string, generation uint64, replayCount int) string {
	return fmt.Sprintf("%s:%s:%d:%d", jobID, step, generation, replayCount)
}

func executeAsync[S any](ctx context.Context, name string, step Step[S], info StepContext, state S) (Outcome[S], error) {
	async := step.Async
	key := info.WaitKey
	if key == "" {
		if async.EventKey != nil {
			key = async.EventKey(info, state)
		}
		if key == "" {
			key = CallbackKey(info.JobID, name, info.Generation, info.ReplayCount)
		}
	}
	if key == "" || len(key) > 255 {
		return Outcome[S]{}, errors.New("workflow: event key must contain 1 to 255 bytes")
	}
	if info.HasEvent {
		return async.OnEvent(ctx, info, state, info.Event)
	}
	if info.TimedOut {
		return async.OnTimeout(ctx, info, state)
	}
	deadline := info.WaitDeadline
	if deadline.IsZero() {
		deadline = time.Now().Add(async.Timeout).UTC()
	}
	if info.WaitKey == "" {
		if err := async.Start(ctx, info, state, key); err != nil {
			return Outcome[S]{}, err
		}
	}
	return Outcome[S]{State: state, Wait: &queue.Wait{Key: key, Deadline: deadline}}, nil
}

func validName(name string) bool {
	if name == "" || len(name) > 64 {
		return false
	}
	for _, r := range name {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
			return false
		}
	}
	return true
}

func reachable[S any](start string, steps map[string]Step[S]) bool {
	seen := map[string]bool{}
	var visit func(string)
	visit = func(name string) {
		if seen[name] {
			return
		}
		seen[name] = true
		for _, next := range steps[name].Next {
			visit(next)
		}
	}
	visit(start)
	return len(seen) == len(steps)
}

func (p *Plan[S, R]) StepNames() []string {
	names := make([]string, 0, len(p.steps))
	for name := range p.steps {
		names = append(names, name)
	}
	// Names are stable for logs and diagrams, independent of map iteration.
	for i := 1; i < len(names); i++ {
		for j := i; j > 0 && strings.Compare(names[j], names[j-1]) < 0; j-- {
			names[j], names[j-1] = names[j-1], names[j]
		}
	}
	return names
}

// Mermaid renders the validated graph for documentation and review.
func (p *Plan[S, R]) Mermaid() string {
	var diagram strings.Builder
	diagram.WriteString("flowchart TD\n")
	for _, name := range p.StepNames() {
		step := p.steps[name]
		label := name
		if step.Async != nil {
			label += " (async)"
		}
		fmt.Fprintf(&diagram, "  %s[\"%s\"]\n", name, label)
		if len(step.Next) == 0 {
			fmt.Fprintf(&diagram, "  %s --> done((done))\n", name)
		}
		for _, next := range step.Next {
			fmt.Fprintf(&diagram, "  %s --> %s\n", name, next)
		}
	}
	return diagram.String()
}

// WithEntry returns a separately named durable plan with one new entry
// step. The original plan and its compiled inline policy remain unchanged.
// The added step is always a checkpoint boundary and runs before the
// original entry. Use a distinct name/version for incompatible state.
func (p *Plan[S, R]) WithEntry(name, version, entry string, run func(context.Context, StepContext, S) (Outcome[S], error)) (*Plan[S, R], error) {
	return p.withEntry(name, version, entry, run, false)
}

// WithReplaySafeEntry binds an entry that satisfies Step.ReplaySafe. The
// entry may run in the same attempt as an explicitly replay-safe start step.
// The plan's existing inline limit and checkpoint edges still apply.
func (p *Plan[S, R]) WithReplaySafeEntry(name, version, entry string, run func(context.Context, StepContext, S) (Outcome[S], error)) (*Plan[S, R], error) {
	return p.withEntry(name, version, entry, run, true)
}

func (p *Plan[S, R]) withEntry(name, version, entry string, run func(context.Context, StepContext, S) (Outcome[S], error), replaySafe bool) (*Plan[S, R], error) {
	if p == nil || !validName(name) || len(name) > 64 || version == "" || len(version) > 128 || !validName(entry) || run == nil {
		return nil, errors.New("workflow: invalid entry binding")
	}
	if _, exists := p.steps[entry]; exists {
		return nil, errors.New("workflow: entry step already exists")
	}
	copy := *p
	copy.name, copy.version, copy.start = name, version, entry
	copy.steps = make(map[string]Step[S], len(p.steps)+1)
	for key, step := range p.steps {
		copy.steps[key] = step
	}
	copy.steps[entry] = Step[S]{Run: run, Next: []string{p.start}, ReplaySafe: replaySafe}
	inline := replaySafe && p.steps[p.start].ReplaySafe && p.execution.plan.MaxInlineSteps > 1
	copy.execution.plan.Edges = append(p.ExecutionPlan().Edges, ExecutionEdge{From: entry, To: p.start, InlineEligible: inline})
	if inline {
		copy.execution.inline = maps.Clone(p.execution.inline)
		if copy.execution.inline == nil {
			copy.execution.inline = make(map[edgeKey]struct{})
		}
		copy.execution.inline[edgeKey{from: entry, to: p.start}] = struct{}{}
	}
	return &copy, nil
}

// RecordCodec returns the immutable codec selected for this plan.
func (p *Plan[S, R]) RecordCodec() codec.RecordCodec { return p.encoding }
