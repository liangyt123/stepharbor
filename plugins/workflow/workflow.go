// Package workflow compiles versioned workflow data into StepHarbor DAGs.
// Applications register trusted capability handlers; definitions only reference them.
package workflow

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"sort"
	"sync"

	"github.com/liangyt123/stepharbor"
	"github.com/liangyt123/stepharbor/src/codec"
	"github.com/liangyt123/stepharbor/src/dag"
	runtimeworkflow "github.com/liangyt123/stepharbor/src/workflow"
)

const MaxNodeInput = 64 << 10

var (
	idPattern         = regexp.MustCompile("^[a-z0-9_-]{1,128}$")
	capabilityPattern = regexp.MustCompile("^[a-z][a-z0-9_-]*(\\.[a-z][a-z0-9_-]*)*$")
	versionPattern    = regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9._+-]{0,63}$")
)

type Definition struct {
	ID          string `json:"id"`
	Version     string `json:"version"`
	Description string `json:"description,omitempty"`
	Nodes       []Node `json:"nodes"`
}

type Node struct {
	ID                string          `json:"id"`
	Capability        string          `json:"capability"`
	CapabilityVersion string          `json:"capability_version"`
	Input             json.RawMessage `json:"input"`
	DependsOn         []string        `json:"depends_on,omitempty"`
}

// Invocation is the durable input to the shared DAG child plan. Output is
// populated only by the trusted executor and is not accepted from definitions.
type Invocation struct {
	WorkflowID        string          `json:"workflow_id"`
	WorkflowVersion   string          `json:"workflow_version"`
	WorkflowDigest    string          `json:"workflow_digest"`
	Capability        string          `json:"capability"`
	CapabilityVersion string          `json:"capability_version"`
	Input             json.RawMessage `json:"input"`
	Output            json.RawMessage `json:"output,omitempty"`
}

type Result struct {
	WorkflowID        string          `json:"workflow_id"`
	WorkflowVersion   string          `json:"workflow_version"`
	WorkflowDigest    string          `json:"workflow_digest"`
	Capability        string          `json:"capability"`
	CapabilityVersion string          `json:"capability_version"`
	Output            json.RawMessage `json:"output"`
}

type Compiled struct {
	DefinitionID      string
	DefinitionVersion string
	Digest            string
	Nodes             []dag.Node[Invocation]
}

type Validator func(json.RawMessage) error

type Executor func(context.Context, json.RawMessage, []dag.Parent[Result]) (json.RawMessage, error)

type Capability struct {
	Name        string
	Version     string
	Description string
	InputSchema json.RawMessage
	Validate    Validator
	Execute     Executor
}

type CapabilityDescriptor struct {
	Name        string          `json:"name"`
	Version     string          `json:"version"`
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"input_schema"`
}

type Registry struct {
	mu     sync.RWMutex
	items  map[string]Capability
	sealed bool
}

func NewRegistry() *Registry {
	return &Registry{items: make(map[string]Capability)}
}

func capabilityKey(name, version string) string {
	return name + "@" + version
}

func (r *Registry) Register(capability Capability) error {
	if r == nil || !capabilityPattern.MatchString(capability.Name) ||
		!versionPattern.MatchString(capability.Version) ||
		capability.Description == "" || len(capability.Description) > 2048 ||
		!json.Valid(capability.InputSchema) || len(capability.InputSchema) > 16<<10 ||
		capability.Validate == nil || capability.Execute == nil {
		return errors.New("workflow: invalid capability registration")
	}
	var schema map[string]any
	if err := json.Unmarshal(capability.InputSchema, &schema); err != nil || schema == nil {
		return errors.New("workflow: capability input schema must be a JSON object")
	}
	capability.InputSchema = bytes.Clone(capability.InputSchema)

	r.mu.Lock()
	defer r.mu.Unlock()
	if r.sealed {
		return errors.New("workflow: capability registry is sealed")
	}
	if r.items == nil {
		r.items = make(map[string]Capability)
	}
	key := capabilityKey(capability.Name, capability.Version)
	if _, exists := r.items[key]; exists {
		return errors.New("workflow: duplicate capability version")
	}
	r.items[key] = capability
	return nil
}

func (r *Registry) snapshot() (*Registry, error) {
	if r == nil {
		return nil, errors.New("workflow: capability registry required")
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	if len(r.items) == 0 {
		return nil, errors.New("workflow: at least one capability is required")
	}
	items := make(map[string]Capability, len(r.items))
	for key, capability := range r.items {
		capability.InputSchema = bytes.Clone(capability.InputSchema)
		items[key] = capability
	}
	return &Registry{items: items, sealed: true}, nil
}

func (r *Registry) capability(name, version string) (Capability, bool) {
	if r == nil {
		return Capability{}, false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	capability, ok := r.items[capabilityKey(name, version)]
	return capability, ok
}

func (r *Registry) Descriptors() []CapabilityDescriptor {
	if r == nil {
		return nil
	}
	r.mu.RLock()
	out := make([]CapabilityDescriptor, 0, len(r.items))
	for _, capability := range r.items {
		out = append(out, CapabilityDescriptor{
			Name: capability.Name, Version: capability.Version,
			Description: capability.Description, InputSchema: bytes.Clone(capability.InputSchema),
		})
	}
	r.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool {
		if out[i].Name == out[j].Name {
			return out[i].Version < out[j].Version
		}
		return out[i].Name < out[j].Name
	})
	return out
}

func (r *Registry) Digest() (string, error) {
	raw, err := json.Marshal(r.Descriptors())
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}

func (r *Registry) ValidateInvocation(invocation Invocation) error {
	if !idPattern.MatchString(invocation.WorkflowID) ||
		!versionPattern.MatchString(invocation.WorkflowVersion) ||
		len(invocation.WorkflowDigest) != 64 ||
		!capabilityPattern.MatchString(invocation.Capability) ||
		!versionPattern.MatchString(invocation.CapabilityVersion) ||
		len(invocation.Output) != 0 ||
		!validObject(invocation.Input, MaxNodeInput) {
		return errors.New("workflow: invalid node invocation")
	}
	if _, err := hex.DecodeString(invocation.WorkflowDigest); err != nil {
		return errors.New("workflow: invalid workflow digest")
	}
	capability, ok := r.capability(invocation.Capability, invocation.CapabilityVersion)
	if !ok {
		return errors.New("workflow: capability version is not registered")
	}
	if err := capability.Validate(bytes.Clone(invocation.Input)); err != nil {
		return fmt.Errorf("workflow: capability %s@%s rejected its input", capability.Name, capability.Version)
	}
	return nil
}

func (r *Registry) Execute(ctx context.Context, task dag.Task[Invocation, Result]) (Result, error) {
	if err := r.ValidateInvocation(task.Input); err != nil {
		return Result{}, err
	}
	capability, ok := r.capability(task.Input.Capability, task.Input.CapabilityVersion)
	if !ok {
		return Result{}, errors.New("workflow: capability version is not registered")
	}
	parents := make([]dag.Parent[Result], len(task.Parents))
	for i, parent := range task.Parents {
		parents[i] = dag.Parent[Result]{ID: parent.ID, Value: cloneResult(parent.Value)}
	}
	output, err := capability.Execute(ctx, bytes.Clone(task.Input.Input), parents)
	if err != nil {
		return Result{}, err
	}
	if !validObject(output, MaxNodeInput) {
		return Result{}, errors.New("workflow: capability returned invalid or oversized JSON output")
	}
	return Result{
		WorkflowID: task.Input.WorkflowID, WorkflowVersion: task.Input.WorkflowVersion,
		WorkflowDigest: task.Input.WorkflowDigest, Capability: capability.Name,
		CapabilityVersion: capability.Version, Output: bytes.Clone(output),
	}, nil
}

func cloneResult(result Result) Result {
	result.Output = bytes.Clone(result.Output)
	return result
}

func validObject(raw []byte, limit int) bool {
	if len(raw) == 0 || len(raw) > limit || !json.Valid(raw) {
		return false
	}
	var object map[string]json.RawMessage
	return json.Unmarshal(raw, &object) == nil && object != nil
}

// Compile validates a declarative definition and converts it to ordered DAG
// nodes. Dependencies must point to nodes declared earlier in the definition.
func Compile(definition Definition, limits dag.Limits) (Compiled, error) {
	if !idPattern.MatchString(definition.ID) || !versionPattern.MatchString(definition.Version) ||
		len(definition.Description) > 2048 || len(definition.Nodes) == 0 {
		return Compiled{}, errors.New("workflow: invalid definition header or empty nodes")
	}
	if err := (dag.GraphSpec{ID: "validate", MaxNodes: limits.MaxNodes, MaxParallel: limits.MaxParallel}).Validate(); err != nil {
		return Compiled{}, errors.New("workflow: invalid graph limits")
	}
	if len(definition.Nodes) > limits.MaxNodes {
		return Compiled{}, errors.New("workflow: node budget exceeded")
	}
	raw, err := json.Marshal(definition)
	if err != nil {
		return Compiled{}, errors.New("workflow: definition cannot be encoded")
	}
	sum := sha256.Sum256(raw)
	digest := hex.EncodeToString(sum[:])

	seen := make(map[string]bool, len(definition.Nodes))
	nodes := make([]dag.Node[Invocation], 0, len(definition.Nodes))
	for _, node := range definition.Nodes {
		if !idPattern.MatchString(node.ID) || seen[node.ID] ||
			!capabilityPattern.MatchString(node.Capability) ||
			!versionPattern.MatchString(node.CapabilityVersion) ||
			!validObject(node.Input, MaxNodeInput) || len(node.DependsOn) > limits.MaxNodes {
			return Compiled{}, fmt.Errorf("workflow: invalid or duplicate node %q", node.ID)
		}
		parents := make(map[string]bool, len(node.DependsOn))
		for _, parent := range node.DependsOn {
			if !seen[parent] || parents[parent] {
				return Compiled{}, fmt.Errorf("workflow: node %q must depend on distinct earlier nodes", node.ID)
			}
			parents[parent] = true
		}
		seen[node.ID] = true
		nodes = append(nodes, dag.Node[Invocation]{
			ID: node.ID,
			Input: Invocation{
				WorkflowID: definition.ID, WorkflowVersion: definition.Version,
				WorkflowDigest: digest, Capability: node.Capability,
				CapabilityVersion: node.CapabilityVersion, Input: bytes.Clone(node.Input),
			},
			DependsOn: append([]string(nil), node.DependsOn...),
		})
	}
	return Compiled{
		DefinitionID: definition.ID, DefinitionVersion: definition.Version,
		Digest: digest, Nodes: nodes,
	}, nil
}

// DecodeDefinition performs strict decoding before structural compilation.
func DecodeDefinition(raw []byte) (Definition, error) {
	var definition Definition
	if len(raw) == 0 || len(raw) > MaxDefinitionBytes {
		return definition, errors.New("workflow: invalid or oversized definition")
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&definition); err != nil {
		return Definition{}, errors.New("workflow: invalid definition JSON")
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return Definition{}, errors.New("workflow: trailing or invalid JSON")
	}
	if _, err := Compile(definition, dag.Limits{MaxNodes: 1000, MaxParallel: 1000}); err != nil {
		return Definition{}, err
	}
	return definition, nil
}

// Binding pins one immutable capability snapshot to a typed durable DAG.
type Binding struct {
	Handle   *stepharbor.GraphHandle[Invocation, Result]
	Limits   dag.Limits
	Version  string
	registry *Registry
}

func (b *Binding) ValidateInvocation(invocation Invocation) error {
	if b == nil || b.registry == nil {
		return errors.New("workflow: binding unavailable")
	}
	return b.registry.ValidateInvocation(invocation)
}

func (b *Binding) Compile(definition Definition) (Compiled, error) {
	if b == nil || b.registry == nil {
		return Compiled{}, errors.New("workflow: binding unavailable")
	}
	compiled, err := Compile(definition, b.Limits)
	if err != nil {
		return Compiled{}, err
	}
	for _, node := range compiled.Nodes {
		if err := b.registry.ValidateInvocation(node.Input); err != nil {
			return Compiled{}, fmt.Errorf("workflow: node %s: %w", node.ID, err)
		}
	}
	return compiled, nil
}

// InputSchema describes the generic invocation and publishes the pinned
// capability catalog as an extension for MCP clients and other consumers.
func (b *Binding) InputSchema() json.RawMessage {
	capabilities := b.registry.Descriptors()
	names := make([]string, 0, len(capabilities))
	for _, capability := range capabilities {
		names = append(names, capabilityKey(capability.Name, capability.Version))
	}
	schema := map[string]any{
		"type": "object", "additionalProperties": false,
		"required": []string{"workflow_id", "workflow_version", "workflow_digest", "capability", "capability_version", "input"},
		"properties": map[string]any{
			"workflow_id":        map[string]any{"type": "string", "pattern": "^[a-z0-9_-]{1,128}$"},
			"workflow_version":   map[string]any{"type": "string"},
			"workflow_digest":    map[string]any{"type": "string", "pattern": "^[0-9a-f]{64}$"},
			"capability":         map[string]any{"type": "string"},
			"capability_version": map[string]any{"type": "string"},
			"input":              map[string]any{"type": "object"},
		},
		"x-step-harbor-capabilities":    capabilities,
		"x-step-harbor-capability-refs": names,
	}
	raw, _ := json.Marshal(schema)
	return raw
}

// BindDAG builds one generic typed child plan. The registry is snapshotted;
// changing a handler requires a new capability version and graph binding.
func BindDAG(app *stepharbor.App, recordCodec codec.RecordCodec, name, version string, limits dag.Limits, registry *Registry) (*Binding, error) {
	snapshot, err := registry.snapshot()
	if err != nil {
		return nil, err
	}
	digest, err := snapshot.Digest()
	if err != nil {
		return nil, err
	}
	effectiveVersion := version + "-" + digest[:12]
	if len(effectiveVersion) > 128 {
		return nil, errors.New("workflow: binding version exceeds limit")
	}
	plan, err := runtimeworkflow.Flow[dag.Task[Invocation, Result], Result](
		recordCodec, name, effectiveVersion,
		func(task dag.Task[Invocation, Result]) Result {
			return Result{
				WorkflowID: task.Input.WorkflowID, WorkflowVersion: task.Input.WorkflowVersion,
				WorkflowDigest: task.Input.WorkflowDigest, Capability: task.Input.Capability,
				CapabilityVersion: task.Input.CapabilityVersion, Output: bytes.Clone(task.Input.Output),
			}
		},
		runtimeworkflow.Transform("execute", func(ctx context.Context, task dag.Task[Invocation, Result]) (dag.Task[Invocation, Result], error) {
			result, err := snapshot.Execute(ctx, task)
			if err != nil {
				return task, err
			}
			task.Input.Output = bytes.Clone(result.Output)
			return task, nil
		}),
	)
	if err != nil {
		return nil, err
	}
	handle, err := stepharbor.BindDAG(app, name, effectiveVersion, limits, plan)
	if err != nil {
		return nil, err
	}
	binding := &Binding{Handle: handle, Limits: limits, Version: effectiveVersion, registry: snapshot}
	if len(binding.InputSchema()) > 16<<10 {
		return nil, errors.New("workflow: capability catalog exceeds the service descriptor size limit")
	}
	return binding, nil
}
