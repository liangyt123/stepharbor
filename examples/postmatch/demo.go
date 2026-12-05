package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

func seedDemo(db *gorm.DB, memoryVersion int) error {
	people := []personaRow{
		{ID: "aria", Name: "Aria", OwnerID: "aria-owner", Active: true, Topic: "go", Interests: `["go"]`, Vector: "[1,0]", Norm: 1, Shard: "a"},
		{ID: "sam", Name: "Sam", OwnerID: "sam-owner", Active: true, Topic: "go", Interests: `["systems"]`, Vector: "[0,1]", Norm: 1, Shard: "b"},
	}
	memories := []memoryRow{
		{PersonaID: "aria", Version: memoryVersion, Ordinal: 1, Vector: "[1,0]"},
		{PersonaID: "sam", Version: memoryVersion, Ordinal: 1, Vector: "[0,1]"},
	}
	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&people).Error; err != nil {
			return err
		}
		return tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&memories).Error
	})
}

func newDemoProviders(callbackURL, callbackToken string) *httptest.Server {
	client := &http.Client{Timeout: 2 * time.Second}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /understand", func(w http.ResponseWriter, r *http.Request) {
		var s state
		if err := json.NewDecoder(r.Body).Decode(&s); err != nil {
			http.Error(w, "invalid post", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(understanding{Summary: s.Text, Tags: []string{"go"}, Vector: []float32{1, 0}})
	})
	mux.HandleFunc("POST /decide", func(w http.ResponseWriter, r *http.Request) {
		var s state
		if err := json.NewDecoder(r.Body).Decode(&s); err != nil {
			http.Error(w, "invalid candidates", http.StatusBadRequest)
			return
		}
		decisions := make([]decision, 0, len(s.Candidates))
		for _, candidate := range s.Candidates {
			decisions = append(decisions, decision{PersonaID: candidate.Value.ID, Action: "like"})
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(decisions)
	})
	mux.HandleFunc("POST /moderate/start", func(w http.ResponseWriter, r *http.Request) {
		var request reviewStart
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			http.Error(w, "invalid review", http.StatusBadRequest)
			return
		}
		event := struct {
			JobID   string     `json:"job_id"`
			Key     string     `json:"key"`
			Payload moderation `json:"payload"`
		}{request.JobID, request.EventKey, moderation{Allowed: !strings.Contains(strings.ToLower(request.State.Text), "[reject]")}}
		body, err := json.Marshal(event)
		if err != nil {
			http.Error(w, "invalid callback payload", http.StatusInternalServerError)
			return
		}
		callback, err := http.NewRequestWithContext(r.Context(), http.MethodPost, callbackURL, bytes.NewReader(body))
		if err != nil {
			http.Error(w, "invalid callback URL", http.StatusInternalServerError)
			return
		}
		callback.Header.Set("X-Callback-Token", callbackToken)
		callback.Header.Set("Content-Type", "application/json")
		reply, err := client.Do(callback)
		if err != nil {
			http.Error(w, "callback failed", http.StatusBadGateway)
			return
		}
		defer reply.Body.Close()
		if reply.StatusCode != http.StatusAccepted {
			http.Error(w, "callback rejected", http.StatusBadGateway)
			return
		}
		w.WriteHeader(http.StatusAccepted)
	})
	return httptest.NewServer(mux)
}
