package main

import (
	"encoding/json"
	"errors"
	"net/http"

	"gorm.io/gorm"

	"github.com/liangyt123/stepharbor/src/httpkit"
	"github.com/liangyt123/stepharbor/src/queue"
)

func (s *trainingService) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /models", func(w http.ResponseWriter, r *http.Request) {
		var models []modelConfig
		if err := s.db.WithContext(r.Context()).Order("id").Find(&models).Error; err != nil {
			http.Error(w, "models unavailable", 500)
			return
		}
		reply(w, 200, models)
	})
	mux.HandleFunc("GET /resources", func(w http.ResponseWriter, _ *http.Request) {
		used, limit := s.capacity.Stats()
		reply(w, 200, map[string]int64{"usedBytes": used, "limitBytes": limit})
	})
	mux.HandleFunc("POST /runs", func(w http.ResponseWriter, r *http.Request) {
		var req struct{ ID, ModelID string }
		if status, err := httpkit.DecodeJSON(w, r, 8192, &req); err != nil {
			http.Error(w, err.Error(), status)
			return
		}
		switch err := s.submit(r.Context(), req.ID, req.ModelID); {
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
			result, err := s.handle.Await(r.Context(), id)
			if err != nil {
				http.Error(w, "result unavailable", 500)
				return
			}
			reply(w, 200, map[string]any{"state": status.State, "result": result})
		case queue.JobFailed, queue.JobCancelled:
			reply(w, 200, map[string]any{"state": status.State})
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
