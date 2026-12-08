package recoveryhttp

import (
	"encoding/json"
	"github.com/liangyt123/stepharbor/src/recovery"
	"net/http"
	"strconv"
)

// HTTPHandler exposes the generic failed-job listing and replay endpoints.
// The application supplies authorization; a nil authorizer denies requests.
func HTTPHandler(manager recovery.Manager, authorize func(*http.Request) bool) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /admin/failed", func(w http.ResponseWriter, r *http.Request) {
		if authorize == nil || !authorize(r) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		if limit < 1 || limit > 1000 {
			limit = 100
		}
		items, err := manager.Failed(r.Context(), r.URL.Query().Get("after_id"), limit)
		if err != nil {
			http.Error(w, "failed jobs unavailable", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"items": items})
	})
	mux.HandleFunc("POST /admin/failed/{id}/replay", func(w http.ResponseWriter, r *http.Request) {
		if authorize == nil || !authorize(r) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if err := manager.Replay(r.Context(), r.PathValue("id")); err != nil {
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
		w.WriteHeader(http.StatusAccepted)
	})
	return mux
}
