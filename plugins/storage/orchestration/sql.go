package orchestration

import . "github.com/liangyt123/stepharbor/src/orchestration"

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"time"

	recordcodec "github.com/liangyt123/stepharbor/plugins/codec/record"
	gormqueue "github.com/liangyt123/stepharbor/plugins/storage/gorm"
	"github.com/liangyt123/stepharbor/src/queue"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type SQL struct {
	base          gormqueue.Store
	groups        string
	children      string
	results       string
	jobs          string
	cancellations string
	batchKind     string
	batchVersion  string
}

type groupRow struct {
	ID         string    `gorm:"primaryKey;size:64"`
	ParentID   string    `gorm:"size:128;index;not null"`
	Deadline   time.Time `gorm:"not null"`
	Expected   int       `gorm:"not null"`
	Finished   int       `gorm:"not null"`
	Policy     int       `gorm:"not null;default:0"`
	Quorum     int       `gorm:"not null;default:0"`
	Successes  int       `gorm:"not null;default:0"`
	DecisionAt int       `gorm:"not null;default:0"`
	Satisfied  bool      `gorm:"not null;default:false"`
	Leased     bool      `gorm:"not null;default:false"`
	Revision   int64     `gorm:"not null;default:0"`
}

type childRow struct {
	ID         string `gorm:"primaryKey;size:128"`
	GroupID    string `gorm:"size:64;index;not null"`
	Position   int    `gorm:"not null"`
	Sequence   int    `gorm:"not null;default:0"`
	Terminal   bool   `gorm:"not null"`
	Failed     bool   `gorm:"not null"`
	Cancelled  bool   `gorm:"not null;default:false"`
	Error      string `gorm:"type:text"`
	Payload    []byte // legacy prototype receipts; new completions never populate this
	ResultSize int    `gorm:"not null;default:0"`
	Job        []byte
	Attempts   int `gorm:"not null;default:0"`
	RetryAt    *time.Time
}

var safePrefix = regexp.MustCompile("^[a-zA-Z_][a-zA-Z0-9_]{0,39}$")
var _ Store = (*SQL)(nil)

func NewSQL(base gormqueue.Store, prefix string) (*SQL, error) {
	if base.DB == nil || !safePrefix.MatchString(prefix) {
		return nil, errors.New("orchestration: invalid SQL store or prefix")
	}
	groups, children := prefix+"_groups", prefix+"_children"
	cancellations := prefix + "_cancellations"
	// Resolve the same defaults as the base adapter, and validate all names
	// before constructing any query.
	names := base.Tables
	if names.Jobs == "" {
		names.Jobs = "workflow_jobs"
	}
	stem := strings.TrimSuffix(names.Jobs, "_jobs")
	if names.Events == "" {
		names.Events = stem + "_events"
	}
	if names.Results == "" {
		names.Results = stem + "_results"
	}
	if names.Outbox == "" {
		names.Outbox = stem + "_outbox"
	}
	if _, err := base.WithTables(names); err != nil {
		return nil, err
	}
	for _, name := range []string{names.Jobs, names.Events, names.Results, names.Outbox} {
		if name == groups || name == children || name == cancellations {
			return nil, errors.New("orchestration: table collision")
		}
	}
	return &SQL{base: base, groups: groups, children: children, results: names.Results, jobs: names.Jobs, cancellations: cancellations}, nil
}

func (s *SQL) EnsureTables(ctx context.Context) error {
	if err := s.base.EnsureTables(ctx); err != nil {
		return err
	}
	db := s.base.DB.WithContext(ctx)
	if err := db.Table(s.groups).AutoMigrate(&groupRow{}); err != nil {
		return err
	}
	if err := db.Table(s.children).AutoMigrate(&childRow{}); err != nil {
		return err
	}
	return db.Table(s.cancellations).AutoMigrate(&treeCancellation{})
}

// Spawn is called ONLY from the parent's fenced Wait transition effect.
// Group, membership, parent checkpoint and children commit or roll back
// together. Duplicate attempts cannot create duplicate groups or children.
func (s *SQL) SpawnTransition(g Group, jobs []queue.Job) SpawnPlan {
	return SpawnPlan{Effect: SpawnEffect(s, g, jobs)}
}

func (s *SQL) Spawn(transaction queue.Transaction, g Group, jobs []queue.Job) error {
	tx, ok := transaction.(*gorm.DB)
	if !ok || tx == nil || !ValidGroupID(g.ID) || g.ParentID == "" || len(g.ParentID) > 128 || g.Deadline.IsZero() || len(jobs) < 1 || len(jobs) > MaxChildren {
		return errors.New("orchestration: invalid spawn")
	}
	for i, j := range jobs {
		if j.ID != g.ChildID(i) || j.ID == g.ParentID {
			return errors.New("orchestration: invalid child identity")
		}
	}
	threshold, err := queue.JoinThreshold(g.Policy, g.Quorum, len(jobs))
	if err != nil {
		return err
	}
	leased := s.batchKind != "" && g.Policy == WaitAll
	if err := tx.Table(s.groups).Create(&groupRow{ID: g.ID, ParentID: g.ParentID, Deadline: g.Deadline, Expected: len(jobs), Policy: int(g.Policy), Quorum: threshold, Leased: leased}).Error; err != nil {
		return err
	}
	members := make([]childRow, len(jobs))
	for i, j := range jobs {
		members[i] = childRow{ID: j.ID, GroupID: g.ID, Position: i}
		if leased {
			if j.Kind == s.batchKind || !strings.HasPrefix(j.Kind, strings.TrimSuffix(s.batchKind, "~join-run")) || j.Version != s.batchVersion || j.Subject == "" || j.ReadyAt.IsZero() {
				return errors.New("orchestration: invalid leased child route")
			}
			var err error
			members[i].Job, err = (recordcodec.RecordOptions{}).Marshal(j)
			if err != nil {
				return err
			}
		}
	}
	if err := tx.Table(s.children).CreateInBatches(&members, 100).Error; err != nil {
		return err
	}
	if leased {
		return s.base.Enqueue(tx.Statement.Context, tx, queue.Job{ID: batchJobID(g.ID), Subject: g.ID, Kind: s.batchKind,
			Version: s.batchVersion, Payload: []byte{}, ReadyAt: time.Now()})
	}
	return s.base.EnqueueBatch(tx.Statement.Context, tx, jobs)
}

// Results does not consume a worker while children execute. Call it when
// the parent receives the join event. Terminal rows are immutable.
func (s *SQL) Results(ctx context.Context, g Group) ([]ChildResult, error) {
	db := s.base.DB.WithContext(ctx)
	var group groupRow
	if err := db.Table(s.groups).Where("id = ? AND parent_id = ?", g.ID, g.ParentID).Take(&group).Error; err != nil {
		return nil, err
	}
	if group.Finished != group.Expected {
		return nil, ErrPending
	}
	var rows []childRow
	if err := db.Table(s.children).Where("group_id = ?", g.ID).Order("position").Find(&rows).Error; err != nil {
		return nil, err
	}
	if len(rows) != group.Expected {
		return nil, errors.New("orchestration: inconsistent membership")
	}
	for i, row := range rows {
		if !row.Terminal || row.Position != i {
			return nil, errors.New("orchestration: inconsistent terminal state")
		}
	}
	return s.hydrate(db, rows)
}

func (s *SQL) terminal(tx *gorm.DB, id string, failed, cancelled bool, reason string, payload []byte) error {
	membership := tx.Table(s.children).Select("group_id").Where("id = ?", id)
	var group groupRow
	if err := tx.Table(s.groups).Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = (?)", membership).Take(&group).Error; err != nil {
		return err
	}
	return s.recordTerminals(tx, group, []terminalReceipt{{id: id, size: len(payload)}}, failed, cancelled, reason)
}

func (s *SQL) wake(tx *gorm.DB, group groupRow) error {
	// EmitEvent locks the parent row and wakes its existing durable Wait.
	// A late completion still records the child result; it must not resurrect
	// a timed-out/terminal parent, nor roll back the child.
	if !time.Now().Before(group.Deadline) {
		return nil
	}
	payloadEvent := []byte("join-ready")
	if group.Policy == int(WaitAll) {
		payloadEvent = []byte("all-terminal")
	}
	err := s.base.EmitEvent(tx.Statement.Context, tx, group.ParentID, "join:"+group.ID, payloadEvent)
	if errors.Is(err, gormqueue.ErrEventLate) || errors.Is(err, gormqueue.ErrEventClosed) {
		return nil
	}
	return err
}

// wakeProgress writes the receipt notification in the same transaction as
// terminal accounting. EmitEvent accepts early delivery and serializes with
// the parent's fenced Wait. Cursor-specific keys never reuse a prior event.
func (s *SQL) wakeProgress(tx *gorm.DB, group groupRow, finished int) error {
	if !time.Now().Before(group.Deadline) {
		return nil
	}
	for cursor := group.Finished; cursor < finished; cursor++ {
		err := s.base.EmitEvent(tx.Statement.Context, tx, group.ParentID, ProgressKey(group.ID, cursor), []byte("join-progress"))
		if errors.Is(err, gormqueue.ErrEventClosed) || errors.Is(err, gormqueue.ErrEventLate) {
			return nil
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// ChildStore is intentionally opt-in and must only serve spawned child jobs.
// Ordinary workers continue using the original queue store without any new
// queries or tables. The child terminal receipt shares its fenced transaction.
type ChildStore struct {
	childQueue
	base gormqueue.Store
	join *SQL
}

func (s *SQL) ChildStore() ChildStore { return ChildStore{childQueue: s.base, base: s.base, join: s} }

var _ queue.Store = ChildStore{}

func (s ChildStore) Apply(ctx context.Context, job queue.Job, change queue.Transition) error {
	if !change.Complete || isBatchJob(job) {
		return s.base.Apply(ctx, job, change)
	}
	composed, err := change.WithTerminalEffect(func(tx queue.Transaction) error {
		db, ok := tx.(*gorm.DB)
		if !ok || db == nil {
			return errors.New("orchestration: invalid child transaction")
		}
		return s.join.terminal(db, job.ID, false, false, "", change.Result)
	})
	if err != nil {
		return err
	}
	return s.base.Apply(ctx, job, composed)
}
func (s ChildStore) Fail(ctx context.Context, job queue.Job, cause error) error {
	if cause == nil {
		return errors.New("orchestration: failure cause required")
	}
	reason := cause.Error()
	if len(reason) > 2048 {
		reason = reason[:2048]
	}
	return s.base.FailWithEffect(ctx, job, cause, func(tx queue.Transaction) error {
		db, ok := tx.(*gorm.DB)
		if !ok {
			return errors.New("orchestration: invalid child transaction")
		}
		if isBatchJob(job) {
			_, err := s.join.endBatch(db, job.Subject, true, false, reason)
			return err
		}
		return s.join.terminal(db, job.ID, true, false, reason, nil)
	})
}

var _ ScopeStore = (*SQL)(nil)

// Cancel revokes all unfinished direct children in one SQL transaction.
// Completion that commits first wins; stale leases cannot persist afterward.
func (s *SQL) Cancel(ctx context.Context, g Group, reason string) (int, error) {
	if !ValidGroupID(g.ID) || g.ParentID == "" || reason == "" || len(reason) > 2048 {
		return 0, errors.New("orchestration: invalid cancellation")
	}
	count := 0
	err := s.base.Transact(ctx, func(transaction queue.Transaction) error {
		tx, ok := transaction.(*gorm.DB)
		if !ok {
			return errors.New("orchestration: invalid transaction")
		}
		var group groupRow
		if err := tx.Table(s.groups).Where("id = ? AND parent_id = ?", g.ID, g.ParentID).Take(&group).Error; err != nil {
			return err
		}
		if group.Expected < 1 || group.Expected > MaxChildren {
			return errors.New("orchestration: invalid membership count")
		}
		if group.Leased {
			if _, err := s.base.CancelJobsInTransaction(tx, []string{batchJobID(g.ID)}, reason); err != nil {
				return err
			}
			var err error
			count, err = s.endBatch(tx, g.ID, true, true, reason)
			return err
		}
		ids := make([]string, group.Expected)
		for i := range ids {
			ids[i] = g.ChildID(i)
		}
		cancelled, err := s.base.CancelJobsInTransaction(tx, ids, reason)
		if err != nil {
			return err
		}
		// Current read: MySQL repeatable-read must not inspect a stale
		// snapshot after waiting for concurrent terminal transactions.
		if err := tx.Table(s.groups).Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", g.ID).Take(&group).Error; err != nil {
			return err
		}
		if group.Finished+len(cancelled) != group.Expected {
			return errors.New("orchestration: child terminal receipt missing")
		}
		if len(cancelled) == 0 {
			return nil
		}
		// All member job rows are already locked. Serialize with terminal
		// commits by holding the group lock, then allocate deterministic
		// sequence numbers in spawn order. Each bounded CASE update
		// records many receipts without rereading the group.
		pending := make(map[string]bool, len(cancelled))
		for _, id := range cancelled {
			pending[id] = true
		}
		// Match Redis: cancellation is ordered by original spawn index.
		cancelled = cancelled[:0]
		for _, id := range ids {
			if pending[id] {
				cancelled = append(cancelled, id)
			}
		}
		receipts := make([]terminalReceipt, len(cancelled))
		for i, id := range cancelled {
			receipts[i] = terminalReceipt{id: id}
		}
		if err := s.recordTerminals(tx, group, receipts, true, true, reason); err != nil {
			return err
		}
		count = len(cancelled)
		return nil
	})
	if err != nil {
		return 0, err
	}
	return count, nil
}

var _ DecisionReader = (*SQL)(nil)

func (s *SQL) Decision(ctx context.Context, g Group) (Decision, error) {
	db := s.base.DB.WithContext(ctx)
	var group groupRow
	if err := db.Table(s.groups).Where("id = ? AND parent_id = ?", g.ID, g.ParentID).Take(&group).Error; err != nil {
		return Decision{}, err
	}
	if group.DecisionAt == 0 {
		return Decision{}, ErrPending
	}
	var rows []childRow
	if err := db.Table(s.children).Where("group_id = ? AND terminal = ? AND sequence > ? AND sequence <= ?", g.ID, true, 0, group.DecisionAt).Order("position").Find(&rows).Error; err != nil {
		return Decision{}, err
	}
	if len(rows) != group.DecisionAt {
		return Decision{}, errors.New("orchestration: inconsistent decision snapshot")
	}
	receipts, err := s.hydrate(db, rows)
	if err != nil {
		return Decision{}, err
	}
	return Decision{Satisfied: group.Satisfied, Receipts: receipts}, nil
}

var _ ReceiptReader = (*SQL)(nil)

// ReceiptsAfter reads a bounded high-water mark followed by immutable rows.
// Concurrent completions beyond the high-water mark belong to the next page.
func (s *SQL) ReceiptsAfter(ctx context.Context, g Group, after int) (ReceiptPage, error) {
	if after < 0 || after > MaxChildren || !ValidGroupID(g.ID) || g.ParentID == "" {
		return ReceiptPage{}, errors.New("orchestration: invalid receipt cursor")
	}
	db := s.base.DB.WithContext(ctx)
	var group groupRow
	if err := db.Table(s.groups).Where("id = ? AND parent_id = ?", g.ID, g.ParentID).Take(&group).Error; err != nil {
		return ReceiptPage{}, err
	}
	if group.Expected < 1 || group.Expected > MaxChildren || group.Finished < after || group.Finished > group.Expected {
		return ReceiptPage{}, errors.New("orchestration: invalid receipt watermark")
	}
	page := ReceiptPage{Cursor: group.Finished, Finished: group.Finished == group.Expected}
	if after == page.Cursor {
		return page, nil
	}
	var rows []childRow
	if err := db.Table(s.children).Where("group_id = ? AND terminal = ? AND sequence > ? AND sequence <= ?", g.ID, true, after, page.Cursor).Order("sequence").Find(&rows).Error; err != nil {
		return ReceiptPage{}, err
	}
	if len(rows) != page.Cursor-after {
		return ReceiptPage{}, errors.New("orchestration: incomplete receipt page")
	}
	for i, row := range rows {
		if row.Sequence != after+i+1 || row.Position < 0 || row.Position >= group.Expected || row.ID != g.ChildID(row.Position) {
			return ReceiptPage{}, errors.New("orchestration: inconsistent receipt sequence")
		}
	}
	receipts, err := s.hydrate(db, rows)
	if err != nil {
		return ReceiptPage{}, err
	}
	page.Receipts = receipts
	return page, nil
}

// RenewBatch only renews fences; it does not commit terminal transitions.

// hydrate reads canonical results in bounded batches, not one query per
// child. The result length distinguishes legitimate empty results from
// missing/corrupt retained data. Old prototype receipts remain readable.
type storedResult struct {
	JobID   string
	Payload []byte
}

func (s *SQL) hydrate(db *gorm.DB, rows []childRow) ([]ChildResult, error) {
	out := make([]ChildResult, len(rows))
	ids := make([]string, 0, len(rows))
	positions := make(map[string]int, len(rows))
	for i, row := range rows {
		out[i] = ChildResult{ID: row.ID, Index: row.Position, Failed: row.Failed, Cancelled: row.Cancelled, Error: row.Error, Payload: row.Payload}
		if row.ResultSize > 0 {
			if row.Failed || row.Cancelled {
				return nil, errors.New("orchestration: inconsistent result metadata")
			}
			ids = append(ids, row.ID)
			positions[row.ID] = i
		}
	}
	for start := 0; start < len(ids); start += 200 {
		end := min(start+200, len(ids))
		var data []storedResult
		if err := db.Table(s.results).Select("job_id", "payload").Where("job_id IN ?", ids[start:end]).Find(&data).Error; err != nil {
			return nil, err
		}
		if len(data) != end-start {
			return nil, errors.New("orchestration: canonical result missing")
		}
		for _, v := range data {
			i, ok := positions[v.JobID]
			if !ok || len(v.Payload) != rows[i].ResultSize {
				return nil, errors.New("orchestration: canonical result size mismatch")
			}
			out[i].Payload = v.Payload
		}
	}
	return out, nil
}

// Next-only continuation is safe: no terminal receipt is due until Apply
// or Fail. The base adapter validates that each transition selects Next
// and preserves the same fenced continuation and effect semantics.
func (s ChildStore) SupportsContinuation() bool { return s.base.SupportsContinuation() }
func (s ChildStore) Advance(ctx context.Context, j queue.Job, t queue.Transition, lease time.Duration) (queue.Job, error) {
	return s.base.Advance(ctx, j, t, lease)
}
func (s ChildStore) AdvanceBatch(ctx context.Context, items []queue.ApplyItem, lease time.Duration) []queue.AdvanceResult {
	return s.base.AdvanceBatch(ctx, items, lease)
}
func (s ChildStore) HasReady(ctx context.Context, kind, version string) (bool, error) {
	return s.base.HasReady(ctx, kind, version)
}
func (s ChildStore) OutboxEnabled() bool { return s.base.OutboxEnabled() }
func (s ChildStore) ClaimOutbox(ctx context.Context, limit int, lease time.Duration) ([]queue.OutboxMessage, error) {
	return s.base.ClaimOutbox(ctx, limit, lease)
}
func (s ChildStore) AckOutbox(ctx context.Context, m queue.OutboxMessage) error {
	return s.base.AckOutbox(ctx, m)
}

var (
	_ queue.ContinuationStore = ChildStore{}
	_ queue.BatchAdvancer     = ChildStore{}
	_ queue.ReadyProbe        = ChildStore{}
	_ queue.OutboxStatus      = ChildStore{}
	_ queue.OutboxStore       = ChildStore{}
)

// listTreeGroups reads one ordered page of lineage after the parent is fenced.
func (s *SQL) listTreeGroups(ctx context.Context, parent, after string) ([]treeGroup, error) {
	var rows []treeGroup
	err := s.base.DB.WithContext(ctx).Table(s.groups).
		Select("id", "expected", "leased AS leaves").Where("parent_id = ? AND id > ?", parent, after).
		Order("id").Limit(treePageSize).Find(&rows).Error
	return rows, err
}
