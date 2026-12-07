package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/liangyt123/stepharbor/plugins/artifact"
	"github.com/liangyt123/stepharbor/plugins/executor"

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
