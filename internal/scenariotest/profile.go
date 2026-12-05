package scenariotest

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// sqlProfile captures client-observed statement time, including driver I/O,
// server execution and possible waits. It is not server CPU or lock time.
type sqlProfile struct {
	mu   sync.Mutex
	rows map[string]statement
}
type statement struct {
	Calls, Errors, Misses int64
	Total, Max            time.Duration
}

func (p *sqlProfile) LogMode(logger.LogLevel) logger.Interface      { return p }
func (p *sqlProfile) Info(context.Context, string, ...interface{})  {}
func (p *sqlProfile) Warn(context.Context, string, ...interface{})  {}
func (p *sqlProfile) Error(context.Context, string, ...interface{}) {}

// Keep placeholders, not bound parameter values.
func (p *sqlProfile) ParamsFilter(_ context.Context, query string, _ ...interface{}) (string, []interface{}) {
	return query, nil
}

func (p *sqlProfile) Trace(_ context.Context, begin time.Time, fc func() (string, int64), err error) {
	elapsed := time.Since(begin)
	query, _ := fc()
	query = strings.Join(strings.Fields(query), " ")
	if len(query) > 512 {
		query = query[:512] + "..."
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if _, ok := p.rows[query]; !ok && len(p.rows) >= 256 {
		query = "<other statements>"
	}
	s := p.rows[query]
	s.Calls++
	s.Total += elapsed
	if elapsed > s.Max {
		s.Max = elapsed
	}
	if errors.Is(err, gorm.ErrRecordNotFound) {
		s.Misses++
	} else if err != nil {
		s.Errors++
	}
	p.rows[query] = s
}

func (p *sqlProfile) report(t *testing.T, backend string, poolStart, poolEnd sql.DBStats) {
	p.mu.Lock()
	defer p.mu.Unlock()
	type entry struct {
		query string
		s     statement
	}
	all := make([]entry, 0, len(p.rows))
	var calls, errs, misses int64
	var elapsed time.Duration
	for q, s := range p.rows {
		all = append(all, entry{q, s})
		calls += s.Calls
		errs += s.Errors
		misses += s.Misses
		elapsed += s.Total
	}
	sort.Slice(all, func(i, j int) bool {
		if all[i].s.Total == all[j].s.Total {
			return all[i].query < all[j].query
		}
		return all[i].s.Total > all[j].s.Total
	})
	t.Logf("SQL_PROFILE backend=%s statements=%d errors=%d not_found=%d total_client_ms=%.3f pool_wait_count=%d pool_wait_ms=%.3f max_connections=%d",
		backend, calls, errs, misses, float64(elapsed)/float64(time.Millisecond), poolEnd.WaitCount-poolStart.WaitCount,
		float64(poolEnd.WaitDuration-poolStart.WaitDuration)/float64(time.Millisecond), poolEnd.MaxOpenConnections)
	for _, e := range all[:min(20, len(all))] {
		t.Logf("SQL_HOTSPOT calls=%d total_ms=%.3f mean_ms=%.3f max_ms=%.3f errors=%d not_found=%d query=%q",
			e.s.Calls, float64(e.s.Total)/float64(time.Millisecond), float64(e.s.Total)/float64(time.Millisecond)/float64(e.s.Calls),
			float64(e.s.Max)/float64(time.Millisecond), e.s.Errors, e.s.Misses, e.query)
	}
}

// Server counters are database-wide (Postgres) or server-wide (MySQL).
// They include setup, monitoring and other connections; they are not exact
// application transaction counts. Only used on dedicated test instances.
func serverCounters(ctx context.Context, db *sql.DB, backend string) (map[string]int64, error) {
	out := map[string]int64{}
	switch backend {
	case "postgres":
		var commits, rollbacks, deadlocks int64
		err := db.QueryRowContext(ctx, "SELECT xact_commit, xact_rollback, deadlocks FROM pg_stat_database WHERE datname = current_database()").Scan(&commits, &rollbacks, &deadlocks)
		if err != nil {
			return nil, err
		}
		out["xact_commit"], out["xact_rollback"], out["deadlocks"] = commits, rollbacks, deadlocks
	case "mysql":
		rows, err := db.QueryContext(ctx, "SHOW GLOBAL STATUS WHERE Variable_name IN ('Com_commit','Com_rollback','Innodb_row_lock_waits','Innodb_row_lock_time','Innodb_deadlocks')")
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		for rows.Next() {
			var k, v string
			if err := rows.Scan(&k, &v); err != nil {
				return nil, err
			}
			n, err := strconv.ParseInt(v, 10, 64)
			if err != nil {
				return nil, err
			}
			out[k] = n
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func startSQLProfile(t *testing.T, backend string, db *sql.DB, p *sqlProfile) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	before, err := serverCounters(ctx, db, backend)
	cancel()
	if err != nil {
		t.Logf("SQL_SERVER_COUNTERS unavailable: %v", err)
	}
	poolStart := db.Stats()
	// Sample actual PostgreSQL server wait events. Counts are observations,
	// not exact durations; short waits can fall between samples.
	stop := make(chan struct{})
	done := make(chan struct{})
	waits := map[string]int64{}
	samples := 0
	go func() {
		defer close(done)
		if backend != "postgres" {
			return
		}
		ticker := time.NewTicker(100 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case <-ticker.C:
				ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
				rows, err := db.QueryContext(ctx, "SELECT coalesce(wait_event_type,'CPU/unknown'), coalesce(wait_event,''), count(*) FROM pg_stat_activity WHERE datname=current_database() AND pid<>pg_backend_pid() AND state='active' GROUP BY 1,2")
				if err == nil {
					samples++
					for rows.Next() {
						var typ, event string
						var n int64
						if rows.Scan(&typ, &event, &n) == nil {
							waits[typ+"/"+event] += n
						}
					}
					rows.Close()
				}
				cancel()
			}
		}
	}()
	t.Cleanup(func() {
		close(stop)
		<-done
		p.report(t, backend, poolStart, db.Stats())
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		after, err := serverCounters(ctx, db, backend)
		if err != nil {
			t.Logf("SQL_SERVER_COUNTERS unavailable: %v", err)
			return
		}
		var values []string
		for k, v := range after {
			if prev, ok := before[k]; ok {
				values = append(values, fmt.Sprintf("%s=%d", k, v-prev))
			}
		}
		sort.Strings(values)
		if len(values) > 0 {
			t.Logf("SQL_SERVER_COUNTERS backend=%s scope=database_or_server %s", backend, strings.Join(values, " "))
		}
		if backend == "postgres" {
			var counts []string
			for k, v := range waits {
				counts = append(counts, fmt.Sprintf("%s=%d", k, v))
			}
			sort.Strings(counts)
			t.Logf("SQL_WAIT_SAMPLES backend=postgres samples=%d active_session_observations=%s", samples, strings.Join(counts, " "))
		}
	})
}
