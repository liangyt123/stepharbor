package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"

	"github.com/liangyt123/stepharbor/plugins/artifact"
)

// Both the runnable simulator and integration test use the same completion
// protocol. The event wakes a durable wait; it does not contain the verdict.
func finishTraining(ctx context.Context, deliver func(context.Context, request) error, remote *provider, blobs artifact.Store, e execution) error {
	req := e.Request
	reportRef, err := trainingArtifact(ctx, blobs, req)
	if err != nil {
		return err
	}
	if err := remote.complete(e.Spec.ID, reportRef); err != nil {
		return err
	}
	return deliver(ctx, req)
}

func trainingArtifact(ctx context.Context, blobs artifact.Store, req request) (artifact.Ref, error) {
	payload := []byte(fmt.Sprintf("simulated checkpoint %s", req.Config.ID))
	ref, err := blobs.Put(ctx, bytes.NewReader(payload), "application/octet-stream")
	if err != nil {
		return artifact.Ref{}, err
	}
	out := receipt{ID: req.Config.ID, Loss: (req.Config.Rate - 3) * (req.Config.Rate - 3), Output: ref}
	report, err := json.Marshal(out)
	if err != nil {
		return artifact.Ref{}, err
	}
	reportRef, err := blobs.Put(ctx, bytes.NewReader(report), "application/json")
	if err != nil {
		return artifact.Ref{}, err
	}
	return reportRef, nil
}
