// Package model defines graph persistence without importing a queue adapter.
package model

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"regexp"
	"strconv"
	"unicode/utf8"

	"github.com/liangyt123/stepharbor/src/queue"
)

// Store is the independent, event-driven graph persistence contract.
// A backend must commit graph terminal accounting and queue transitions
// together. A completed node must never release a dependency twice.
// No coordinator job, event inbox or additional scheduler is required.
type Store interface {
	Create(context.Context, GraphSpec, []NodeSpec) error
	Append(context.Context, string, []NodeSpec) error
	Seal(context.Context, string) error
	Cancel(context.Context, string, string) error
	Snapshot(context.Context, string) (GraphSnapshot, error)
	Parents(context.Context, string, string) ([]ParentRef, error)
	WorkerStore() queue.Store
}

var (
	ErrGraphExists = errors.New("dag: graph already exists")
	ErrGraphSealed = errors.New("dag: graph sealed")
	ErrGraphAbsent = errors.New("dag: graph not found")
)

type Status string

const (
	Pending   Status = "pending"
	Queued    Status = "queued"
	Succeeded Status = "succeeded"
	Failed    Status = "failed"
	Cancelled Status = "cancelled"
	Blocked   Status = "blocked"
)

// GraphSpec defines the durable admission budget. Unsealed graphs can be
// extended even when temporarily idle. Sealing makes topology immutable;
// completion is reached only when sealed and all nodes are terminal.
type GraphSpec struct {
	ID          string
	MaxNodes    int
	MaxParallel int
	Sealed      bool
}

// NodeSpec carries an already encoded ordinary initial queue job. The job
// is not enqueued until dependencies succeed and a graph permit is free.
// Its ID must be JobID(run, node). Parents are ordered, unique, and must
// already exist (including earlier entries of this append).
type NodeSpec struct {
	ID      string
	Parents []string
	Job     queue.Job
}

type ParentRef struct {
	ID    string
	JobID string
}

type GraphNode struct {
	ID        string
	JobID     string
	Status    Status
	Remaining int
	Error     string
}

type GraphSnapshot struct {
	GraphSpec
	InFlight int
	Terminal int
	Nodes    []GraphNode
}

func (s GraphSnapshot) Done() bool { return s.Sealed && s.Terminal == len(s.Nodes) }

var graphID = regexp.MustCompile("^[a-z0-9_-]{1,128}$")

func ValidID(id string) bool { return graphID.MatchString(id) }

func JobID(run, node string) string {
	// Keep the quoted input format used by persisted DAG job IDs.
	var scratch [96]byte
	key := strconv.AppendQuote(scratch[:0], run)
	key = strconv.AppendQuote(append(key, ':'), node)
	digest := sha256.Sum256(key)
	var id [len("dag:") + 2*sha256.Size]byte
	copy(id[:], "dag:")
	hex.Encode(id[len("dag:"):], digest[:])
	return string(id[:])
}

func (s GraphSpec) Validate() error {
	if !ValidID(s.ID) || s.MaxNodes < 1 || s.MaxNodes > 1000 || s.MaxParallel < 1 || s.MaxParallel > s.MaxNodes {
		return errors.New("dag: invalid graph specification")
	}
	return nil
}

func ValidateNodes(run string, nodes []NodeSpec) error {
	if !ValidID(run) || len(nodes) == 0 || len(nodes) > 1000 {
		return errors.New("dag: invalid node batch")
	}
	ids := make(map[string]bool, len(nodes))
	for _, n := range nodes {
		j := n.Job
		if !ValidID(n.ID) || ids[n.ID] || j.ID != JobID(run, n.ID) || j.Kind == "" || len(j.Kind) > 255 || j.Version == "" || len(j.Version) > 128 || j.Subject == "" || len(j.Subject) > 255 || j.ReadyAt.IsZero() || j.Fence != 0 || j.Attempt != 0 || j.Generation != 0 || j.ReplayCount != 0 || j.WaitKey != "" || !j.WaitUntil.IsZero() || !j.LeaseUntil.IsZero() || len(n.Parents) > 1000 {
			return errors.New("dag: invalid node or initial job")
		}
		ids[n.ID] = true
		parents := make(map[string]bool, len(n.Parents))
		for _, p := range n.Parents {
			if !ValidID(p) || p == n.ID || parents[p] {
				return errors.New("dag: invalid or duplicate dependency")
			}
			parents[p] = true
		}
	}
	return nil
}

func ValidateCancel(run, reason string) error {
	if !ValidID(run) || reason == "" || len(reason) > 2048 || !utf8.ValidString(reason) {
		return errors.New("dag: invalid cancellation")
	}
	return nil
}
