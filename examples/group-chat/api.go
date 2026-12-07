package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"gorm.io/gorm"

	"github.com/liangyt123/stepharbor/src/httpkit"
	"github.com/liangyt123/stepharbor/src/queue"
)

func (s *chatService) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /groups/{group}/messages", func(w http.ResponseWriter, r *http.Request) {
		var m message
		if status, err := httpkit.DecodeJSON(w, r, 8192, &m); err != nil {
			http.Error(w, err.Error(), status)
			return
		}
		m.Group = r.PathValue("group")
		if m.Group != "demo" {
			http.NotFound(w, r)
			return
		}
		if err := s.send(r.Context(), m); err != nil {
			switch {
			case errors.Is(err, errInvalidMessage):
				http.Error(w, err.Error(), http.StatusBadRequest)
			case errors.Is(err, errMessageConflict), errors.Is(err, errSequence):
				http.Error(w, err.Error(), http.StatusConflict)
			case errors.Is(err, gorm.ErrRecordNotFound):
				http.Error(w, "unknown member", http.StatusForbidden)
			default:
				http.Error(w, "message not accepted", http.StatusInternalServerError)
			}
			return
		}
		writeJSON(w, http.StatusAccepted, map[string]string{"id": m.ID})
	})
	mux.HandleFunc("GET /groups/{group}/messages", func(w http.ResponseWriter, r *http.Request) {
		user, err := strconv.Atoi(r.URL.Query().Get("user"))
		if err != nil || user < 1 {
			http.Error(w, "invalid user", http.StatusBadRequest)
			return
		}
		after := int64(0)
		if value := r.URL.Query().Get("after"); value != "" {
			after, err = strconv.ParseInt(value, 10, 64)
			if err != nil || after < 0 {
				http.Error(w, "invalid sequence", http.StatusBadRequest)
				return
			}
		}
		rows, err := s.store.history(r.Context(), r.PathValue("group"), user, after, 100)
		if errors.Is(err, gorm.ErrRecordNotFound) {
			http.Error(w, "unknown member", http.StatusForbidden)
			return
		}
		if err != nil {
			http.Error(w, "history unavailable", http.StatusInternalServerError)
			return
		}
		writeJSON(w, http.StatusOK, rows)
	})
	mux.HandleFunc("GET /messages/{id}/status", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		status, err := s.handle.Status(r.Context(), id)
		if errors.Is(err, queue.ErrJobNotFound) {
			http.NotFound(w, r)
			return
		}
		if err != nil {
			http.Error(w, "status unavailable", http.StatusInternalServerError)
			return
		}
		if status.State == queue.JobDone {
			result, err := s.handle.Await(r.Context(), id)
			if err != nil {
				http.Error(w, "result unavailable", http.StatusInternalServerError)
				return
			}
			writeJSON(w, http.StatusOK, result)
			return
		}
		if status.State == queue.JobFailed || status.State == queue.JobCancelled {
			writeJSON(w, http.StatusOK, map[string]any{"state": status.State})
			return
		}
		writeJSON(w, http.StatusAccepted, map[string]any{"state": status.State})
	})
	return mux
}

func writeJSON(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(data)
}
