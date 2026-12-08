package main

import (
	"context"
	"errors"

	recordcodec "github.com/liangyt123/stepharbor/plugins/codec/record"
	"github.com/liangyt123/stepharbor/src/workflow"
)

type refund struct {
	ID      string
	OrderID string
	Amount  int64
	Status  string
}

func refundPlan(p *provider) (*workflow.Plan[refund, refund], error) {
	return workflow.Flow(recordcodec.RecordOptions{}, "payment-refund", "1", func(s refund) refund { return s },
		workflow.Do("refund", func(ctx context.Context, s refund) (workflow.Outcome[refund], error) {
			if s.ID == "" || s.OrderID == "" || s.Amount <= 0 {
				s.Status = "invalid"
				return workflow.Complete(s), nil
			}
			paid, err := p.inspect(ctx, s.OrderID)
			if err != nil {
				return workflow.Outcome[refund]{}, err
			}
			if paid.Status != "paid" {
				return workflow.Outcome[refund]{}, errors.New("payment not captured")
			}
			// External effect may be replayed if the local commit fails.
			// The separate provider ledger makes a repeated refund ID safe.
			if err := p.refund(ctx, s); err != nil {
				return workflow.Outcome[refund]{}, err
			}
			s.Status = "refunded"
			return workflow.Complete(s, workflow.GroupedEffectOption(postReceipt(ledgerEntry{
				ID: "refund:" + s.ID, OrderID: s.OrderID, Amount: -s.Amount, Currency: paid.Currency, Kind: "refund",
			}))), nil
		}),
	)
}
