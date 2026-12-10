package gorm

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/liangyt123/stepharbor/internal/scenariotest"
	"github.com/liangyt123/stepharbor/src/queue"
)

func TestLoadResultsInCallerOrder(t *testing.T) {
	for _, backend := range []string{"sqlite", "postgres", "mysql"} {
		t.Run(backend, func(t *testing.T) {
			ctx := context.Background()
			db := scenariotest.Open(t, backend, "lookup_jobs", "lookup_events", "lookup_results")
			s := Store{DB: db, Tables: queue.TableNames{Jobs: "lookup_jobs"}}
			if err := s.EnsureTables(ctx); err != nil {
				t.Fatal(err)
			}
			rows := make([]resultRow, 20)
			ids := make([]string, 0, len(rows)+1)
			for i := range rows {
				id := fmt.Sprintf("dag:%02d", i)
				rows[i] = resultRow{JobID: id, Payload: []byte(id)}
			}
			if err := db.Table("lookup_results").Create(&rows).Error; err != nil {
				t.Fatal(err)
			}
			for i := len(rows) - 1; i >= 0; i-- {
				ids = append(ids, rows[i].JobID)
			}
			ids = append(ids, ids[0])
			calls := 0
			decode := func(i int, raw []byte) error {
				if i != calls || string(raw) != ids[i] {
					t.Fatalf("result %d returned %q at position %d", i, raw, calls)
				}
				calls++
				return nil
			}
			if err := s.LoadResults(ctx, ids, decode); err != nil || calls != len(ids) {
				t.Fatalf("read %d/%d results: %v", calls, len(ids), err)
			}
			ids[17] = "dag:missing"
			calls = 0
			if err := s.LoadResults(ctx, ids, decode); !errors.Is(err, queue.ErrResultPending) || calls != 17 {
				t.Fatalf("missing result: decoded %d results, err=%v", calls, err)
			}
		})
	}
}
