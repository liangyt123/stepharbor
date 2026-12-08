package main

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/liangyt123/stepharbor/plugins/artifact"
	recordcodec "github.com/liangyt123/stepharbor/plugins/codec/record"
	"github.com/liangyt123/stepharbor/plugins/executor"
	"github.com/liangyt123/stepharbor/src/workflow"
)

type config struct {
	ID     string
	Memory int64
	Rate   int
}
type receipt struct {
	ID     string
	Loss   int
	Output artifact.Ref
}
type trainingState struct {
	Config   config
	Deadline time.Time
	Result   receipt
	Status   string
}
type request struct {
	Job, Key string
	Config   config
}

func executionID(job string) string { return executor.ExecutionID(job) }

func plan(remote executor.Executor, blobs artifact.Store) (*workflow.Plan[trainingState, trainingState], error) {
	return workflow.Flow(recordcodec.RecordOptions{}, "training", "1", func(s trainingState) trainingState { return s },
		workflow.Await("train", workflow.Async[trainingState]{
			Timeout: time.Minute,
			Start: func(ctx context.Context, info workflow.StepContext, s trainingState, key string) error {
				raw, err := json.Marshal(request{info.JobID, key, s.Config})
				if err != nil {
					return err
				}
				_, err = executor.SubmitConfirmed(ctx, remote, executor.Spec{ID: executionID(info.JobID), Kind: "training", Parameter: string(raw), Deadline: s.Deadline})
				return err
			},
			OnEvent: func(ctx context.Context, info workflow.StepContext, s trainingState, _ []byte) (workflow.Outcome[trainingState], error) {
				var zero workflow.Outcome[trainingState]
				id := executionID(info.JobID)
				status, err := executor.InspectConfirmed(ctx, remote, id)
				if err != nil {
					return zero, err
				}
				if status.State == executor.Failed || status.State == executor.Cancelled {
					s.Status = string(status.State)
					return workflow.Complete(s), nil
				}
				if status.State != executor.Succeeded || len(status.Output) != 1 {
					return zero, errors.New("training execution not confirmed")
				}
				result, err := artifact.ReadJSON[receipt](ctx, blobs, status.Output[0], 1<<20)
				if err != nil {
					return zero, err
				}
				s.Result = result
				if s.Result.ID != s.Config.ID || s.Result.Output.Validate() != nil {
					return zero, errors.New("invalid training receipt")
				}
				s.Status = "completed"
				return workflow.Complete(s), nil
			},
			OnTimeout: func(_ context.Context, _ workflow.StepContext, s trainingState) (workflow.Outcome[trainingState], error) {
				s.Status = "timeout"
				return workflow.Complete(s), nil
			},
		}),
	)
}
