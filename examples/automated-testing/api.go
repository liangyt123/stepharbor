package main

import (
	"encoding/json"
	"errors"
	"net/http"

	"gorm.io/gorm"

	"stepharbor/src/httpkit"
	"stepharbor/src/queue"
)

func (s *testingService) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /suites", func(w http.ResponseWriter, r *http.Request) {
		var ids []string
		if err := s.db.WithContext(r.Context()).Model(&suiteRow{}).Order("id").Pluck("id", &ids).Error; err != nil {
			http.Error(w, "suites unavailable", 500)
			return
		}
		reply(w, 200, ids)
	})
	mux.HandleFunc("POST /runs", func(w http.ResponseWriter, r *http.Request) {
		var req runRequest
		if status, err := httpkit.DecodeJSON(w, r, 8192, &req); err != nil {
			http.Error(w, err.Error(), status)
			return
		}
		switch err := s.submit(r.Context(), req); {
		case err == nil:
			reply(w, 202, map[string]string{"id": req.ID})
		case errors.Is(err, errInvalidRun):
			http.Error(w, err.Error(), 400)
		case errors.Is(err, errRunConflict):
			http.Error(w, err.Error(), 409)
		case errors.Is(err, gorm.ErrRecordNotFound):
			http.NotFound(w, r)
		default:
			http.Error(w, "run unavailable", 500)
		}
	})
	mux.HandleFunc("GET /runs/{id}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		status, err := s.handle.Status(r.Context(), id)
		if errors.Is(err, queue.ErrJobNotFound) {
			http.NotFound(w, r)
			return
		}
		if err != nil {
			http.Error(w, "status unavailable", 500)
			return
		}
		switch status.State {
		case queue.JobDone:
			report, err := s.handle.Await(r.Context(), id)
			if err != nil {
				http.Error(w, "report unavailable", 500)
				return
			}
			reply(w, 200, map[string]any{"state": status.State, "approved": ReleaseGate(report), "report": report})
		case queue.JobFailed, queue.JobCancelled:
			reply(w, 200, map[string]any{"state": status.State, "approved": false})
		default:
			reply(w, 202, map[string]any{"state": status.State})
		}
	})
	return mux
}

func reply(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
