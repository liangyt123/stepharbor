package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"

	"stepharbor/src/artifact"
	"stepharbor/src/queue"
)

type eventStore interface {
	queue.Store
	queue.Events
}

// Both the runnable simulator and integration test use the same completion
// protocol. The event wakes a durable wait; it does not contain the verdict.
func finishTraining(ctx context.Context, store eventStore, remote *provider, blobs artifact.Store, e execution) error {
	req := e.Request
	payload := []byte(fmt.Sprintf("simulated checkpoint %s", req.Config.ID))
	ref, err := blobs.Put(ctx, bytes.NewReader(payload), "application/octet-stream")
	if err != nil {
		return err
	}
	out := receipt{ID: req.Config.ID, Loss: (req.Config.Rate - 3) * (req.Config.Rate - 3), Output: ref}
	report, err := json.Marshal(out)
	if err != nil {
		return err
	}
	reportRef, err := blobs.Put(ctx, bytes.NewReader(report), "application/json")
	if err != nil {
		return err
	}
	if err := remote.complete(e.Spec.ID, reportRef); err != nil {
		return err
	}
	for range 2 {
		if err := store.Transact(ctx, func(tx queue.Transaction) error { return store.EmitEvent(ctx, tx, req.Job, req.Key, []byte("ready")) }); err != nil {
			return err
		}
	}
	return nil
}
