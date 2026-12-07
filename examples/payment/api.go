package main

import (
	"encoding/json"
	"errors"
	"net/http"

	"gorm.io/gorm"

	"github.com/liangyt123/stepharbor"
	"github.com/liangyt123/stepharbor/src/httpkit"
	"github.com/liangyt123/stepharbor/src/queue"
)

func (s *paymentService) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /payments", func(w http.ResponseWriter, r *http.Request) {
		var req paymentRequest
		if !decode(w, r, &req) {
			return
		}
		input := payment{ID: req.ID, Amount: req.Amount, Currency: req.Currency}
		if !validPayment(input) {
			admissionReply(w, req.ID, errInvalidRequest)
			return
		}
		admissionReply(w, req.ID, submitRequest(r.Context(), s.payments, req.ID, req, input))
	})
	mux.HandleFunc("GET /payments/{id}", resultHandler(s.payments))
	mux.HandleFunc("POST /refunds", func(w http.ResponseWriter, r *http.Request) {
		var req refundRequest
		if !decode(w, r, &req) {
			return
		}
		if req.OrderID == "" || req.Amount <= 0 {
			admissionReply(w, req.ID, errInvalidRequest)
			return
		}
		var order paymentRequest
		if err := s.db.WithContext(r.Context()).First(&order, "id = ?", req.OrderID).Error; err != nil {
			admissionReply(w, req.ID, err)
			return
		}
		admissionReply(w, req.ID, submitRequest(r.Context(), s.refunds, req.ID, req, refund{ID: req.ID, OrderID: req.OrderID, Amount: req.Amount}))
	})
	mux.HandleFunc("GET /refunds/{id}", resultHandler(s.refunds))
	mux.HandleFunc("POST /reconciliations", func(w http.ResponseWriter, r *http.Request) {
		var req reconciliationRequest
		if !decode(w, r, &req) {
			return
		}
		var order paymentRequest
		if err := s.db.WithContext(r.Context()).First(&order, "id = ?", req.OrderID).Error; err != nil {
			admissionReply(w, req.ID, err)
			return
		}
		input := payment{ID: order.ID, Amount: order.Amount, Currency: order.Currency}
		admissionReply(w, req.ID, submitRequest(r.Context(), s.reconcile, req.ID, req, input))
	})
	mux.HandleFunc("GET /reconciliations/{id}", resultHandler(s.reconcile))
	// Explicit simulated provider endpoint, not a production payment callback.
	mux.HandleFunc("POST /demo/channel/{id}/decision", func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Status string }
		if !decode(w, r, &req) {
			return
		}
		id := r.PathValue("id")
		p, err := s.channel.inspect(r.Context(), id)
		if err != nil {
			admissionReply(w, id, err)
			return
		}
		if err := s.channel.decide(r.Context(), id, req.Status); err != nil {
			http.Error(w, err.Error(), 409)
			return
		}
		// The channel decision persists independently. An expired callback is
		// not rolled back; the operator may submit a reconciliation request.
		err = s.payments.Signal(r.Context(), id, p.Key, []byte("changed"))
		jsonReply(w, 200, map[string]any{"status": req.Status, "callbackAccepted": err == nil})
	})
	return mux
}

func decode(w http.ResponseWriter, r *http.Request, value any) bool {
	if status, err := httpkit.DecodeJSON(w, r, 8192, value); err != nil {
		http.Error(w, err.Error(), status)
		return false
	}
	return true
}

func admissionReply(w http.ResponseWriter, id string, err error) {
	switch {
	case err == nil:
		jsonReply(w, 202, map[string]string{"id": id})
	case errors.Is(err, errInvalidRequest):
		http.Error(w, err.Error(), 400)
	case errors.Is(err, errConflict):
		http.Error(w, err.Error(), 409)
	case errors.Is(err, gorm.ErrRecordNotFound):
		http.Error(w, "request not found", 404)
	default:
		http.Error(w, "request unavailable", 500)
	}
}

func resultHandler[Q, R any](h *stepharbor.Handle[Q, R]) http.HandlerFunc {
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
			jsonReply(w, 200, map[string]any{"state": status.State, "result": result})
		case queue.JobFailed, queue.JobCancelled:
			jsonReply(w, 200, map[string]any{"state": status.State})
		default:
			jsonReply(w, 202, map[string]any{"state": status.State})
		}
	}
}

func jsonReply(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
