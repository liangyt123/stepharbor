package stepharbor_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/liangyt123/stepharbor"
	store "github.com/liangyt123/stepharbor/plugins/storage/gorm"
	"github.com/liangyt123/stepharbor/plugins/storage/preset"
	"github.com/liangyt123/stepharbor/plugins/workflow"
	"github.com/liangyt123/stepharbor/src/dag"
	"github.com/liangyt123/stepharbor/src/worker"
	sqliteDriver "github.com/libtnb/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

const effectRun = "job-42"
const effectCrash = 73
const effectDirEnv = "STEPHARBOR_EFFECT_LOSS_DIR"
const effectURLEnv = "STEPHARBOR_EFFECT_LOSS_URL"

// This receiver remains up while the worker dies. In its own critical section it
// records the operation key and applies the effect *before* dropping the response.
// A real service would need durable atomic storage for both the key and its effect.
type effectSink struct {
	mu                sync.Mutex
	dedup             bool
	requests, applied []string
}

func (s *effectSink) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	key, err := io.ReadAll(io.LimitReader(r.Body, 256))
	if err != nil || r.Method != http.MethodPost || string(key) != effectRun+"/apply" {
		http.Error(w, "invalid effect", http.StatusBadRequest)
		return
	}
	s.mu.Lock()
	s.requests = append(s.requests, string(key))
	if !s.dedup || !slices.Contains(s.applied, string(key)) {
		s.applied = append(s.applied, string(key))
	}
	drop := len(s.requests) == 1
	s.mu.Unlock()
	if drop {
		// Do not send HTTP headers or a success body. This is a real lost reply.
		conn, _, err := http.NewResponseController(w).Hijack()
		if err == nil {
			_ = conn.Close()
		}
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *effectSink) check(t *testing.T, attempts, effects int) {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.requests) != attempts || len(s.applied) != effects {
		t.Fatalf("receiver: requests=%v applied=%v; want %d attempts, %d effects", s.requests, s.applied, attempts, effects)
	}
	t.Logf("receiver: requests=%v applied=%v", s.requests, s.applied)
}

// Exercise the application's public path: Submit once, lose the admission
// acknowledgement, kill the worker after the external effect, then reopen and
// Await the admitted run without resubmitting. The receiver policy is the only
// difference between the two cases; the framework does not promise exactly-once I/O.
func TestDAGColdRecoveryAfterEffectAckLoss(t *testing.T) {
	for _, tc := range []struct {
		name    string
		dedup   bool
		effects int
	}{
		{"without_receiver_dedup", false, 2}, {"with_receiver_dedup", true, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
			defer cancel()
			if dir := os.Getenv(effectDirEnv); dir != "" {
				runEffectWorker(t, ctx, dir, os.Getenv(effectURLEnv), true)
				t.Fatal("worker returned instead of exiting at the lost reply")
			}
			dir := t.TempDir()
			sink := &effectSink{dedup: tc.dedup}
			server := httptest.NewServer(sink)
			defer server.Close()
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestDAGColdRecoveryAfterEffectAckLoss$/^"+tc.name+"$")
			cmd.Env = append(os.Environ(), effectDirEnv+"="+dir, effectURLEnv+"="+server.URL)
			output, err := cmd.CombinedOutput()
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != effectCrash {
				t.Fatalf("expected worker exit %d after lost effect response, got %v: %s", effectCrash, err, output)
			}
			sink.check(t, 1, 1)
			runEffectWorker(t, ctx, dir, server.URL, false)
			sink.check(t, 2, tc.effects)
			b, err := os.ReadFile(filepath.Join(dir, "prepared"))
			must(t, err)
			if string(b) != "initial\n" {
				t.Fatalf("completed prepare was rerun: %q", b)
			}
		})
	}
}

type effectInput struct{ Operation string }

type effectAdmission struct {
	RunID  string `gorm:"primaryKey"`
	Digest string
}

func runEffectWorker(t *testing.T, ctx context.Context, dir, url string, initial bool) {
	t.Helper()
	db, err := gorm.Open(sqliteDriver.Open(filepath.Join(dir, "queue.db")+"?_pragma=busy_timeout(5000)"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	must(t, err)
	sql, err := db.DB()
	must(t, err)
	defer sql.Close()
	sql.SetMaxOpenConns(1)
	if initial {
		must(t, db.AutoMigrate(&effectAdmission{}))
	}
	cfg := preset.SQL(store.Store{DB: db}, "effect_loss", preset.WithWorkers(1))
	cfg.ConfigureWorker = func(_ stepharbor.WorkerInfo, w *worker.Config) error {
		w.Timeout = 3 * time.Second
		w.Lease = 4 * time.Second
		return nil
	}
	app, err := stepharbor.Open(ctx, cfg)
	must(t, err)
	defer app.Close()
	reg := workflow.NewRegistry()
	ready := make(chan struct{}) // The initial worker cannot run before admission acknowledgement loss.
	prepare := func(ctx context.Context, raw json.RawMessage, _ []dag.Parent[workflow.Result]) (json.RawMessage, error) {
		select {
		case <-ready:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		f, err := os.OpenFile(filepath.Join(dir, "prepared"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
		if err != nil {
			return nil, err
		}
		phase := "recovered"
		if initial {
			phase = "initial"
		}
		_, err = fmt.Fprintln(f, phase)
		if closeErr := f.Close(); err == nil {
			err = closeErr
		}
		return raw, err
	}
	apply := func(ctx context.Context, raw json.RawMessage, p []dag.Parent[workflow.Result]) (json.RawMessage, error) {
		if len(p) != 1 || string(p[0].Value.Output) != `{"N":7}` {
			return nil, fmt.Errorf("wrong prepare checkpoint: %v", p)
		}
		var key effectInput
		if err := json.Unmarshal(raw, &key); err != nil {
			return nil, err
		}
		// A stable key from immutable admitted input, never from a retry counter.
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, strings.NewReader(key.Operation))
		if err != nil {
			return nil, err
		}
		resp, err := http.DefaultClient.Do(req)
		if initial && errors.Is(err, io.EOF) {
			os.Exit(effectCrash)
		}
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusNoContent {
			return nil, fmt.Errorf("receiver HTTP %d", resp.StatusCode)
		}
		return json.RawMessage(`{"N":8}`), nil
	}
	for _, cap := range []workflow.Capability{
		{Name: "prepare", Version: "1", Description: "Checkpoint before effect", InputSchema: json.RawMessage(`{"type":"object","required":["N"]}`), Validate: func(raw json.RawMessage) error { var n struct{ N int }; return json.Unmarshal(raw, &n) }, Execute: prepare},
		{Name: "apply", Version: "1", Description: "Send the admitted operation ID", InputSchema: json.RawMessage(`{"type":"object","required":["Operation"]}`), Validate: func(raw json.RawMessage) error { var s effectInput; return json.Unmarshal(raw, &s) }, Execute: apply},
	} {
		must(t, reg.Register(cap))
	}
	b, err := workflow.BindDAG(app, cfg.RecordCodec, "effect-gate", "1", dag.Limits{MaxNodes: 2, MaxParallel: 1}, reg)
	must(t, err)
	key, err := json.Marshal(effectInput{Operation: effectRun + "/apply"})
	must(t, err)
	compiled, err := b.Compile(workflow.Definition{ID: "effect", Version: "1", Nodes: []workflow.Node{
		{ID: "prepare", Capability: "prepare", CapabilityVersion: "1", Input: json.RawMessage(`{"N":7}`)},
		{ID: "apply", Capability: "apply", CapabilityVersion: "1", Input: key, DependsOn: []string{"prepare"}},
	}})
	must(t, err)
	receipt := effectAdmission{RunID: b.Handle.RunID(effectRun), Digest: compiled.Digest}
	if initial {
		must(t, app.Start(ctx))
		lost := errors.New("admission committed, caller received no acknowledgement")
		submit := func() error {
			if err := b.Handle.Submit(ctx, effectRun, compiled.Nodes, store.Write(func(tx *gorm.DB) error { return tx.Create(&receipt).Error })); err != nil {
				return err
			}
			return lost
		}
		if err := submit(); !errors.Is(err, lost) {
			t.Fatalf("expected ambiguous submit, got %v", err)
		}
	} else {
		var actual effectAdmission
		must(t, db.WithContext(ctx).Take(&actual, "run_id = ?", receipt.RunID).Error)
		if actual != receipt {
			t.Fatalf("admission mismatch: %+v != %+v", actual, receipt)
		}
		must(t, app.Start(ctx))
	}
	close(ready)
	result, err := b.Handle.Await(ctx, effectRun)
	must(t, err)
	if initial || !result.Done() || string(result.Values["apply"].Output) != `{"N":8}` {
		t.Fatalf("unexpected result: %+v", result)
	}
}
