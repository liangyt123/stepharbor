package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"

	"github.com/liangyt123/stepharbor/plugins/artifact"
)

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
