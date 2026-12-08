package demoruntime

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/liangyt123/stepharbor"
	"github.com/liangyt123/stepharbor/src/queue"
)

// Result serves a typed workflow result without blocking a pending HTTP request.
func Result[Q, R any](h *stepharbor.Handle[Q, R]) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		status, err := h.Status(r.Context(), id)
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
			result, err := h.Await(r.Context(), id)
			if err != nil {
				http.Error(w, "result unavailable", 500)
				return
			}
			JSON(w, 200, map[string]any{"state": status.State, "result": result})
		case queue.JobFailed, queue.JobCancelled:
			JSON(w, 200, map[string]any{"state": status.State})
		default:
			JSON(w, 202, map[string]any{"state": status.State})
		}
	}
}

func JSON(w http.ResponseWriter, code int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(value)
}
