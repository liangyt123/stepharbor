package queue

import (
	"context"
	"errors"
	"time"
)

var (
	ErrJobNotFound       = errors.New("queue: job not found")
	ErrJobFailed         = errors.New("queue: job failed")
	ErrJobCancelled      = errors.New("queue: job cancelled")
	ErrResultUnavailable = errors.New("queue: completed job has no result")
	ErrJobNotFailed      = errors.New("queue: job is not failed")
)

type JobState string

const (
	JobReady     JobState = "ready"
	JobRunning   JobState = "running"
	JobDone      JobState = "done"
	JobFailed    JobState = "failed"
	JobCancelled JobState = "cancelled"
)

// JobStatus is a metadata snapshot, not a lease or a checkpoint. A ready job
// with WaitKey may already have a callback; ReadyAt is its scheduling hint.
type JobStatus struct {
	ID, Kind, Version              string
	State                          JobState
	Attempt, ReplayCount           int
	Generation                     uint64
	LastError, WaitKey             string
	ReadyAt, LeaseUntil, WaitUntil time.Time
}

// JobInspector reads one job without loading its potentially large payload.
// A missing or purged job returns ErrJobNotFound.
type JobInspector interface {
	InspectJob(context.Context, string) (JobStatus, error)
}

// TaskCanceller revokes the lease of a standalone, non-spawning task. The
// caller must establish that the task is not a member or parent of a join.
// A repeated cancellation of the same task succeeds without changing its reason.
type TaskCanceller interface {
	CancelTask(context.Context, string, string, string, string) error
}

var ErrJobNotActive = errors.New("queue: job is not active")
