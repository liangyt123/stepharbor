package main

import (
	"context"

	"github.com/liangyt123/stepharbor/plugins/artifact"
)

// Complete the in-memory test provider and signal its durable wait.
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
