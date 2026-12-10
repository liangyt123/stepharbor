// Package dagsql implements the independent DAG contract with three SQL tables
// and the existing GORM queue transaction. No additional worker is created.
package dagsql

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	codec "github.com/liangyt123/stepharbor/plugins/codec/record"
	gormqueue "github.com/liangyt123/stepharbor/plugins/storage/gorm"
	"github.com/liangyt123/stepharbor/src/dag"
	"github.com/liangyt123/stepharbor/src/dag/model"
	"github.com/liangyt123/stepharbor/src/queue"
)

type Store struct {
	base                gormqueue.Store
	runs, nodes, edges  string
	resultTable         string
	jobTable            string
	runKind, runVersion string
	results             *queue.Wakeup // shared by copies of the same Store
}

type runRow struct {
	ID          string `gorm:"primaryKey;size:128"`
	MaxNodes    int
	MaxParallel int
	Count       int
	InFlight    int
	Terminal    int
	Sealed      bool
	Leased      bool  `gorm:"not null;default:false"`
	Revision    int64 `gorm:"not null;default:0"`
}

type nodeRow struct {
	ID        string     `gorm:"primaryKey;size:128"`
	RunID     string     `gorm:"size:128;not null;index:,composite:dag_ready,priority:1;uniqueIndex:,composite:dag_position,priority:1"`
	NodeID    string     `gorm:"size:128;not null"`
	Status    dag.Status `gorm:"size:16;not null;index:,composite:dag_ready,priority:2"`
	Remaining int        `gorm:"not null;index:,composite:dag_ready,priority:3"`
	Position  int        `gorm:"not null;index:,composite:dag_ready,priority:4;uniqueIndex:,composite:dag_position,priority:2"`
	Job       []byte
	Error     string `gorm:"type:text"`
	Attempts  int    `gorm:"not null;default:0"`
	RetryAt   *time.Time
}

type edgeRow struct {
	ParentID string `gorm:"primaryKey;size:128"`
	ChildID  string `gorm:"primaryKey;size:128;index:,composite:dag_parents,priority:1"`
	Position int    `gorm:"not null;index:,composite:dag_parents,priority:2"`
}

var _ dag.Store = (*Store)(nil)

var prefixPattern = regexp.MustCompile("^[a-zA-Z_][a-zA-Z0-9_]{0,39}$")

const nodeBatchSize = 128

func New(base gormqueue.Store, prefix string) (*Store, error) {
	if base.DB == nil || base.EnableOutbox || !prefixPattern.MatchString(prefix) {
		return nil, errors.New("dag sql: invalid store, prefix or unsupported outbox")
	}
	s := &Store{
		base: base, runs: prefix + "_dag_runs", nodes: prefix + "_dag_nodes", edges: prefix + "_dag_edges",
		results: &queue.Wakeup{},
	}
	t := base.Tables
	if t.Jobs == "" {
		t.Jobs = "workflow_jobs"
	}
	stem := strings.TrimSuffix(t.Jobs, "_jobs")
	if t.Events == "" {
		t.Events = stem + "_events"
	}
	if t.Results == "" {
		t.Results = stem + "_results"
	}
	if t.Outbox == "" {
		t.Outbox = stem + "_outbox"
	}
	if _, err := base.WithTables(t); err != nil {
		return nil, err
	}
	for _, name := range []string{t.Jobs, t.Events, t.Results, t.Outbox} {
		if name == s.runs || name == s.nodes || name == s.edges {
			return nil, errors.New("dag sql: table collision")
		}
	}
	s.resultTable, s.jobTable = t.Results, t.Jobs
	return s, nil
}

func (s *Store) EnsureTables(ctx context.Context) error {
	if err := s.base.EnsureTables(ctx); err != nil {
		return err
	}
	db := s.base.DB.WithContext(ctx)
	if err := db.Table(s.runs).AutoMigrate(&runRow{}); err != nil {
		return err
	}
	if err := db.Table(s.nodes).AutoMigrate(&nodeRow{}); err != nil {
		return err
	}
	return db.Table(s.edges).AutoMigrate(&edgeRow{})
}

func (s *Store) Create(ctx context.Context, spec dag.GraphSpec, nodes []dag.NodeSpec) error {
	return s.CreateWithEffect(ctx, spec, nodes, nil)
}

// CreateWithEffect enlists database-only domain writes in the same graph
// admission transaction. Neither duplicate IDs nor failed graph validation
// may leave a committed domain record.
func (s *Store) CreateWithEffect(ctx context.Context, spec dag.GraphSpec, nodes []dag.NodeSpec, write func(queue.Transaction) error) error {
	if err := spec.Validate(); err != nil {
		return err
	}
	if err := model.ValidateNodes(spec.ID, nodes); err != nil {
		return err
	}
	return s.base.Transact(ctx, func(transaction queue.Transaction) error {
		tx := transaction.(*gorm.DB)
		if write != nil {
			if err := write(tx); err != nil {
				return err
			}
		}
		run := runRow{ID: spec.ID, MaxNodes: spec.MaxNodes, MaxParallel: spec.MaxParallel, Sealed: spec.Sealed, Leased: spec.Sealed && s.runKind != ""}
		result := tx.Table(s.runs).Clauses(clause.OnConflict{DoNothing: true}).Create(&run)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != 1 {
			return dag.ErrGraphExists
		}
		if err := s.append(tx, &run, nodes); err != nil {
			return err
		}
		if run.Leased {
			return s.base.Enqueue(ctx, tx, queue.Job{ID: runJobID(run.ID), Kind: s.runKind, Version: s.runVersion,
				Subject: run.ID, Payload: []byte{}, ReadyAt: time.Now()})
		}
		return nil
	})
}

func (s *Store) Append(ctx context.Context, id string, nodes []dag.NodeSpec) error {
	if err := model.ValidateNodes(id, nodes); err != nil {
		return err
	}
	return s.base.Transact(ctx, func(transaction queue.Transaction) error {
		tx := transaction.(*gorm.DB)
		run, err := s.lockRun(tx, id)
		if err != nil {
			return err
		}
		if run.Sealed {
			return dag.ErrGraphSealed
		}
		return s.append(tx, &run, nodes)
	})
}

func (s *Store) Seal(ctx context.Context, id string) error {
	if !model.ValidID(id) {
		return dag.ErrGraphAbsent
	}
	var done bool
	err := s.base.Transact(ctx, func(transaction queue.Transaction) error {
		tx := transaction.(*gorm.DB)
		run, err := s.lockRun(tx, id)
		if err != nil || run.Sealed {
			return err
		}
		done = run.Terminal == run.Count
		return tx.Table(s.runs).Where("id = ?", id).Update("sealed", true).Error
	})
	if err == nil && done {
		s.results.NotifyResult(id)
	}
	return err
}

// All writers serialize per graph. id is a graph ID or a scalar query of
// immutable node membership. SQLite needs a write lock before reading.
func (s *Store) lockRun(tx *gorm.DB, id any) (runRow, error) {
	var run runRow
	if tx.Dialector.Name() == "sqlite" {
		if err := tx.Table(s.runs).Where("id = ?", id).UpdateColumn("in_flight", gorm.Expr("in_flight")).Error; err != nil {
			return run, err
		}
	}
	err := tx.Table(s.runs).Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", id).Take(&run).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		err = dag.ErrGraphAbsent
	}
	return run, err
}

func (s *Store) append(tx *gorm.DB, run *runRow, specs []dag.NodeSpec) error {
	if len(specs) > run.MaxNodes-run.Count {
		return errors.New("dag sql: node budget exceeded")
	}
	parents, err := s.appendParents(tx, run, specs)
	if err != nil {
		return err
	}
	rows := make([]nodeRow, 0, len(specs))
	for i, spec := range specs {
		row := nodeRow{ID: spec.Job.ID, RunID: run.ID, NodeID: spec.ID, Status: dag.Pending, Position: run.Count + i}
		for _, p := range spec.Parents {
			parent := parents[p]
			switch parent.status {
			case "":
				return fmt.Errorf("dag sql: dependency %q not declared", p)
			case dag.Succeeded:
			case dag.Failed, dag.Cancelled, dag.Blocked:
				row.Status = dag.Blocked
				row.Error = "dependency did not succeed"
			default:
				row.Remaining++
			}
		}
		if row.Status == dag.Blocked {
			run.Terminal++
		} else {
			job, err := (codec.RecordOptions{}).Marshal(spec.Job)
			if err != nil {
				return err
			}
			row.Job = job
		}
		rows = append(rows, row)
		parents[spec.ID] = appendParent{jobID: row.ID, status: row.Status}
	}
	if err := tx.Table(s.nodes).CreateInBatches(&rows, nodeBatchSize).Error; err != nil {
		return err
	}
	if err := s.insertAppendEdges(tx, specs, parents); err != nil {
		return err
	}
	run.Count += len(rows)
	if run.Leased {
		return tx.Table(s.runs).Where("id = ?", run.ID).UpdateColumn("count", run.Count).Error
	}
	return s.dispatch(tx, run)
}

type appendParent struct {
	jobID  string
	status dag.Status
}

func (s *Store) appendParents(tx *gorm.DB, run *runRow, specs []dag.NodeSpec) (map[string]appendParent, error) {
	parents := make(map[string]appendParent, len(specs))
	if run.Count == 0 {
		return parents, nil
	}
	// Within this append, a node becomes a usable parent only after its row
	// is planned. Read each previously declared parent once.
	for _, spec := range specs {
		parents[spec.ID] = appendParent{}
	}
	var ids []string
	for _, spec := range specs {
		for _, parent := range spec.Parents {
			if _, seen := parents[parent]; seen {
				continue
			}
			parents[parent] = appendParent{}
			ids = append(ids, model.JobID(run.ID, parent))
		}
	}
	for batch := range slices.Chunk(ids, nodeBatchSize) {
		var rows []nodeRow
		// Use current reads under MySQL repeatable-read, as in releaseChildren.
		if err := tx.Table(s.nodes).Select("id", "node_id", "status").Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("run_id = ? AND id IN ?", run.ID, batch).Find(&rows).Error; err != nil {
			return nil, err
		}
		for _, row := range rows {
			parents[row.NodeID] = appendParent{jobID: row.ID, status: row.Status}
		}
	}
	return parents, nil
}

func (s *Store) insertAppendEdges(tx *gorm.DB, specs []dag.NodeSpec, parents map[string]appendParent) error {
	var edges []edgeRow
	for _, spec := range specs {
		for i, parent := range spec.Parents {
			edges = append(edges, edgeRow{ParentID: parents[parent].jobID, ChildID: spec.Job.ID, Position: i})
			if len(edges) == nodeBatchSize {
				if err := tx.Table(s.edges).Create(&edges).Error; err != nil {
					return err
				}
				edges = edges[:0]
			}
		}
	}
	if len(edges) != 0 {
		return tx.Table(s.edges).Create(&edges).Error
	}
	return nil
}

func (s *Store) dispatch(tx *gorm.DB, run *runRow) error {
	free := run.MaxParallel - run.InFlight
	if free < 0 {
		return errors.New("dag sql: invalid in-flight count")
	}
	if free > 0 && run.InFlight+run.Terminal < run.Count {
		var ready []nodeRow
		err := tx.Table(s.nodes).Clauses(clause.Locking{Strength: "UPDATE"}).Where("run_id = ? AND status = ? AND remaining = 0", run.ID, dag.Pending).Order("position").Limit(free).Find(&ready).Error
		if err != nil {
			return err
		}
		jobs := make([]queue.Job, 0, len(ready))
		ids := make([]string, 0, len(ready))
		for _, row := range ready {
			var job queue.Job
			if err := codec.UnmarshalRecord(row.Job, &job); err != nil {
				return err
			}
			if job.ID != row.ID {
				return errors.New("dag sql: invalid staged job identity")
			}
			jobs = append(jobs, job)
			ids = append(ids, row.ID)
		}
		for batch := range slices.Chunk(ids, nodeBatchSize) {
			result := tx.Table(s.nodes).Where("run_id = ? AND status = ? AND remaining = 0 AND id IN ?", run.ID, dag.Pending, batch).
				Updates(map[string]any{"status": dag.Queued, "job": nil})
			if result.Error != nil {
				return result.Error
			}
			if result.RowsAffected != int64(len(batch)) {
				return errors.New("dag sql: invalid pending transition")
			}
		}
		if len(jobs) > 0 {
			if err := s.base.EnqueueBatch(tx.Statement.Context, tx, jobs); err != nil {
				return err
			}
			run.InFlight += len(jobs)
		}
	}
	if run.Terminal+run.InFlight > run.Count || run.Terminal < 0 {
		return errors.New("dag sql: invalid graph counters")
	}
	return tx.Table(s.runs).Where("id = ?", run.ID).Updates(map[string]any{"count": run.Count, "in_flight": run.InFlight, "terminal": run.Terminal}).Error
}

// The caller holds the graph lock. Locking reads still matter under MySQL
// repeatable-read, where an append can commit while we wait for that lock.
func (s *Store) releaseChildren(tx *gorm.DB, runID string, parents []string) error {
	var ids []string
	if err := tx.Table(s.edges).Clauses(clause.Locking{Strength: "UPDATE"}).Where("parent_id IN ?", parents).
		Pluck("child_id", &ids).Error; err != nil {
		return err
	}
	if len(parents) == 1 || len(ids) < 2 {
		return s.decrementChildren(tx, runID, ids, 1)
	}
	counts := make(map[string]int, len(ids))
	for _, id := range ids {
		counts[id]++
	}
	byCount := make([][]string, len(parents)+1)
	for id, count := range counts {
		byCount[count] = append(byCount[count], id)
	}
	for count, children := range byCount {
		if err := s.decrementChildren(tx, runID, children, count); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) decrementChildren(tx *gorm.DB, runID string, ids []string, count int) error {
	for batch := range slices.Chunk(ids, nodeBatchSize) {
		var children []nodeRow
		if err := tx.Table(s.nodes).Select("id", "status", "remaining").Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("run_id = ? AND id IN ?", runID, batch).Find(&children).Error; err != nil {
			return err
		}
		if len(children) != len(batch) {
			return errors.New("dag sql: missing graph child")
		}
		eligible := batch[:0]
		for _, child := range children {
			if child.Status == dag.Blocked {
				continue
			}
			if child.Status != dag.Pending || child.Remaining < count {
				return errors.New("dag sql: inconsistent dependency state")
			}
			eligible = append(eligible, child.ID)
		}
		if len(eligible) != 0 {
			result := tx.Table(s.nodes).Where("run_id = ? AND status = ? AND remaining >= ? AND id IN ?", runID, dag.Pending, count, eligible).
				UpdateColumn("remaining", gorm.Expr("remaining - ?", count))
			if result.Error != nil {
				return result.Error
			}
			if result.RowsAffected != int64(len(eligible)) {
				return errors.New("dag sql: inconsistent dependency state")
			}
		}
	}
	return nil
}

func (s *Store) updatePending(tx *gorm.DB, id string, updates map[string]any) error {
	result := tx.Table(s.nodes).Where("id = ? AND status = ?", id, dag.Pending).Updates(updates)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return errors.New("dag sql: invalid pending transition")
	}
	return nil
}

// Called only as part of an accepted fenced queue completion/failure.
// The canonical result belongs to the ordinary queue result store.
func (s *Store) finish(tx *gorm.DB, id string, status dag.Status, reason string) (string, error) {
	membership := tx.Table(s.nodes).Select("run_id").Where("id = ?", id)
	run, err := s.lockRun(tx, gorm.Expr("(?)", membership))
	if errors.Is(err, dag.ErrGraphAbsent) {
		// Retain the distinction between a missing node and a missing run.
		if lookupErr := membership.Take(&nodeRow{}).Error; lookupErr != nil {
			return "", lookupErr
		}
	}
	if err != nil {
		return "", err
	}
	return s.finishNodes(tx, &run, []string{id}, status, reason)
}

// The queue transaction has already fenced every job in ids.
func (s *Store) finishNodes(tx *gorm.DB, run *runRow, ids []string, status dag.Status, reason string) (string, error) {
	result := tx.Table(s.nodes).Where("run_id = ? AND status = ? AND id IN ?", run.ID, dag.Queued, ids).Updates(map[string]any{"status": status, "error": reason})
	if result.Error != nil {
		return "", result.Error
	}
	if result.RowsAffected != int64(len(ids)) || run.InFlight < len(ids) {
		return "", errors.New("dag sql: invalid terminal transition")
	}
	run.InFlight -= len(ids)
	run.Terminal += len(ids)
	if status == dag.Succeeded {
		if err := s.releaseChildren(tx, run.ID, ids); err != nil {
			return "", err
		}
	} else if err := s.blockDescendants(tx, run, ids[0]); err != nil {
		return "", err
	}
	if err := s.dispatch(tx, run); err != nil {
		return "", err
	}
	if run.Sealed && run.Terminal == run.Count {
		return run.ID, nil
	}
	return "", nil
}

func (s *Store) blockDescendants(tx *gorm.DB, run *runRow, id string) error {
	// Failure visits reachable pending descendants once. Blocked nodes
	// cannot have a running descendant.
	// Current reads are required under MySQL repeatable-read: an append
	// may have committed new edges while we waited for the graph lock.
	todo := []string{id}
	for len(todo) > 0 {
		parent := todo[0]
		todo = todo[1:]
		var edges []edgeRow
		if err := tx.Table(s.edges).Clauses(clause.Locking{Strength: "UPDATE"}).Where("parent_id = ?", parent).Find(&edges).Error; err != nil {
			return err
		}
		for _, edge := range edges {
			var child nodeRow
			if err := tx.Table(s.nodes).Select("id", "status", "remaining").Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ? AND run_id = ?", edge.ChildID, run.ID).Take(&child).Error; err != nil {
				return err
			}
			if child.Status == dag.Blocked {
				continue
			}
			if child.Status != dag.Pending || child.Remaining < 1 {
				return errors.New("dag sql: inconsistent dependency state")
			}
			if err := s.updatePending(tx, child.ID, map[string]any{"status": dag.Blocked, "error": "dependency did not succeed", "job": nil}); err != nil {
				return err
			}
			run.Terminal++
			todo = append(todo, child.ID)
		}
	}
	return nil
}

// SnapshotIfDone polls committed counters without contending for the graph
// write lock. A sealed terminal run cannot acquire more nodes.
func (s *Store) SnapshotIfDone(ctx context.Context, id string) (dag.GraphSnapshot, bool, error) {
	if !model.ValidID(id) {
		return dag.GraphSnapshot{}, false, dag.ErrGraphAbsent
	}
	var run runRow
	err := s.base.DB.WithContext(ctx).Table(s.runs).Select("sealed", "count", "terminal").Where("id = ?", id).Take(&run).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		err = dag.ErrGraphAbsent
	}
	if err != nil || !run.Sealed || run.Terminal != run.Count {
		return dag.GraphSnapshot{}, false, err
	}
	snapshot, err := s.Snapshot(ctx, id)
	return snapshot, snapshot.Done(), err
}

// AwaitGraph wakes on local commits and polls for commits by other instances.
func (s *Store) AwaitGraph(ctx context.Context, id string) (dag.GraphSnapshot, error) {
	terminal, release := s.results.SubscribeResult(id)
	defer release()
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		snapshot, done, err := s.SnapshotIfDone(ctx, id)
		if err != nil || done {
			return snapshot, err
		}
		select {
		case <-ctx.Done():
			return dag.GraphSnapshot{}, ctx.Err()
		case <-terminal:
			terminal = nil
		case <-ticker.C:
		}
	}
}

func (s *Store) Snapshot(ctx context.Context, id string) (dag.GraphSnapshot, error) {
	var snapshot dag.GraphSnapshot
	if !model.ValidID(id) {
		return snapshot, dag.ErrGraphAbsent
	}
	err := s.base.DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var run runRow
		err := tx.Table(s.runs).Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", id).Take(&run).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return dag.ErrGraphAbsent
		}
		if err != nil {
			return err
		}
		snapshot.GraphSpec = dag.GraphSpec{ID: id, MaxNodes: run.MaxNodes, MaxParallel: run.MaxParallel, Sealed: run.Sealed}
		snapshot.InFlight, snapshot.Terminal = run.InFlight, run.Terminal
		var rows []nodeRow
		if err := tx.Table(s.nodes).Select("id", "node_id", "status", "remaining", "error").Where("run_id = ?", id).Order("position").Find(&rows).Error; err != nil {
			return err
		}
		if len(rows) != run.Count {
			return errors.New("dag sql: inconsistent graph snapshot")
		}
		for _, row := range rows {
			snapshot.Nodes = append(snapshot.Nodes, dag.GraphNode{ID: row.NodeID, JobID: row.ID, Status: row.Status, Remaining: row.Remaining, Error: row.Error})
		}
		return nil
	})
	return snapshot, err
}

// Parents returns immutable references in declaration order. The application
// loads values through the existing ResultReader; retention must keep parent
// results until all downstream consumers have finished.
func (s *Store) Parents(ctx context.Context, run, node string) ([]dag.ParentRef, error) {
	rows, err := s.parentRows(ctx, run, node, false)
	if err != nil {
		return nil, err
	}
	out := make([]dag.ParentRef, 0, len(rows))
	for _, row := range rows {
		out = append(out, dag.ParentRef{ID: *row.NodeID, JobID: *row.JobID})
	}
	return out, nil
}

// LoadGraphParentResults hydrates a node's inputs from ordered edges and
// canonical, committed queue results in one query.
func (s *Store) LoadGraphParentResults(ctx context.Context, run, node string, decode func(int, int, string, []byte) error) error {
	if decode == nil {
		return errors.New("dag sql: parent result decoder required")
	}
	rows, err := s.parentRows(ctx, run, node, true)
	if err != nil {
		return err
	}
	for i, row := range rows {
		if row.ResultID == nil {
			return queue.ErrResultPending
		}
		if err := decode(i, len(rows), *row.NodeID, row.Payload); err != nil {
			return err
		}
	}
	return nil
}

type parentRow struct {
	ParentID *string
	JobID    *string
	NodeID   *string
	ResultID *string
	Payload  []byte
}

func (s *Store) parentRows(ctx context.Context, run, node string, includeResults bool) ([]parentRow, error) {
	if !model.ValidID(run) || !model.ValidID(node) {
		return nil, errors.New("dag sql: invalid node identity")
	}
	query := s.base.DB.WithContext(ctx).Table("? AS child", clause.Table{Name: s.nodes}).
		Joins("LEFT JOIN ? AS edge ON edge.child_id = child.id", clause.Table{Name: s.edges}).
		Joins("LEFT JOIN ? AS parent ON parent.id = edge.parent_id AND parent.run_id = child.run_id", clause.Table{Name: s.nodes}).
		Where("child.id = ? AND child.run_id = ?", model.JobID(run, node), run).Order("edge.position")
	columns := "edge.parent_id, parent.id AS job_id, parent.node_id"
	if includeResults {
		query = query.Joins("LEFT JOIN ? AS output ON output.job_id = parent.id", clause.Table{Name: s.resultTable})
		columns += ", output.job_id AS result_id, output.payload"
	}
	var rows []parentRow
	if err := query.Select(columns).Find(&rows).Error; err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, gorm.ErrRecordNotFound
	}
	if rows[0].ParentID == nil {
		return rows[:0], nil
	}
	for _, row := range rows {
		if row.JobID == nil || row.NodeID == nil {
			return nil, gorm.ErrRecordNotFound
		}
	}
	return rows, nil
}

// LoadGraphResults reads the canonical queue values for graph nodes.
func (s *Store) LoadGraphResults(ctx context.Context, ids []string, decode func(int, []byte) error) error {
	return s.base.LoadResults(ctx, ids, decode)
}

// The wrapper deliberately embeds only the required queue.Store contract.
// Its completion paths keep queue and graph writes in the same transaction.
type workerStore struct {
	queue.Store
	graph *Store
}

var _ queue.ContinuationStore = workerStore{}

func (s *Store) WorkerStore() queue.Store { return workerStore{Store: s.base, graph: s} }

func (w workerStore) SupportsContinuation() bool { return w.graph.base.SupportsContinuation() }

// Advance only accepts a Next checkpoint. The node already holds a graph
// permit and retains it until its fenced terminal transition.
func (w workerStore) Advance(ctx context.Context, job queue.Job, change queue.Transition, lease time.Duration) (queue.Job, error) {
	return w.graph.base.Advance(ctx, job, change, lease)
}

func (w workerStore) Apply(ctx context.Context, job queue.Job, change queue.Transition) error {
	if err := change.Validate(); err != nil {
		return err
	}
	if !change.Complete || isRunJob(job) {
		return w.graph.base.Apply(ctx, job, change)
	}
	var terminal string
	composed, err := change.WithTerminalEffect(func(transaction queue.Transaction) error {
		db, ok := transaction.(*gorm.DB)
		if !ok || db == nil {
			return errors.New("dag sql: invalid terminal transaction")
		}
		var err error
		terminal, err = w.graph.finish(db, job.ID, dag.Succeeded, "")
		return err
	})
	if err != nil {
		return err
	}
	err = w.graph.base.Apply(ctx, job, composed)
	if err == nil && terminal != "" {
		w.graph.results.NotifyResult(terminal)
	}
	return err
}

func (w workerStore) Fail(ctx context.Context, job queue.Job, cause error) error {
	if cause == nil {
		return errors.New("dag sql: failure cause required")
	}
	var terminal string
	err := w.graph.base.FailWithEffect(ctx, job, cause, func(transaction queue.Transaction) error {
		if isRunJob(job) {
			var err error
			terminal, err = w.graph.endRun(transaction.(*gorm.DB), job.Subject, dag.Failed, dag.RunFailureReason(cause))
			return err
		}
		reason := cause.Error()
		if len(reason) > 2048 {
			reason = strings.ToValidUTF8(reason[:2048], "")
		}
		var err error
		terminal, err = w.graph.finish(transaction.(*gorm.DB), job.ID, dag.Failed, reason)
		return err
	})
	if err == nil {
		w.graph.base.Wakeup.Notify()
		if terminal != "" {
			w.graph.results.NotifyResult(terminal)
		}
	}
	return err
}

func (w workerStore) ReadySignal() <-chan struct{} { return w.graph.base.ReadySignal() }

func (w workerStore) RenewBatch(ctx context.Context, jobs []queue.Job, lease time.Duration) []error {
	return w.graph.base.RenewBatch(ctx, jobs, lease)
}

func (w workerStore) ReleaseUnstarted(ctx context.Context, job queue.Job) error {
	return w.graph.base.ReleaseUnstarted(ctx, job)
}

func (w workerStore) OutboxEnabled() bool { return w.graph.base.OutboxEnabled() }

var errGraphChanged = errors.New("dag sql: concurrent graph admission changed cancellation set")

// Cancel fences all admitted jobs before locking the graph row, matching
// the terminal writer's queue-job -> run lock ordering. If an append or
// completion admitted another node in the interim, roll back everything
// and retry using a fresh snapshot. No partial cancellation can commit.
func (s *Store) Cancel(ctx context.Context, id, reason string) error {
	if err := model.ValidateCancel(id, reason); err != nil {
		return err
	}
	var mode runRow
	if err := s.base.DB.WithContext(ctx).Table(s.runs).Select("leased").Where("id = ?", id).Take(&mode).Error; errors.Is(err, gorm.ErrRecordNotFound) {
		return dag.ErrGraphAbsent
	} else if err != nil {
		return err
	}
	if mode.Leased {
		return s.cancelRun(ctx, id, reason)
	}
	for attempt := 0; attempt < 8; attempt++ {
		snap, err := s.Snapshot(ctx, id)
		if err != nil {
			return err
		}
		if snap.Done() {
			return nil
		}
		ids := make([]string, 0, snap.InFlight)
		for _, n := range snap.Nodes {
			if n.Status == dag.Queued {
				ids = append(ids, n.JobID)
			}
		}
		var fenced []string
		err = s.base.Transact(ctx, func(transaction queue.Transaction) error {
			tx := transaction.(*gorm.DB)
			if len(ids) > 0 {
				fenced, err = s.base.CancelJobsInTransaction(tx, ids, reason)
				if err != nil {
					return err
				}
			}
			run, err := s.lockRun(tx, id)
			if err != nil {
				return err
			}
			var active []nodeRow
			if err := tx.Table(s.nodes).Select("id").Clauses(clause.Locking{Strength: "UPDATE"}).Where("run_id = ? AND status = ?", id, dag.Queued).Find(&active).Error; err != nil {
				return err
			}
			if len(active) != len(fenced) || len(active) != run.InFlight {
				return errGraphChanged
			}
			seen := make(map[string]bool, len(fenced))
			for _, job := range fenced {
				seen[job] = true
			}
			for _, node := range active {
				if !seen[node.ID] {
					return errGraphChanged
				}
			}
			result := tx.Table(s.nodes).Where("run_id = ? AND status IN ?", id, []dag.Status{dag.Pending, dag.Queued}).Updates(map[string]any{"status": dag.Cancelled, "error": reason, "job": nil})
			if result.Error != nil {
				return result.Error
			}
			if result.RowsAffected != int64(run.Count-run.Terminal) {
				return errors.New("dag sql: invalid cancellation counters")
			}
			return tx.Table(s.runs).Where("id = ?", id).Updates(map[string]any{"sealed": true, "in_flight": 0, "terminal": run.Count}).Error
		})
		if errors.Is(err, errGraphChanged) {
			continue
		}
		if err == nil {
			for _, job := range fenced {
				s.base.Wakeup.NotifyResult(job)
			}
			s.results.NotifyResult(id)
		}
		return err
	}
	return errGraphChanged
}
