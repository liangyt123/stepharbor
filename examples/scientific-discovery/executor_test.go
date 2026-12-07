package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http/httptest"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/liangyt123/stepharbor/internal/scenariotest"
	"github.com/liangyt123/stepharbor/plugins/artifact"
	"github.com/liangyt123/stepharbor/plugins/executor"
)

func TestScientificExecutorScenario(t *testing.T) {
	db := scenariotest.Open(t, "sqlite")
	if err := db.AutoMigrate(&executionRow{}); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	blobs, err := artifact.NewFilesystem(root, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(executionService(db, blobs))
	defer srv.Close()
	client, err := executor.NewHTTP(srv.URL, "", 10*time.Second, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	n := scenariotest.Size(20, 200)
	deadline := time.Now().Add(time.Minute)
	spec := func(i int) executor.Spec {
		return executor.Spec{ID: fmt.Sprintf("experiment-%d", i), Kind: "quadratic", Parameter: strconv.Itoa(i), Deadline: deadline}
	}
	statuses := make([]executor.Status, n)
	var wg sync.WaitGroup
	sem := make(chan struct{}, 12)
	start := time.Now()
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			result, err := client.Submit(ctx, spec(i))
			if err != nil || result.State != executor.Succeeded || len(result.Output) != 1 {
				t.Errorf("submit %d: %+v %v", i, result, err)
				return
			}
			retry, err := client.Submit(ctx, spec(i))
			if err != nil || retry.State != result.State || len(retry.Output) != 1 || retry.Output[0] != result.Output[0] {
				t.Errorf("duplicate %d: %+v %v", i, retry, err)
				return
			}
			statuses[i] = result
		}(i)
	}
	wg.Wait()
	// Replace both service and client, reopening the blob store. The
	// execution ledger and immutable artifact references survive.
	srv.Close()
	blobs, err = artifact.NewFilesystem(root, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	restarted := httptest.NewServer(executionService(db, blobs))
	defer restarted.Close()
	client, err = executor.NewHTTP(restarted.URL, "", 10*time.Second, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	best, score := -1, int(^uint(0)>>1)
	for i, old := range statuses {
		if len(old.Output) != 1 {
			t.Fatalf("missing result %d", i)
		}
		got, err := client.Inspect(ctx, spec(i).ID)
		if err != nil || got.State != executor.Succeeded || len(got.Output) != 1 || got.Output[0] != old.Output[0] {
			t.Fatal(got, err)
		}
		reader, err := blobs.Open(ctx, got.Output[0])
		if err != nil {
			t.Fatal(err)
		}
		var report experimentReport
		err = json.NewDecoder(reader).Decode(&report)
		reader.Close()
		if err != nil || report.Candidate != i || report.Score != (i-7)*(i-7) {
			t.Fatal("bad report", err)
		}
		if report.Score < score {
			best, score = i, report.Score
		}
	}
	if best != 7 || score != 0 {
		t.Fatalf("best=%d score=%d", best, score)
	}
	conflicting := spec(0)
	conflicting.Parameter = "1"
	if _, err := client.Submit(ctx, conflicting); !errors.Is(err, executor.ErrConflict) {
		t.Fatal(err)
	}
	// A completed execution is not overwritten by a cancellation request.
	if got, err := client.Cancel(ctx, spec(0).ID); err != nil || got.State != executor.Succeeded {
		t.Fatal(got, err)
	}
	var count int64
	if err := db.Model(&executionRow{}).Count(&count).Error; err != nil || count != int64(n) {
		t.Fatal(count, err)
	}
	elapsed := time.Since(start)
	t.Logf("SCENARIO_REPORT scenario=scientific-executor executions=%d duplicate_submissions=%d artifact_bytes=%d elapsed=%s executions_per_second=%.2f", n, n, statuses[0].Output[0].Size, elapsed, float64(n)/elapsed.Seconds())
}

var _ io.Reader = (*bytes.Reader)(nil)
