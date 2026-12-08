package main

import (
	"encoding/json"
	"errors"
	"net/http"

	"gorm.io/gorm"

	"github.com/liangyt123/stepharbor/src/dag"
	"github.com/liangyt123/stepharbor/src/httpkit"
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
		snapshot, err := s.handle.Snapshot(r.Context(), id)
		if errors.Is(err, dag.ErrGraphAbsent) {
			http.NotFound(w, r)
			return
		}
		if err != nil {
			http.Error(w, "status unavailable", 500)
			return
		}
		if !snapshot.Done() {
			reply(w, 202, map[string]string{"state": "ready"})
			return
		}
		var req runRequest
		if err := s.db.WithContext(r.Context()).First(&req, "id = ?", id).Error; err != nil {
			http.Error(w, "run unavailable", 500)
			return
		}
		var p Pipeline
		if err := json.Unmarshal([]byte(req.GraphInput), &p); err != nil {
			http.Error(w, "report unavailable", 500)
			return
		}
		result, err := s.handle.Await(r.Context(), id)
		if err != nil || len(result.Nodes) != len(matrixGraph(p)) {
			http.Error(w, "report unavailable", 500)
			return
		}
		report := matrixGraphReport(p, result)
		reply(w, 200, map[string]any{"state": "done", "approved": ReleaseGate(report), "report": report})
	})
	return mux
}

func reply(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
