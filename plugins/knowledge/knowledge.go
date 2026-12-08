// Package knowledge defines scoped, append-only knowledge storage.
package knowledge

import (
	"context"
	"encoding/json"
	"fmt"
)

const MaxPayload = 64 << 10

// Store provides snapshot reads and atomic updates. Callbacks must not
// reenter the store, retain the transaction, or perform external effects.
type Store interface {
	View(context.Context, func(Tx) error) error
	Update(context.Context, func(Tx) error) error
	Close() error
}

// Tx inserts first-write-wins records and returns bounded exact-group
// results ordered by priority DESC, ID ASC, group ASC.
type Tx interface {
	Insert(context.Context, string, string, RawRecord) error
	List(context.Context, string, string, []string, int) ([]RawRecord, error)
}

type RawRecord struct {
	Group, ID string
	Priority  int
	Payload   []byte
}

type Record[T any] struct {
	Group, ID string
	Priority  int
	Value     T
}

func ValidateInsert(catalog, scope string, row RawRecord) error {
	if catalog == "" || scope == "" || row.Group == "" || row.ID == "" {
		return fmt.Errorf("knowledge: incomplete record key")
	}
	if len(row.Payload) > MaxPayload {
		return fmt.Errorf("knowledge: payload exceeds limit")
	}
	return nil
}

func ValidateList(catalog, scope string, groups []string, limit int) error {
	if catalog == "" || scope == "" || len(groups) < 1 || len(groups) > 32 || limit < 1 || limit > 1000 {
		return fmt.Errorf("knowledge: invalid lookup bounds")
	}
	for _, group := range groups {
		if group == "" {
			return fmt.Errorf("knowledge: empty group")
		}
	}
	return nil
}

func Insert[T any](ctx context.Context, tx Tx, catalog, scope string, record Record[T]) error {
	if tx == nil {
		return fmt.Errorf("knowledge: transaction required")
	}
	payload, err := json.Marshal(record.Value)
	if err != nil {
		return err
	}
	row := RawRecord{Group: record.Group, ID: record.ID, Priority: record.Priority, Payload: payload}
	if err := ValidateInsert(catalog, scope, row); err != nil {
		return err
	}
	return tx.Insert(ctx, catalog, scope, row)
}

func List[T any](ctx context.Context, tx Tx, catalog, scope string, groups []string, limit int) ([]Record[T], error) {
	if tx == nil {
		return nil, fmt.Errorf("knowledge: transaction required")
	}
	if err := ValidateList(catalog, scope, groups, limit); err != nil {
		return nil, err
	}
	rows, err := tx.List(ctx, catalog, scope, groups, limit)
	if err != nil {
		return nil, err
	}
	if len(rows) > limit {
		return nil, fmt.Errorf("knowledge: adapter exceeded limit")
	}
	var out []Record[T]
	for _, row := range rows {
		if len(row.Payload) > MaxPayload {
			return nil, fmt.Errorf("knowledge: stored payload exceeds limit")
		}
		record := Record[T]{Group: row.Group, ID: row.ID, Priority: row.Priority}
		if err := json.Unmarshal(row.Payload, &record.Value); err != nil {
			return nil, fmt.Errorf("knowledge: invalid stored payload: %w", err)
		}
		out = append(out, record)
	}
	return out, nil
}
