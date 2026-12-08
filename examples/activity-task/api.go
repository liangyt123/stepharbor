package main

import (
	"encoding/json"
	"errors"
	"net/http"

	"gorm.io/gorm"

	"github.com/liangyt123/stepharbor/src/httpkit"
	"github.com/liangyt123/stepharbor/src/queue"
)

func (s *activityService) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /activities/{id}/progress", func(w http.ResponseWriter, r *http.Request) {
		var p progress
		if status, err := httpkit.DecodeJSON(w, r, 8192, &p); err != nil {
			http.Error(w, err.Error(), status)
			return
		}
		p.Activity = r.PathValue("id")
		if err := s.submit(r.Context(), p); err != nil {
			switch {
			case errors.Is(err, errInvalidProgress):
				http.Error(w, err.Error(), 400)
			case errors.Is(err, errProgressConflict):
				http.Error(w, err.Error(), 409)
			case errors.Is(err, gorm.ErrRecordNotFound):
				http.NotFound(w, r)
			default:
				http.Error(w, "progress unavailable", 500)
			}
			return
		}
		writeJSON(w, 202, map[string]string{"id": p.ID})
	})
	mux.HandleFunc("GET /progress/{id}", func(w http.ResponseWriter, r *http.Request) {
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
			writeJSON(w, 200, map[string]string{"state": string(status.State), "result": result})
		case queue.JobFailed, queue.JobCancelled:
			writeJSON(w, 200, map[string]string{"state": string(status.State)})
		default:
			writeJSON(w, 202, map[string]string{"state": string(status.State)})
		}
	})
	mux.HandleFunc("GET /activities/{id}/participants/{participant}/points", func(w http.ResponseWriter, r *http.Request) {
		var a award
		err := s.db.WithContext(r.Context()).First(&a, "activity = ? AND participant = ?", r.PathValue("id"), r.PathValue("participant")).Error
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			http.Error(w, "points unavailable", 500)
			return
		}
		writeJSON(w, 200, map[string]int{"points": a.Points})
	})
	return mux
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
