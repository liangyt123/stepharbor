package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"stepharbor/src/artifact"
	"stepharbor/src/executor"
)

// The fixture checks integer parsing and simulates environment-specific faults.
// It is an in-memory, trusted loopback service, not a production runner.
func parseCheck(c TestCase) (Outcome, string) {
	got, err := strconv.Atoi(c.Input)
	if err != nil {
		return AssertionFailure, err.Error()
	}
	if got != c.Want {
		return AssertionFailure, fmt.Sprintf("got %d; want %d", got, c.Want)
	}
	return Pass, "matched expected result"
}

type testExecution struct {
	Spec    executor.Spec
	Status  executor.Status
	Request Request
}

type matrixRunner struct {
	mu      sync.Mutex
	records map[string]testExecution
	blobs   artifact.Store
}

func (r *matrixRunner) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	r.mu.Lock()
	defer r.mu.Unlock()
	id := strings.TrimPrefix(req.URL.Path, "/executions/")
	if !executor.ValidID(id) {
		w.WriteHeader(400)
		return
	}
	old, exists := r.records[id]
	switch req.Method {
	case http.MethodPut:
		var spec executor.Spec
		if json.NewDecoder(req.Body).Decode(&spec) != nil || spec.ID != id || spec.Kind != "regression-check" || spec.Validate() != nil {
			w.WriteHeader(400)
			return
		}
		if exists {
			if old.Spec.Parameter != spec.Parameter || !old.Spec.Deadline.Equal(spec.Deadline) {
				w.WriteHeader(409)
				return
			}
			json.NewEncoder(w).Encode(old.Status)
			return
		}
		var input Request
		if json.Unmarshal([]byte(spec.Parameter), &input) != nil || input.Revision == "" {
			w.WriteHeader(400)
			return
		}
		m := input.Case
		outcome, detail := parseCheck(m.Case)
		if m.Case.ID == "transient" && m.Environment == "linux" && m.Attempt == 1 {
			outcome, detail = InfrastructureFailure, "fixture service unavailable"
		}
		if m.Case.ID == "unavailable" {
			outcome, detail = InfrastructureFailure, "fixture persistent outage"
		}
		raw, err := json.Marshal(Evidence{ExecutionID: id, Outcome: outcome, Detail: detail})
		if err != nil {
			w.WriteHeader(500)
			return
		}
		ref, err := r.blobs.Put(req.Context(), bytes.NewReader(raw), "application/json")
		if err != nil {
			w.WriteHeader(500)
			return
		}
		status := executor.Status{ID: id, State: executor.Succeeded, Output: []artifact.Ref{ref}}
		r.records[id] = testExecution{spec, status, input}
		json.NewEncoder(w).Encode(status)
	case http.MethodGet:
		if !exists {
			w.WriteHeader(404)
			return
		}
		json.NewEncoder(w).Encode(old.Status)
	default:
		w.WriteHeader(405)
	}
}

func serveRunner(handler http.Handler) (string, func(), error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", nil, err
	}
	server := &http.Server{Handler: handler, ReadHeaderTimeout: 5 * time.Second}
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = server.Serve(listener)
	}()
	return "http://" + listener.Addr().String(), func() {
		_ = server.Close()
		<-done
	}, nil
}
