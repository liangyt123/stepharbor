// Package executor defines the boundary to long-running external work.
// Executors must own execution idempotency and durable status. A workflow
// lease alone cannot provide exactly-once external execution.
package executor

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"regexp"
	"time"

	"github.com/liangyt123/stepharbor/plugins/artifact"
)

var (
	ErrInvalid  = errors.New("executor: invalid specification or response")
	ErrConflict = errors.New("executor: execution identity conflict")
	ErrMissing  = errors.New("executor: execution not found")
)

type State string

const (
	Queued    State = "queued"
	Running   State = "running"
	Succeeded State = "succeeded"
	Failed    State = "failed"
	Cancelled State = "cancelled"
)

func (s State) Terminal() bool { return s == Succeeded || s == Failed || s == Cancelled }

var idPattern = regexp.MustCompile("^[a-zA-Z0-9_-]{1,128}$")

func ValidID(id string) bool { return idPattern.MatchString(id) }

// ExecutionID derives a stable remote identity from a caller-owned logical key.
// Use the same key on retries; distinct logical attempts must use distinct keys.
func ExecutionID(key string) string {
	digest := sha256.Sum256([]byte(key))
	return hex.EncodeToString(digest[:])
}

// Spec.Kind selects a trusted service-defined operation, not a shell command.
// Deadline is absolute and must be stable across retries. Input holds
// references to immutable data; Parameter is a bounded operation argument.
type Spec struct {
	ID        string         `json:"id"`
	Kind      string         `json:"kind"`
	Parameter string         `json:"parameter,omitempty"`
	Input     []artifact.Ref `json:"input,omitempty"`
	Deadline  time.Time      `json:"deadline"`
}

func (s Spec) Validate() error {
	if !ValidID(s.ID) || !ValidID(s.Kind) || len(s.Parameter) > 8192 || len(s.Input) > 64 || s.Deadline.IsZero() {
		return ErrInvalid
	}
	for _, ref := range s.Input {
		if err := ref.Validate(); err != nil {
			return err
		}
	}
	return nil
}

type Status struct {
	ID     string         `json:"id"`
	State  State          `json:"state"`
	Output []artifact.Ref `json:"output,omitempty"`
	Error  string         `json:"error,omitempty"`
}

func (s Status) Validate(id string) error {
	if !ValidID(id) || s.ID != id || len(s.Output) > 64 || len(s.Error) > 8192 {
		return ErrInvalid
	}
	switch s.State {
	case Queued, Running, Succeeded, Failed, Cancelled:
	default:
		return ErrInvalid
	}
	for _, ref := range s.Output {
		if err := ref.Validate(); err != nil {
			return err
		}
	}
	return nil
}

// Executor Submit is idempotent for identical ID/spec pairs; a different
// spec under the same ID must conflict. Inspect works after client restart.
// Cancel is an idempotent request, not a guarantee of instantaneous stop;
// a completed execution keeps its terminal result. No implicit retries.
type Executor interface {
	Submit(context.Context, Spec) (Status, error)
	Inspect(context.Context, string) (Status, error)
	Cancel(context.Context, string) (Status, error)
}
