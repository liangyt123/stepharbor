package httpkit

import (
	"encoding/json"
	"net/http"

	"github.com/liangyt123/stepharbor/src/queue"
)

// EventHandler authenticates and transactionally records a workflow callback.
// It lets Async steps share one inbox endpoint without application glue.
func EventHandler(store queue.Store, events queue.Events, authorize func(*http.Request) bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if store == nil || events == nil || authorize == nil || !authorize(r) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		defer r.Body.Close()
		var event struct {
			JobID   string          `json:"job_id"`
			Key     string          `json:"key"`
			Payload json.RawMessage `json:"payload"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&event); err != nil {
			http.Error(w, "invalid event", http.StatusBadRequest)
			return
		}
		err := store.Transact(r.Context(), func(tx queue.Transaction) error {
			return events.EmitEvent(r.Context(), tx, event.JobID, event.Key, event.Payload)
		})
		if err != nil {
			http.Error(w, "event was rejected", http.StatusConflict)
			return
		}
		w.WriteHeader(http.StatusAccepted)
	})
}
