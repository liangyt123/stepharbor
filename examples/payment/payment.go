package main

import (
	"context"
	"errors"
	"time"

	"stepharbor/src/workflow"
)

type payment struct {
	ID       string
	Amount   int64
	Currency string
	Status   string
}

func validPayment(s payment) bool {
	return s.ID != "" && s.Amount > 0 && s.Currency == "USD"
}

// A callback is only a wake-up hint. Always query the authoritative channel.
// An unknown outcome never becomes a decline and never causes a fresh charge.
func settle(ctx context.Context, p *provider, s payment) (workflow.Outcome[payment], error) {
	r, err := p.inspect(ctx, s.ID)
	if err != nil {
		return workflow.Outcome[payment]{}, err
	}
	if r.Amount != s.Amount || r.Currency != s.Currency {
		return workflow.Outcome[payment]{}, errors.New("channel payment identity mismatch")
	}
	s.Status = r.Status
	switch r.Status {
	case "paid":
		// Capture receipt and terminal workflow state commit in one transaction.
		return workflow.CompleteWithGroupedEffect(s, postReceipt(ledgerEntry{
			ID: "capture:" + s.ID, OrderID: s.ID, Amount: s.Amount, Currency: s.Currency, Kind: "capture",
		})), nil
	case "pending":
		s.Status = "unknown"
	}
	return workflow.Complete(s), nil
}

func paymentPlan(p *provider, timeout time.Duration) (*workflow.Plan[payment, payment], error) {
	return workflow.Build(workflow.Spec[payment, payment]{
		Name: "payment", Version: "1", Start: "validate",
		Result: func(s payment) payment { return s },
		Steps: map[string]workflow.Step[payment]{
			"validate": {Next: []string{"charge"}, Run: func(_ context.Context, _ workflow.StepContext, s payment) (workflow.Outcome[payment], error) {
				if !validPayment(s) {
					s.Status = "invalid"
					return workflow.Complete(s), nil
				}
				return workflow.GoTo(s, "charge"), nil
			}},
			"charge": {Async: &workflow.Async[payment]{
				Timeout: timeout,
				Start: func(ctx context.Context, _ workflow.StepContext, s payment, key string) error {
					// The same order and callback key identify a replayed request.
					return p.submit(ctx, s, key)
				},
				OnEvent: func(ctx context.Context, _ workflow.StepContext, s payment, _ []byte) (workflow.Outcome[payment], error) {
					return settle(ctx, p, s)
				},
				OnTimeout: func(ctx context.Context, _ workflow.StepContext, s payment) (workflow.Outcome[payment], error) {
					return settle(ctx, p, s)
				},
			}},
		},
	})
}

// A separate reconciliation job can resolve an earlier unknown result without
// changing that immutable result or calling the charge endpoint again.
func reconcilePlan(p *provider) (*workflow.Plan[payment, payment], error) {
	return workflow.Build(workflow.Spec[payment, payment]{
		Name: "payment-reconcile", Version: "1", Start: "inspect",
		Result: func(s payment) payment { return s },
		Steps: map[string]workflow.Step[payment]{
			"inspect": {Run: func(ctx context.Context, _ workflow.StepContext, s payment) (workflow.Outcome[payment], error) {
				return settle(ctx, p, s)
			}},
		},
	})
}
