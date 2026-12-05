package discovery

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"stepharbor/internal/scenariotest"
	"stepharbor/src/artifact"
	"stepharbor/src/executor"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Demo service deliberately executes only a fixed registered objective. It
// records the exact spec and terminal status in its own durable SQL ledger.
// It models idempotent remote submission, not a general sandbox.
type executionRow struct {
	ID     string `gorm:"primaryKey;size:128"`
	Spec   []byte
	Status []byte
}
type experimentReport struct {
	Candidate int
	Score     int
	Trace     string
}

func executionService(db *gorm.DB, blobs artifact.Store) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := strings.TrimPrefix(r.URL.Path, "/executions/")
		if !executor.ValidID(id) {
			http.Error(w, "invalid id", 400)
			return
		}
		ctx := r.Context()
		var out executor.Status
		err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			var spec executor.Spec
			if r.Method == http.MethodPut {
				if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&spec); err != nil {
					return executor.ErrInvalid
				}
				if spec.Validate() != nil || spec.ID != id || spec.Kind != "quadratic" {
					return executor.ErrInvalid
				}
				// Insert first to serialize duplicate concurrent submissions even
				// when the row doesn't yet exist. SQLite fixture serializes writers.
				raw, err := json.Marshal(spec)
				if err != nil {
					return err
				}
				status, err := json.Marshal(executor.Status{ID: id, State: executor.Queued})
				if err != nil {
					return err
				}
				if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&executionRow{ID: id, Spec: raw, Status: status}).Error; err != nil {
					return err
				}
			}
			var row executionRow
			if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", id).Take(&row).Error; err != nil {
				return err
			}
			if err := json.Unmarshal(row.Status, &out); err != nil {
				return err
			}
			if r.Method == http.MethodPut {
				raw, err := json.Marshal(spec)
				if err != nil {
					return err
				}
				if !bytes.Equal(raw, row.Spec) {
					return executor.ErrConflict
				}
				// The execution and artifact can be replayed after a crash. The
				// mock computation is pure; a real provider must deduplicate effects.
				if !out.State.Terminal() {
					candidate, err := strconv.Atoi(spec.Parameter)
					if err != nil || candidate < 0 || candidate > 100000 {
						return executor.ErrInvalid
					}
					if time.Now().After(spec.Deadline) {
						out.State = executor.Failed
						out.Error = "deadline exceeded"
					} else {
						report, err := json.Marshal(experimentReport{Candidate: candidate, Score: (candidate - 7) * (candidate - 7), Trace: strings.Repeat("sample ", 8192)})
						if err != nil {
							return err
						}
						ref, err := blobs.Put(ctx, bytes.NewReader(report), "application/json")
						if err != nil {
							return err
						}
						out.State = executor.Succeeded
						out.Output = []artifact.Ref{ref}
					}
				}
			} else if r.Method == http.MethodDelete && !out.State.Terminal() {
				out.State = executor.Cancelled
			} else if r.Method != http.MethodGet && r.Method != http.MethodDelete {
				return executor.ErrInvalid
			}
			raw, err := json.Marshal(out)
			if err != nil {
				return err
			}
			return tx.Model(&executionRow{}).Where("id = ?", id).UpdateColumn("status", raw).Error
		})
		if err != nil {
			code := 500
			switch {
			case errors.Is(err, executor.ErrInvalid):
				code = 400
			case errors.Is(err, executor.ErrConflict):
				code = 409
			case errors.Is(err, gorm.ErrRecordNotFound):
				code = 404
			}
			http.Error(w, http.StatusText(code), code)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(out)
	})
}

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
