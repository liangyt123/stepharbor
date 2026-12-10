package memory

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"math/bits"
	"slices"
	"strings"
	"time"

	"github.com/hashicorp/go-memdb"
	"github.com/liangyt123/stepharbor/src/dag/model"
	"github.com/liangyt123/stepharbor/src/queue"
)

// GraphStore shares the queue's transaction domain and stores staged jobs
// directly, without serializing the job envelope.
type GraphStore struct {
	base                *Store
	runKind, runVersion string
}

type graphRun struct {
	model.GraphSpec
	Count, InFlight, Terminal int
	Leased                    bool
	Revision                  int64
}

// Node identity and declaration positions are assigned once at admission.
type graphNodeRef struct {
	ID, RunID, NodeID string
	Position          int
	Parents           []*graphNodeRef
}

type nodeStatus uint8

const (
	nodePending nodeStatus = iota
	nodeQueued
	nodeSucceeded
	nodeFailed
	nodeCancelled
	nodeBlocked
)

var nodeStatuses = [...]model.Status{
	nodePending: model.Pending, nodeQueued: model.Queued, nodeSucceeded: model.Succeeded,
	nodeFailed: model.Failed, nodeCancelled: model.Cancelled, nodeBlocked: model.Blocked,
}

type graphNode struct {
	*graphNodeRef
	Status    nodeStatus
	Remaining uint16 // admission caps the parent count at 1,000
	Job       *stagedJob
	Completed *record // canonical queue record published with this node
	Error     string
}

const graphPageSize = 32 // one bit per slot in graphPage.ready
const graphResultBatchSize = 128

type graphPageKey struct {
	run    string
	number int
}

type graphPage struct {
	key   graphPageKey
	nodes [graphPageSize]*graphNode
	ready uint32
}

// Writable pages belong to a single transaction until commit. A page is
// copied only for its first update in the transaction.
type graphWrite struct {
	*transaction
	first        *graphPage
	pages        map[graphPageKey]*graphPage
	read         *graphPage
	readChildren *graphChildrenPage
	batchedRuns  map[string]*graphRun // private counters flushed with the completion batch
	leased       bool                 // graph lease owns readiness in its local executor
}

func (tx *graphWrite) loadRun(id string) (*graphRun, error) {
	if run := tx.batchedRuns[id]; run != nil {
		return run, nil
	}
	run, err := loadGraph(tx.inner, id)
	if err != nil {
		return nil, err
	}
	if tx.batchedRuns != nil {
		tx.batchedRuns[id] = &run
	}
	return &run, nil
}

func (tx *graphWrite) storeRun(run *graphRun) error {
	if tx.batchedRuns == nil {
		return putGraphRun(tx.transaction, run)
	}
	return nil
}

func (tx *graphWrite) writablePage(key graphPageKey) *graphPage {
	if tx.first != nil && tx.first.key == key {
		return tx.first
	}
	return tx.pages[key]
}

// A DAG node owns its staged input and scheduling metadata until admission.
type stagedJob struct {
	Kind, Version, Subject  string
	TraceParent, TraceState string
	Payload                 []byte
	ReadyAt                 time.Time
	Retry                   *graphRetry
}

func (j *stagedJob) job(id string) queue.Job {
	return queue.Job{
		ID: id, Kind: j.Kind, Version: j.Version, Subject: j.Subject,
		TraceParent: j.TraceParent, TraceState: j.TraceState,
		Payload: j.Payload, ReadyAt: j.ReadyAt,
	}
}

// Each append publishes a chunk per affected parent. Older chunks and pages
// stay immutable for readers of the previous graph transaction.
type graphChildChunk struct {
	previous *graphChildChunk
	children []*graphNodeRef
}

type graphChildrenPage struct {
	key   graphPageKey
	lists [graphPageSize]*graphChildChunk
}

func (head *graphChildChunk) visit(yield func(*graphNodeRef) bool) {
	var recent [4]*graphChildChunk
	chunks := recent[:0]
	for chunk := head; chunk != nil; chunk = chunk.previous {
		chunks = append(chunks, chunk)
	}
	for _, chunk := range slices.Backward(chunks) {
		for _, child := range chunk.children {
			if !yield(child) {
				return
			}
		}
	}
}

func (tx *graphWrite) childrenPage(key graphPageKey) (*graphChildrenPage, error) {
	if tx.readChildren != nil && tx.readChildren.key == key {
		return tx.readChildren, nil
	}
	v, err := tx.inner.First("dag_children", "id", key)
	if err != nil || v == nil {
		return nil, err
	}
	tx.readChildren = v.(*graphChildrenPage)
	return tx.readChildren, nil
}

func (tx *graphWrite) appendChildren(run string, additions map[int][]*graphNodeRef) error {
	pages := make(map[int]*graphChildrenPage)
	for position, children := range additions {
		pageNum := position / graphPageSize
		page := pages[pageNum]
		if page == nil {
			key := graphPageKey{run: run, number: pageNum}
			old, err := tx.childrenPage(key)
			if err != nil {
				return err
			}
			page = &graphChildrenPage{key: key}
			if old != nil {
				*page = *old
			}
			pages[pageNum] = page
		}
		slot := position % graphPageSize
		page.lists[slot] = &graphChildChunk{previous: page.lists[slot], children: children}
	}
	for _, page := range pages {
		if err := tx.inner.Insert("dag_children", page); err != nil {
			return err
		}
	}
	return nil
}

// graphPositionIndex keeps each group's records in their original order.
type graphPositionIndex[T any] struct {
	memdb.StringFieldIndex
	position func(*T) (string, int)
}

func (idx graphPositionIndex[T]) FromObject(raw any) (bool, []byte, error) {
	group, position := idx.position(raw.(*T))
	if group == "" {
		return false, nil, nil
	}
	return true, graphPositionKey(group, position), nil
}

func graphPositionKey(group string, position int) []byte {
	key := make([]byte, len(group)+1+8)
	copy(key, group)
	binary.BigEndian.PutUint64(key[len(group)+1:], uint64(position))
	return key
}

func (idx graphPositionIndex[T]) FromArgs(args ...any) ([]byte, error) {
	if len(args) == 1 {
		if key, ok := args[0].(graphPageKey); ok {
			return graphPositionKey(key.run, key.number), nil
		}
	}
	return idx.StringFieldIndex.FromArgs(args...)
}

func (idx graphPositionIndex[T]) PrefixFromArgs(args ...any) ([]byte, error) {
	// Keep the terminator so a lookup for "run" excludes "run-other".
	return idx.FromArgs(args...)
}

var _ model.Store = (*GraphStore)(nil)

func (s *Store) Graphs() *GraphStore { return &GraphStore{base: s} }

func loadGraph(tx *memdb.Txn, id string) (graphRun, error) {
	v, err := tx.First("dag_runs", "id", id)
	if err != nil {
		return graphRun{}, err
	}
	if v == nil {
		return graphRun{}, model.ErrGraphAbsent
	}
	return *v.(*graphRun), nil
}

func loadGraphNodeRef(tx *memdb.Txn, id string) (*graphNodeRef, error) {
	v, err := tx.First("dag_nodes", "id", id)
	if err != nil {
		return nil, err
	}
	if v == nil {
		return nil, fmt.Errorf("dag memory: node %q: %w", id, model.ErrGraphAbsent)
	}
	return v.(*graphNodeRef), nil
}

func findGraphPage(tx *memdb.Txn, key graphPageKey) (*graphPage, error) {
	v, err := tx.First("dag_pages", "id", key)
	if err != nil || v == nil {
		return nil, err
	}
	return v.(*graphPage), nil
}

func (tx *graphWrite) readPage(key graphPageKey) (*graphPage, error) {
	if tx.read != nil && tx.read.key == key {
		return tx.read, nil
	}
	page, err := findGraphPage(tx.inner, key)
	if err == nil {
		tx.read = page
	}
	return page, err
}

func (tx *graphWrite) loadNode(id string) (graphNode, error) {
	ref, err := loadGraphNodeRef(tx.inner, id)
	if err != nil {
		return graphNode{}, err
	}
	return tx.node(ref)
}

func (tx *graphWrite) node(ref *graphNodeRef) (graphNode, error) {
	key := graphPageKey{run: ref.RunID, number: ref.Position / graphPageSize}
	page := tx.writablePage(key)
	if page == nil {
		var err error
		page, err = tx.readPage(key)
		if err != nil {
			return graphNode{}, err
		}
	}
	slot := ref.Position % graphPageSize
	if page == nil || page.nodes[slot] == nil || page.nodes[slot].graphNodeRef != ref {
		return graphNode{}, errors.New("dag memory: node state missing")
	}
	return *page.nodes[slot], nil
}

func (tx *graphWrite) putNode(node graphNode) error {
	key := graphPageKey{run: node.RunID, number: node.Position / graphPageSize}
	page := tx.writablePage(key)
	if page == nil {
		old, err := tx.readPage(key)
		if err != nil {
			return err
		}
		page = &graphPage{key: key}
		if old != nil {
			*page = *old
		}
		if err := tx.inner.Insert("dag_pages", page); err != nil {
			return err
		}
		if tx.first == nil {
			tx.first = page
		} else {
			if tx.pages == nil {
				tx.pages = make(map[graphPageKey]*graphPage)
			}
			tx.pages[key] = page
		}
	}
	slot := node.Position % graphPageSize
	if tx.leased {
		page.nodes[slot] = &node
		return nil
	}
	bit := uint32(1) << slot
	ready := page.ready &^ bit
	if node.Status == nodePending && node.Remaining == 0 {
		ready |= bit
	}
	// Index the page only while it has at least one ready node.
	switch {
	case page.ready == 0 && ready != 0:
		if err := tx.inner.Insert("dag_ready", &key); err != nil {
			return err
		}
	case page.ready != 0 && ready == 0:
		if err := tx.inner.Delete("dag_ready", &key); err != nil {
			return err
		}
	}
	page.nodes[slot], page.ready = &node, ready
	return nil
}

func visitGraphNodes(tx *memdb.Txn, run graphRun, visit func(graphNode)) error {
	pages, err := tx.Get("dag_pages", "id_prefix", run.ID)
	if err != nil {
		return err
	}
	for raw := pages.Next(); raw != nil; raw = pages.Next() {
		page := raw.(*graphPage)
		for i := range page.nodes {
			node := page.nodes[i]
			if node == nil {
				break
			}
			visit(*node)
		}
	}
	return nil
}

func (s *GraphStore) Create(ctx context.Context, spec model.GraphSpec, nodes []model.NodeSpec) error {
	if err := spec.Validate(); err != nil {
		return err
	}
	if err := model.ValidateNodes(spec.ID, nodes); err != nil {
		return err
	}
	return s.base.Transact(ctx, func(raw queue.Transaction) error {
		tx := raw.(*transaction)
		v, err := tx.inner.First("dag_runs", "id", spec.ID)
		if err != nil {
			return err
		}
		if v != nil {
			return model.ErrGraphExists
		}
		run := graphRun{GraphSpec: spec, Leased: spec.Sealed && s.runKind != "" && len(graphRunJobID(spec.ID)) <= 128}
		return s.append(ctx, tx, &run, nodes)
	})
}

func (s *GraphStore) Append(ctx context.Context, id string, nodes []model.NodeSpec) error {
	if err := model.ValidateNodes(id, nodes); err != nil {
		return err
	}
	return s.base.Transact(ctx, func(raw queue.Transaction) error {
		tx := raw.(*transaction)
		run, err := loadGraph(tx.inner, id)
		if err != nil {
			return err
		}
		if run.Sealed {
			return model.ErrGraphSealed
		}
		return s.append(ctx, tx, &run, nodes)
	})
}

func (s *GraphStore) append(ctx context.Context, raw *transaction, run *graphRun, specs []model.NodeSpec) error {
	tx := &graphWrite{transaction: raw, leased: run.Leased}
	if len(specs) > run.MaxNodes-run.Count {
		return errors.New("dag memory: node budget exceeded")
	}
	for _, spec := range specs {
		v, err := tx.inner.First("dag_nodes", "id", spec.Job.ID)
		if err != nil {
			return err
		}
		if v != nil {
			return errors.New("dag memory: duplicate node")
		}
	}
	// Resolve parents before writing the node index. Keeping the nodes from
	// this batch here also preserves the rule that parents precede children.
	type parentState struct {
		ref    *graphNodeRef
		status nodeStatus
	}
	parents := make(map[string]parentState, len(specs))
	staged := make([]graphNode, 0, len(specs))
	children := make(map[int][]*graphNodeRef)
	for _, spec := range specs {
		ref := &graphNodeRef{
			ID: spec.Job.ID, RunID: run.ID, NodeID: spec.ID, Position: run.Count,
			Parents: make([]*graphNodeRef, len(spec.Parents)),
		}
		node := graphNode{graphNodeRef: ref, Status: nodePending}
		for i, p := range spec.Parents {
			parent, ok := parents[p]
			if !ok {
				existing, err := tx.loadNode(model.JobID(run.ID, p))
				if err != nil {
					return err
				}
				parent = parentState{existing.graphNodeRef, existing.Status}
				parents[p] = parent
			}
			ref.Parents[i] = parent.ref
			switch parent.status {
			case nodeSucceeded:
			case nodeFailed, nodeCancelled, nodeBlocked:
				node.Status = nodeBlocked
				node.Error = "dependency did not succeed"
			default:
				if !run.Leased {
					position := parent.ref.Position
					children[position] = append(children[position], ref)
				}
				node.Remaining++
			}
		}
		if node.Status == nodeBlocked {
			run.Terminal++
		} else {
			j := spec.Job
			node.Job = &stagedJob{
				Kind: j.Kind, Version: j.Version, Subject: j.Subject,
				TraceParent: j.TraceParent, TraceState: j.TraceState,
				Payload: slices.Clone(j.Payload), ReadyAt: j.ReadyAt,
			}
		}
		staged = append(staged, node)
		parents[spec.ID] = parentState{ref, node.Status}
		run.Count++
	}
	if err := tx.appendChildren(run.ID, children); err != nil {
		return err
	}
	for _, node := range staged {
		if err := tx.inner.Insert("dag_nodes", node.graphNodeRef); err != nil {
			return err
		}
		if err := tx.putNode(node); err != nil {
			return err
		}
	}
	if run.Leased {
		return s.admitRun(ctx, tx.transaction, run, specs)
	}
	return s.dispatch(ctx, tx, run)
}

func (s *GraphStore) dispatch(ctx context.Context, tx *graphWrite, run *graphRun) error {
	if run.InFlight < 0 || run.InFlight > run.MaxParallel || run.Terminal < 0 || run.Terminal+run.InFlight > run.Count {
		return errors.New("dag memory: invalid graph counters")
	}
	if run.InFlight < run.MaxParallel {
		ready, err := tx.inner.Get("dag_ready", "id_prefix", run.ID)
		if err != nil {
			return err
		}
		for raw := ready.Next(); raw != nil; raw = ready.Next() {
			key := *raw.(*graphPageKey)
			page := tx.writablePage(key)
			if page == nil {
				page, err = tx.readPage(key)
				if err != nil {
					return err
				}
				if page == nil {
					return errors.New("dag memory: ready page missing")
				}
			}
			for mask := page.ready; mask != 0; mask &= mask - 1 {
				node := *page.nodes[bits.TrailingZeros32(mask)]
				if node.Job == nil {
					return errors.New("dag memory: eligible node has no staged job")
				}
				// Append already copied this payload into the store's ownership.
				if err := s.base.enqueue(ctx, tx.transaction, node.Job.job(node.ID), true); err != nil {
					return err
				}
				node.Status, node.Job = nodeQueued, nil
				if err := tx.putNode(node); err != nil {
					return err
				}
				run.InFlight++
				if run.InFlight == run.MaxParallel {
					return tx.storeRun(run)
				}
			}
		}
	}
	return tx.storeRun(run)
}

func putGraphRun(tx *transaction, run *graphRun) error {
	if err := tx.inner.Insert("dag_runs", run); err != nil {
		return err
	}
	if run.Sealed && run.Terminal == run.Count {
		tx.graphResults = append(tx.graphResults, run.ID)
	}
	return nil
}

func (s *GraphStore) Seal(ctx context.Context, id string) error {
	return s.base.Transact(ctx, func(raw queue.Transaction) error {
		tx := raw.(*transaction)
		run, err := loadGraph(tx.inner, id)
		if err != nil {
			return err
		}
		run.Sealed = true
		return putGraphRun(tx, &run)
	})
}

// AwaitGraph waits for the terminal commit before materializing graph nodes.
func (s *GraphStore) AwaitGraph(ctx context.Context, id string) (model.GraphSnapshot, error) {
	if err := ctx.Err(); err != nil {
		return model.GraphSnapshot{}, err
	}
	terminal, release := s.base.graphResults.SubscribeResult(id)
	defer release()
	tx := s.base.db.Txn(false)
	run, err := loadGraph(tx, id)
	tx.Abort()
	if err != nil {
		return model.GraphSnapshot{}, err
	}
	if !run.Sealed || run.Terminal != run.Count {
		select {
		case <-ctx.Done():
			return model.GraphSnapshot{}, ctx.Err()
		case <-terminal:
		}
	}
	return s.Snapshot(ctx, id)
}

func (s *GraphStore) Snapshot(ctx context.Context, id string) (model.GraphSnapshot, error) {
	var snapshot model.GraphSnapshot
	if err := ctx.Err(); err != nil {
		return snapshot, err
	}
	tx := s.base.db.Txn(false)
	defer tx.Abort()
	run, err := loadGraph(tx, id)
	if err != nil {
		return snapshot, err
	}
	snapshot.GraphSpec = run.GraphSpec
	snapshot.InFlight, snapshot.Terminal = run.InFlight, run.Terminal
	snapshot.Nodes = make([]model.GraphNode, 0, run.Count)
	err = visitGraphNodes(tx, run, func(node graphNode) {
		snapshot.Nodes = append(snapshot.Nodes, model.GraphNode{ID: node.NodeID, JobID: node.ID, Status: nodeStatuses[node.Status], Remaining: int(node.Remaining), Error: node.Error})
	})
	return snapshot, err
}

// LoadGraphResults decodes canonical results in the caller's order.
// Bound the read snapshot to one batch so callbacks cannot pin older
// snapshots across the whole operation.
func (s *GraphStore) LoadGraphResults(ctx context.Context, ids []string, decode func(int, []byte) error) error {
	if decode == nil {
		return errors.New("dag memory: result decoder is required")
	}
	offset := 0
	for batch := range slices.Chunk(ids, graphResultBatchSize) {
		err := func() error {
			tx := s.base.db.Txn(false)
			defer tx.Abort()
			graph := &graphWrite{transaction: &transaction{inner: tx}}
			for i, id := range batch {
				if err := ctx.Err(); err != nil {
					return err
				}
				r, err := get(tx, id)
				if errors.Is(err, queue.ErrJobNotFound) {
					node, lookupErr := graph.loadNode(id)
					if lookupErr != nil && !errors.Is(lookupErr, model.ErrGraphAbsent) {
						return lookupErr
					}
					if node.Completed == nil {
						return queue.ErrResultPending
					}
					r, err = *node.Completed, nil
				}
				if err != nil {
					return err
				}
				if r.State != queue.JobDone || len(r.Result) == 0 {
					return queue.ErrResultPending
				}
				if err := decode(offset+i, slices.Clone(r.Result)); err != nil {
					return err
				}
			}
			return nil
		}()
		if err != nil {
			return err
		}
		offset += len(batch)
	}
	return nil
}

// LoadGraphSnapshotResults reads successful nodes from a graph snapshot
// returned by this store. Callback indices refer to the original snapshot
// and each byte slice is owned by the callback.
func (s *GraphStore) LoadGraphSnapshotResults(ctx context.Context, snapshot model.GraphSnapshot, decode func(int, []byte) error) error {
	if decode == nil {
		return errors.New("dag memory: result decoder is required")
	}
	offset := 0
	for batch := range slices.Chunk(snapshot.Nodes, graphResultBatchSize) {
		err := func() error {
			tx := s.base.db.Txn(false)
			defer tx.Abort()
			var page *graphPage
			for i, node := range batch {
				if err := ctx.Err(); err != nil {
					return err
				}
				if node.Status != model.Succeeded {
					continue
				}
				position := offset + i
				pageNumber := position / graphPageSize
				if page == nil || page.key.number != pageNumber {
					var err error
					page, err = findGraphPage(tx, graphPageKey{run: snapshot.ID, number: pageNumber})
					if err != nil {
						return err
					}
					if page == nil {
						return queue.ErrResultPending
					}
				}
				current := page.nodes[position%graphPageSize]
				if current == nil || current.ID != node.JobID || current.Status != nodeSucceeded || current.Completed == nil || len(current.Completed.Result) == 0 {
					return queue.ErrResultPending
				}
				if err := decode(position, slices.Clone(current.Completed.Result)); err != nil {
					return err
				}
			}
			return nil
		}()
		if err != nil {
			return err
		}
		offset += len(batch)
	}
	return nil
}

func (s *GraphStore) lookupNodeRef(ctx context.Context, run, node string) (*graphNodeRef, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !model.ValidID(run) || !model.ValidID(node) {
		return nil, errors.New("dag memory: invalid node identity")
	}
	tx := s.base.db.Txn(false)
	defer tx.Abort()
	return loadGraphNodeRef(tx, model.JobID(run, node))
}

func (s *GraphStore) Parents(ctx context.Context, run, node string) ([]model.ParentRef, error) {
	ref, err := s.lookupNodeRef(ctx, run, node)
	if err != nil {
		return nil, err
	}
	parents := make([]model.ParentRef, len(ref.Parents))
	for i, parent := range ref.Parents {
		parents[i] = model.ParentRef{ID: parent.NodeID, JobID: parent.ID}
	}
	return parents, nil
}

// LoadGraphParentResults reads committed parents in declared order.
// The decoder receives an owned byte slice.
func (s *GraphStore) LoadGraphParentResults(ctx context.Context, run, node string, decode func(index, count int, id string, raw []byte) error) error {
	if decode == nil {
		return errors.New("dag memory: result decoder is required")
	}
	ref, err := s.lookupNodeRef(ctx, run, node)
	if err != nil {
		return err
	}
	offset := 0
	for batch := range slices.Chunk(ref.Parents, graphResultBatchSize) {
		err := func() error {
			tx := s.base.db.Txn(false)
			defer tx.Abort()
			var page *graphPage
			for i, parent := range batch {
				if err := ctx.Err(); err != nil {
					return err
				}
				number := parent.Position / graphPageSize
				if page == nil || page.key.number != number {
					var err error
					page, err = findGraphPage(tx, graphPageKey{run: run, number: number})
					if err != nil {
						return err
					}
					if page == nil {
						return queue.ErrResultPending
					}
				}
				n := page.nodes[parent.Position%graphPageSize]
				if n == nil || n.graphNodeRef != parent || n.Status != nodeSucceeded || n.Completed == nil || len(n.Completed.Result) == 0 {
					return queue.ErrResultPending
				}
				if err := decode(offset+i, len(ref.Parents), parent.NodeID, slices.Clone(n.Completed.Result)); err != nil {
					return err
				}
			}
			return nil
		}()
		if err != nil {
			return err
		}
		offset += len(batch)
	}
	return nil
}

func (s *GraphStore) finish(ctx context.Context, raw queue.Transaction, id string, status nodeStatus, reason string) error {
	tx, err := s.base.transaction(raw)
	if err != nil {
		return err
	}
	return s.finishNode(ctx, &graphWrite{transaction: tx}, id, status, reason, nil, nil)
}

func (s *GraphStore) finishNode(ctx context.Context, tx *graphWrite, id string, status nodeStatus, reason string, completed *record, pending map[*graphNodeRef]graphNode) error {
	node, err := tx.loadNode(id)
	if err != nil {
		return err
	}
	run, err := tx.loadRun(node.RunID)
	if err != nil {
		return err
	}
	if node.Status != nodeQueued || run.InFlight < 1 {
		return errors.New("dag memory: invalid terminal transition")
	}
	node.Status, node.Error, node.Completed = status, reason, completed
	if err := tx.putNode(node); err != nil {
		return err
	}
	run.InFlight--
	run.Terminal++
	todo := []*graphNodeRef{node.graphNodeRef}
	for len(todo) > 0 {
		parent := todo[0]
		todo = todo[1:]
		page, err := tx.childrenPage(graphPageKey{run: parent.RunID, number: parent.Position / graphPageSize})
		if err != nil {
			return err
		}
		if page == nil {
			continue
		}
		for ref := range page.lists[parent.Position%graphPageSize].visit {
			child, staged := pending[ref]
			if !staged {
				child, err = tx.node(ref)
				if err != nil {
					return err
				}
			}
			if child.Status == nodeBlocked {
				continue
			}
			if child.Status != nodePending || child.Remaining < 1 {
				return errors.New("dag memory: inconsistent dependency state")
			}
			if status == nodeSucceeded {
				child.Remaining--
				// A still-pending child is invisible to admission. Coalesce
				// decrements until it becomes ready or the batch commits.
				if pending != nil {
					if child.Remaining != 0 {
						pending[ref] = child
						continue
					}
					delete(pending, ref)
				}
			} else {
				child.Status, child.Error, child.Job = nodeBlocked, "dependency did not succeed", nil
				run.Terminal++
				todo = append(todo, child.graphNodeRef)
			}
			if err := tx.putNode(child); err != nil {
				return err
			}
		}
	}
	return s.dispatch(ctx, tx, run)
}

func (s *GraphStore) Cancel(ctx context.Context, id, reason string) error {
	if err := model.ValidateCancel(id, reason); err != nil {
		return err
	}
	return s.base.Transact(ctx, func(raw queue.Transaction) error {
		tx := &graphWrite{transaction: raw.(*transaction)}
		run, err := loadGraph(tx.inner, id)
		if err != nil {
			return err
		}
		if run.Leased {
			if run.Terminal == run.Count {
				return nil
			}
			cancelled, err := s.base.CancelJobsInTransaction(tx.transaction, []string{graphRunJobID(run.ID)}, reason)
			if err != nil {
				return err
			}
			if len(cancelled) != 1 {
				return errors.New("dag memory: missing graph lease on cancellation")
			}
			return endGraphRun(tx.transaction, &run, nodeCancelled, reason)
		}
		var nodes []graphNode
		ids := make([]string, 0, run.InFlight)
		if err := visitGraphNodes(tx.inner, run, func(node graphNode) {
			if node.Status == nodeQueued {
				ids = append(ids, node.ID)
			}
			if node.Status == nodePending || node.Status == nodeQueued {
				nodes = append(nodes, node)
			}
		}); err != nil {
			return err
		}
		cancelled, err := s.base.CancelJobsInTransaction(tx.transaction, ids, reason)
		if err != nil {
			return err
		}
		if len(cancelled) != run.InFlight || len(cancelled) != len(ids) {
			return errors.New("dag memory: inconsistent cancellation")
		}
		for _, node := range nodes {
			node.Status, node.Error, node.Job = nodeCancelled, reason, nil
			if err := tx.putNode(node); err != nil {
				return err
			}
		}
		run.Sealed, run.InFlight, run.Terminal = true, 0, run.Count
		return putGraphRun(tx.transaction, &run)
	})
}

// Only the queue contract is embedded so optional writes cannot bypass DAG
// terminal accounting.
type graphWorker struct {
	queue.Store
	graph *GraphStore
}

func (s *GraphStore) WorkerStore() queue.Store {
	return graphWorker{Store: s.base, graph: s}
}

func (w graphWorker) Apply(ctx context.Context, job queue.Job, change queue.Transition) error {
	if !change.Complete {
		return w.graph.base.Apply(ctx, job, change)
	}
	if isGraphRunJob(job) {
		_, err := w.graph.base.apply(ctx, job, change, 0, func(tx *transaction, _ *record) error {
			run, err := loadGraph(tx.inner, job.Subject)
			if err != nil {
				return err
			}
			if !run.Leased || run.Terminal != run.Count {
				return errors.New("dag memory: graph lease completion requires terminal nodes")
			}
			return nil
		})
		return err
	}
	_, err := w.graph.base.apply(ctx, job, change, 0, func(tx *transaction, completed *record) error {
		return w.graph.finishNode(ctx, &graphWrite{transaction: tx}, job.ID, nodeSucceeded, "", completed, nil)
	})
	return err
}

// ApplyBatch groups effect-free completions in one in-memory transaction.
// Other transitions keep their ordinary fenced, isolated path.
func (w graphWorker) ApplyBatch(ctx context.Context, items []queue.ApplyItem) []error {
	const completionBatchSize = 32
	errs := make([]error, len(items))
	for start := 0; start < len(items); {
		if t := items[start].Transition; !t.Complete || t.Effect != nil || isGraphRunJob(items[start].Job) {
			errs[start] = w.Apply(ctx, items[start].Job, t)
			start++
			continue
		}
		end := start + 1
		for end < len(items) && end-start < completionBatchSize {
			t := items[end].Transition
			if !t.Complete || t.Effect != nil || isGraphRunJob(items[end].Job) {
				break
			}
			end++
		}
		if end == start+1 {
			errs[start] = w.Apply(ctx, items[start].Job, items[start].Transition)
		} else {
			w.applyCompletions(ctx, items[start:end], errs[start:end])
		}
		start = end
	}
	return errs
}

func (w graphWorker) applyCompletions(ctx context.Context, items []queue.ApplyItem, errs []error) {
	err := w.graph.base.Transact(ctx, func(raw queue.Transaction) error {
		tx := &graphWrite{transaction: raw.(*transaction), batchedRuns: make(map[string]*graphRun)}
		pending := make(map[*graphNodeRef]graphNode)
		for i, item := range items {
			if err := item.Transition.Validate(); err != nil {
				errs[i] = err
				continue
			}
			now := time.Now().UTC()
			r, err := fenced(tx.transaction, item.Job, now)
			if errors.Is(err, queue.ErrLeaseLost) {
				errs[i] = err
				continue
			}
			if err != nil {
				return err
			}
			if _, err := applyTransition(tx.transaction, r, item.Transition, now, 0, func(_ *transaction, completed *record) error {
				return w.graph.finishNode(ctx, tx, item.Job.ID, nodeSucceeded, "", completed, pending)
			}); err != nil {
				return err
			}
		}
		for _, child := range pending {
			if err := tx.putNode(child); err != nil {
				return err
			}
		}
		for _, run := range tx.batchedRuns {
			if err := putGraphRun(tx.transaction, run); err != nil {
				return err
			}
		}
		return nil
	})
	if err == nil {
		return
	}
	// Memory returns an error only before commit. Retry individual
	// completions so a bad item cannot roll back its valid neighbours.
	for i, item := range items {
		if errs[i] == nil {
			errs[i] = w.Apply(ctx, item.Job, item.Transition)
		}
	}
}

func (w graphWorker) Fail(ctx context.Context, job queue.Job, cause error) error {
	if cause == nil {
		return errors.New("dag memory: failure cause required")
	}
	reason := cause.Error()
	if len(reason) > 2048 {
		reason = strings.ToValidUTF8(reason[:2048], "")
	}
	return w.graph.base.FailWithEffect(ctx, job, cause, func(tx queue.Transaction) error {
		if isGraphRunJob(job) {
			native, err := w.graph.base.transaction(tx)
			if err != nil {
				return err
			}
			run, err := loadGraph(native.inner, job.Subject)
			if err != nil {
				return err
			}
			return endGraphRun(native, &run, nodeFailed, reason)
		}
		return w.graph.finish(ctx, tx, job.ID, nodeFailed, reason)
	})
}

func (w graphWorker) ReadySignal() <-chan struct{} { return w.graph.base.ReadySignal() }

func (w graphWorker) SubscribeReady(kind, version string) (func() <-chan struct{}, func()) {
	return w.graph.base.SubscribeReady(kind, version)
}

// ReleaseUnstarted and Advance cannot commit terminal transitions.
func (w graphWorker) ReleaseUnstarted(ctx context.Context, job queue.Job) error {
	return w.graph.base.ReleaseUnstarted(ctx, job)
}

func (w graphWorker) SupportsContinuation() bool { return true }

func (w graphWorker) Advance(ctx context.Context, job queue.Job, change queue.Transition, lease time.Duration) (queue.Job, error) {
	return w.graph.base.Advance(ctx, job, change, lease)
}
