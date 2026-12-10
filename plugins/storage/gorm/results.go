package gorm

import (
	"context"
	"errors"
	"slices"

	"gorm.io/gorm"

	"github.com/liangyt123/stepharbor/src/queue"
)

// LoadResults reads bounded batches by canonical job ID, invoking decode in
// caller order. A missing result stops the read with ErrResultPending.
func (s Store) LoadResults(ctx context.Context, ids []string, decode func(int, []byte) error) error {
	const resultsPerQuery = 16
	if s.DB == nil || decode == nil {
		return errors.New("queue gorm: invalid result lookup")
	}
	for _, id := range ids {
		if id == "" {
			return errors.New("queue gorm: invalid result lookup")
		}
	}
	tables, err := s.names()
	if err != nil {
		return err
	}
	offset := 0
	for batch := range slices.Chunk(ids, resultsPerQuery) {
		var rows []resultRow
		if err := s.DB.WithContext(ctx).Table(tables.Results).Select("job_id", "payload").
			Where("job_id IN ?", batch).Find(&rows).Error; err != nil {
			return err
		}
		payloads := make(map[string][]byte, len(rows))
		for _, row := range rows {
			payloads[row.JobID] = row.Payload
		}
		for i, id := range batch {
			payload, ok := payloads[id]
			if !ok {
				return errors.Join(queue.ErrResultPending, gorm.ErrRecordNotFound)
			}
			if err := decode(offset+i, payload); err != nil {
				return err
			}
		}
		offset += len(batch)
	}
	return nil
}
