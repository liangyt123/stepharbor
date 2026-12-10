package memory

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/liangyt123/stepharbor/src/dag/model"
	"github.com/liangyt123/stepharbor/src/queue"
)

func graphSpecNode(run, id string, parents ...string) model.NodeSpec {
	return model.NodeSpec{ID: id, Parents: parents, Job: queue.Job{
		ID: model.JobID(run, id), Kind: "graph.run", Version: "1", Subject: run, ReadyAt: time.Now(),
	}}
}

func TestGraphTerminalAccounting(t *testing.T) {
	ctx := context.Background()
	base, err := New()
	if err != nil {
		t.Fatal(err)
	}
	graph := base.Graphs()
	worker := graph.WorkerStore()
	spec := model.GraphSpec{ID: "run", MaxNodes: 4, MaxParallel: 1}
	if err := graph.Create(ctx, spec, []model.NodeSpec{
		graphSpecNode("run", "a"),
		graphSpecNode("run", "b", "a"),
		graphSpecNode("run", "c", "b"),
	}); err != nil {
		t.Fatal(err)
	}
	claim := func(id string) queue.Job {
		t.Helper()
		jobs, err := worker.Claim(ctx, "graph.run", "1", 2, time.Minute)
		if err != nil || len(jobs) != 1 || jobs[0].ID != model.JobID("run", id) {
			t.Fatal(jobs, err)
		}
		return jobs[0]
	}
	a := claim("a")
	rollback := errors.New("rollback")
	if err := worker.Apply(ctx, a, queue.Transition{Complete: true, Effect: func(queue.Transaction) error {
		return rollback
	}}); !errors.Is(err, rollback) {
		t.Fatal(err)
	}
	snap, err := graph.Snapshot(ctx, "run")
	if err != nil || snap.Terminal != 0 || snap.InFlight != 1 || snap.Nodes[1].Status != model.Pending {
		t.Fatal(snap, err)
	}
	if err := worker.Apply(ctx, a, queue.Transition{Complete: true}); err != nil {
		t.Fatal(err)
	}
	if err := worker.Apply(ctx, a, queue.Transition{Complete: true}); !errors.Is(err, queue.ErrLeaseLost) {
		t.Fatal(err)
	}
	b := claim("b")
	if err := worker.Fail(ctx, b, errors.New("failed")); err != nil {
		t.Fatal(err)
	}
	if err := graph.Append(ctx, "run", []model.NodeSpec{graphSpecNode("run", "d", "c")}); err != nil {
		t.Fatal(err)
	}
	if err := graph.Seal(ctx, "run"); err != nil {
		t.Fatal(err)
	}
	snap, err = graph.Snapshot(ctx, "run")
	if err != nil || !snap.Done() || snap.InFlight != 0 || snap.Terminal != 4 {
		t.Fatal(snap, err)
	}
	want := []model.Status{model.Succeeded, model.Failed, model.Blocked, model.Blocked}
	for i, status := range want {
		if snap.Nodes[i].Status != status {
			t.Fatal(snap.Nodes)
		}
	}
}

func TestGraphCancellationFencesWorker(t *testing.T) {
	ctx := context.Background()
	base, err := New()
	if err != nil {
		t.Fatal(err)
	}
	graph := base.Graphs()
	spec := model.GraphSpec{ID: "cancel", MaxNodes: 2, MaxParallel: 1}
	if err := graph.Create(ctx, spec, []model.NodeSpec{
		graphSpecNode("cancel", "a"),
		graphSpecNode("cancel", "b", "a"),
	}); err != nil {
		t.Fatal(err)
	}
	worker := graph.WorkerStore()
	jobs, err := worker.Claim(ctx, "graph.run", "1", 1, time.Minute)
	if err != nil || len(jobs) != 1 {
		t.Fatal(jobs, err)
	}
	if err := graph.Cancel(ctx, "cancel", "stop"); err != nil {
		t.Fatal(err)
	}
	if err := worker.Apply(ctx, jobs[0], queue.Transition{Complete: true}); !errors.Is(err, queue.ErrLeaseLost) {
		t.Fatal(err)
	}
	snap, err := graph.Snapshot(ctx, "cancel")
	if err != nil || !snap.Done() || snap.InFlight != 0 || snap.Nodes[0].Status != model.Cancelled || snap.Nodes[1].Status != model.Cancelled {
		t.Fatal(snap, err)
	}
}

func TestGraphAdmitsReadyNodesInPositionOrder(t *testing.T) {
	ctx := context.Background()
	base, err := New()
	if err != nil {
		t.Fatal(err)
	}
	graph := base.Graphs()
	worker := graph.WorkerStore()
	for _, run := range []string{"run-other", "run"} {
		spec := model.GraphSpec{ID: run, MaxNodes: 3, MaxParallel: 1}
		if err := graph.Create(ctx, spec, []model.NodeSpec{
			graphSpecNode(run, "root"),
			graphSpecNode(run, "z-child", "root"),
		}); err != nil {
			t.Fatal(err)
		}
		if err := graph.Append(ctx, run, []model.NodeSpec{graphSpecNode(run, "a-child")}); err != nil {
			t.Fatal(err)
		}
	}

	// After the root completes, the newly ready child precedes the
	// already-ready appended node because it has the earlier position.
	jobs, err := worker.Claim(ctx, "graph.run", "1", 2, time.Minute)
	if err != nil || len(jobs) != 2 {
		t.Fatal(jobs, err)
	}
	for _, job := range jobs {
		if job.ID == model.JobID("run", "root") {
			if err := worker.Apply(ctx, job, queue.Transition{Complete: true}); err != nil {
				t.Fatal(err)
			}
		}
	}
	next, err := worker.Claim(ctx, "graph.run", "1", 2, time.Minute)
	if err != nil || len(next) != 1 || next[0].ID != model.JobID("run", "z-child") {
		t.Fatal(next, err)
	}
	if err := worker.Apply(ctx, next[0], queue.Transition{Complete: true}); err != nil {
		t.Fatal(err)
	}
	next, err = worker.Claim(ctx, "graph.run", "1", 2, time.Minute)
	if err != nil || len(next) != 1 || next[0].ID != model.JobID("run", "a-child") {
		t.Fatal(next, err)
	}
	if err := worker.Apply(ctx, next[0], queue.Transition{Complete: true}); err != nil {
		t.Fatal(err)
	}
	next, err = worker.Claim(ctx, "graph.run", "1", 2, time.Minute)
	if err != nil || len(next) != 0 {
		t.Fatal(next, err)
	}
	snap, err := graph.Snapshot(ctx, "run-other")
	if err != nil || snap.InFlight != 1 || snap.Terminal != 0 || snap.Nodes[2].Status != model.Pending {
		t.Fatal(snap, err)
	}
}

func TestGraphReadsNodesAndParentsInDeclaredOrder(t *testing.T) {
	ctx := context.Background()
	base, err := New()
	if err != nil {
		t.Fatal(err)
	}
	graph := base.Graphs()
	for _, run := range []string{"run-other", "run"} {
		spec := model.GraphSpec{ID: run, MaxNodes: 5, MaxParallel: 1}
		if err := graph.Create(ctx, spec, []model.NodeSpec{
			graphSpecNode(run, "z"), graphSpecNode(run, "a"),
		}); err != nil {
			t.Fatal(err)
		}
		if err := graph.Append(ctx, run, []model.NodeSpec{graphSpecNode(run, "join", "a", "z")}); err != nil {
			t.Fatal(err)
		}
	}
	if err := graph.Append(ctx, "run", []model.NodeSpec{
		graphSpecNode("run", "extra"),
		graphSpecNode("run", "invalid", "missing"),
	}); err == nil {
		t.Fatal("invalid append accepted")
	}
	snapshot, err := graph.Snapshot(ctx, "run")
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, node := range snapshot.Nodes {
		ids = append(ids, node.ID)
	}
	if !slices.Equal(ids, []string{"z", "a", "join"}) {
		t.Fatalf("nodes returned out of order: %v", ids)
	}
	parents, err := graph.Parents(ctx, "run", "join")
	want := []model.ParentRef{
		{ID: "a", JobID: model.JobID("run", "a")},
		{ID: "z", JobID: model.JobID("run", "z")},
	}
	if err != nil || !slices.Equal(parents, want) {
		t.Fatalf("parents=%v, err=%v, want %v", parents, err, want)
	}
	parents[0] = model.ParentRef{}
	parents, err = graph.Parents(ctx, "run", "join")
	if err != nil || !slices.Equal(parents, want) {
		t.Fatalf("parent lookup shared caller-owned storage: parents=%v, err=%v", parents, err)
	}
}

func TestGraphDispatchesAcrossReadyPageBoundaries(t *testing.T) {
	ctx := context.Background()
	base, err := New()
	if err != nil {
		t.Fatal(err)
	}
	graph := base.Graphs()
	worker := graph.WorkerStore()
	const run = "ready-pages"
	nodes := make([]model.NodeSpec, 2*graphPageSize+1)
	nodes[0] = graphSpecNode(run, "root")
	for i := 1; i < len(nodes); i++ {
		if i%graphPageSize == 0 {
			nodes[i] = graphSpecNode(run, strconv.Itoa(i))
		} else {
			nodes[i] = graphSpecNode(run, strconv.Itoa(i), "root")
		}
	}
	spec := model.GraphSpec{ID: run, MaxNodes: len(nodes) + 1, MaxParallel: 1}
	if err := graph.Create(ctx, spec, nodes); err != nil {
		t.Fatal(err)
	}
	complete := func(node model.NodeSpec) {
		t.Helper()
		jobs, err := worker.Claim(ctx, node.Job.Kind, node.Job.Version, 2, time.Minute)
		if err != nil || len(jobs) != 1 || jobs[0].ID != node.Job.ID {
			t.Fatalf("claim %q: jobs=%v, err=%v", node.ID, jobs, err)
		}
		if err := worker.Apply(ctx, jobs[0], queue.Transition{Complete: true}); err != nil {
			t.Fatal(err)
		}
	}
	for _, node := range nodes {
		complete(node)
	}
	late := graphSpecNode(run, "late", nodes[len(nodes)-1].ID, nodes[0].ID)
	if err := graph.Append(ctx, run, []model.NodeSpec{late}); err != nil {
		t.Fatal(err)
	}
	complete(late)
	if err := graph.Seal(ctx, run); err != nil {
		t.Fatal(err)
	}
	if snap, err := graph.Snapshot(ctx, run); err != nil || !snap.Done() || snap.InFlight != 0 {
		t.Fatal(snap, err)
	}
}

func TestAwaitGraphWaitsForSeal(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	base, err := New()
	if err != nil {
		t.Fatal(err)
	}
	graph := base.Graphs()
	if _, err := graph.AwaitGraph(ctx, "run"); !errors.Is(err, model.ErrGraphAbsent) {
		t.Fatalf("missing graph: %v", err)
	}
	spec := model.GraphSpec{ID: "run", MaxNodes: 1, MaxParallel: 1}
	if err := graph.Create(ctx, spec, []model.NodeSpec{graphSpecNode("run", "a")}); err != nil {
		t.Fatal(err)
	}
	worker := graph.WorkerStore()
	jobs, err := worker.Claim(ctx, "graph.run", "1", 1, time.Minute)
	if err != nil || len(jobs) != 1 {
		t.Fatal(jobs, err)
	}
	if err := worker.Apply(ctx, jobs[0], queue.Transition{Complete: true}); err != nil {
		t.Fatal(err)
	}

	waitCtx, stopWaiting := context.WithTimeout(ctx, 10*time.Millisecond)
	defer stopWaiting()
	if _, err := graph.AwaitGraph(waitCtx, "run"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("unsealed graph: %v", err)
	}

	sealed := make(chan error, 1)
	go func() { sealed <- graph.Seal(ctx, "run") }()
	snapshot, err := graph.AwaitGraph(ctx, "run")
	if sealErr := <-sealed; sealErr != nil {
		t.Fatal(sealErr)
	}
	if err != nil || !snapshot.Done() || len(snapshot.Nodes) != 1 || snapshot.Nodes[0].Status != model.Succeeded {
		t.Fatal(snapshot, err)
	}
}

func TestGraphTerminalSignalFollowsCommit(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	base, err := New()
	if err != nil {
		t.Fatal(err)
	}
	graph := base.Graphs()
	spec := model.GraphSpec{ID: "run", MaxNodes: 1, MaxParallel: 1, Sealed: true}
	if err := graph.Create(ctx, spec, []model.NodeSpec{graphSpecNode(spec.ID, "a")}); err != nil {
		t.Fatal(err)
	}
	signal, release := base.graphResults.SubscribeResult(spec.ID)
	defer release()
	rollback := errors.New("rollback")
	if err := base.Transact(ctx, func(tx queue.Transaction) error {
		if err := graph.finish(ctx, tx, model.JobID(spec.ID, "a"), nodeSucceeded, ""); err != nil {
			return err
		}
		return rollback
	}); !errors.Is(err, rollback) {
		t.Fatal(err)
	}
	select {
	case <-signal:
		t.Fatal("rolled back completion notified the waiter")
	default:
	}
	if err := graph.Cancel(ctx, spec.ID, "stop"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-signal:
	default:
		t.Fatal("committed cancellation did not notify the waiter")
	}
	snapshot, err := graph.AwaitGraph(ctx, spec.ID)
	if err != nil || !snapshot.Done() || snapshot.Nodes[0].Status != model.Cancelled {
		t.Fatal(snapshot, err)
	}
}

func TestGraphBatchCompletionsPreserveFencesAndEffects(t *testing.T) {
	ctx := context.Background()
	base, err := New()
	if err != nil {
		t.Fatal(err)
	}
	graph := base.Graphs()
	worker := graph.WorkerStore()
	batcher := worker.(queue.BatchApplier)
	spec := model.GraphSpec{ID: "run", MaxNodes: 4, MaxParallel: 3, Sealed: true}
	if err := graph.Create(ctx, spec, []model.NodeSpec{
		graphSpecNode(spec.ID, "a"),
		graphSpecNode(spec.ID, "b"),
		graphSpecNode(spec.ID, "c"),
		graphSpecNode(spec.ID, "join", "a", "b", "c"),
	}); err != nil {
		t.Fatal(err)
	}
	jobs, err := worker.Claim(ctx, "graph.run", "1", 3, time.Minute)
	if err != nil || len(jobs) != 3 {
		t.Fatal(jobs, err)
	}
	stale := jobs[1]
	stale.Fence++
	rollback := errors.New("effect failed")
	success := queue.Transition{Complete: true, Result: []byte("done")}
	items := []queue.ApplyItem{
		{Job: jobs[0], Transition: queue.Transition{Complete: true, Next: "invalid"}},
		{Job: jobs[0], Transition: success},
		{Job: stale, Transition: success},
		{Job: jobs[1], Transition: success},
		{Job: jobs[0], Transition: success},
		{Job: jobs[2], Transition: queue.Transition{Complete: true, Effect: func(queue.Transaction) error {
			return rollback
		}}},
	}
	outcomes := batcher.ApplyBatch(ctx, items)
	if len(outcomes) != len(items) || outcomes[0] == nil || outcomes[1] != nil ||
		!errors.Is(outcomes[2], queue.ErrLeaseLost) || outcomes[3] != nil ||
		!errors.Is(outcomes[4], queue.ErrLeaseLost) || !errors.Is(outcomes[5], rollback) {
		t.Fatalf("batch errors = %v", outcomes)
	}
	snapshot, err := graph.Snapshot(ctx, spec.ID)
	if err != nil || snapshot.InFlight != 1 || snapshot.Terminal != 2 ||
		snapshot.Nodes[3].Status != model.Pending || snapshot.Nodes[3].Remaining != 1 {
		t.Fatalf("after isolated effects: snapshot = %+v, error = %v", snapshot, err)
	}
	if err := worker.Apply(ctx, jobs[2], success); err != nil {
		t.Fatal(err)
	}
	join, err := worker.Claim(ctx, "graph.run", "1", 3, time.Minute)
	if err != nil || len(join) != 1 || join[0].ID != model.JobID(spec.ID, "join") {
		t.Fatal(join, err)
	}
	if err := worker.Apply(ctx, join[0], success); err != nil {
		t.Fatal(err)
	}
	snapshot, err = graph.AwaitGraph(ctx, spec.ID)
	if err != nil || !snapshot.Done() || snapshot.InFlight != 0 || snapshot.Terminal != 4 {
		t.Fatal(snapshot, err)
	}
	for _, node := range snapshot.Nodes {
		var value string
		if err := base.LoadResult(ctx, node.JobID, &value, func(raw []byte, target any) error {
			*target.(*string) = string(raw)
			return nil
		}); err != nil || value != "done" {
			t.Fatalf("%s = %q, err %v", node.ID, value, err)
		}
	}
}

func TestGraphBatchRetriesValidItemsAfterLocalRollback(t *testing.T) {
	ctx := context.Background()
	base, err := New()
	if err != nil {
		t.Fatal(err)
	}
	graph := base.Graphs()
	worker := graph.WorkerStore()
	spec := model.GraphSpec{ID: "run", MaxNodes: 1, MaxParallel: 1, Sealed: true}
	node := graphSpecNode(spec.ID, "a")
	if err := graph.Create(ctx, spec, []model.NodeSpec{node}); err != nil {
		t.Fatal(err)
	}
	foreign := node.Job
	foreign.ID = "other-workflow"
	if err := base.Transact(ctx, func(tx queue.Transaction) error { return base.Enqueue(ctx, tx, foreign) }); err != nil {
		t.Fatal(err)
	}
	jobs, err := worker.Claim(ctx, "graph.run", "1", 2, time.Minute)
	if err != nil || len(jobs) != 2 {
		t.Fatal(jobs, err)
	}
	if jobs[0].ID == foreign.ID {
		jobs[0], jobs[1] = jobs[1], jobs[0]
	}
	change := queue.Transition{Complete: true}
	errs := worker.(queue.BatchApplier).ApplyBatch(ctx, []queue.ApplyItem{
		{Job: jobs[0], Transition: change},
		{Job: jobs[1], Transition: change},
	})
	if len(errs) != 2 || errs[0] != nil || errs[1] == nil {
		t.Fatalf("batch errors = %v", errs)
	}
	snapshot, err := graph.Snapshot(ctx, spec.ID)
	if err != nil || !snapshot.Done() || snapshot.Terminal != 1 {
		t.Fatal(snapshot, err)
	}
	if status, err := base.InspectJob(ctx, foreign.ID); err != nil || status.State != queue.JobRunning {
		t.Fatalf("unrelated job status = %+v, error = %v", status, err)
	}
}

func TestGraphResultsPreserveOrderAndOwnDecoderBytes(t *testing.T) {
	ctx := context.Background()
	base, err := New()
	if err != nil {
		t.Fatal(err)
	}
	graph := base.Graphs()
	spec := model.GraphSpec{ID: "results", MaxNodes: 132, MaxParallel: 130}
	nodes := make([]model.NodeSpec, 130)
	for i := range nodes {
		nodes[i] = graphSpecNode(spec.ID, strconv.Itoa(i))
	}
	if err := graph.Create(ctx, spec, nodes); err != nil {
		t.Fatal(err)
	}
	parents := make([]string, 0, len(nodes))
	for _, node := range slices.Backward(nodes) {
		parents = append(parents, node.ID)
	}
	if err := graph.Append(ctx, spec.ID, []model.NodeSpec{graphSpecNode(spec.ID, "join", parents...)}); err != nil {
		t.Fatal(err)
	}
	if err := graph.LoadGraphParentResults(ctx, spec.ID, "join", func(int, int, string, []byte) error {
		t.Fatal("decoded an uncommitted parent result")
		return nil
	}); !errors.Is(err, queue.ErrResultPending) {
		t.Fatalf("pending parents: %v", err)
	}
	before, err := graph.Snapshot(ctx, spec.ID)
	if err != nil {
		t.Fatal(err)
	}
	worker := graph.WorkerStore()
	jobs, err := worker.Claim(ctx, "graph.run", "1", len(nodes), time.Minute)
	if err != nil || len(jobs) != len(nodes) {
		t.Fatal(len(jobs), err)
	}
	if err := worker.Apply(ctx, jobs[0], queue.Transition{Complete: true, Result: []byte(jobs[0].ID)}); err != nil {
		t.Fatal(err)
	}
	items := make([]queue.ApplyItem, 0, len(jobs)-1)
	for _, job := range jobs[1:] {
		items = append(items, queue.ApplyItem{Job: job, Transition: queue.Transition{Complete: true, Result: []byte(job.ID)}})
	}
	for _, err := range worker.(queue.BatchApplier).ApplyBatch(ctx, items) {
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := graph.LoadGraphSnapshotResults(ctx, before, func(_ int, _ []byte) error {
		t.Fatal("decoded a result that was pending in the provided snapshot")
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	snapshot, err := graph.Snapshot(ctx, spec.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := base.LoadResult(ctx, jobs[0].ID, new([]byte), func(raw []byte, _ any) error {
		raw[0] = 'x'
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	position := 0
	if err := graph.LoadGraphSnapshotResults(ctx, snapshot, func(i int, raw []byte) error {
		if i != position || string(raw) != nodes[i].Job.ID {
			t.Fatalf("position %d returned %q at %d", position, raw, i)
		}
		raw[0] = 'x'
		position++
		return nil
	}); err != nil || position != len(nodes) {
		t.Fatalf("positional read decoded %d/%d results: %v", position, len(nodes), err)
	}
	if err := graph.Append(ctx, spec.ID, []model.NodeSpec{graphSpecNode(spec.ID, "late", parents...)}); err != nil {
		t.Fatal(err)
	}
	position = 0
	if err := graph.LoadGraphParentResults(ctx, spec.ID, "late", func(i, count int, id string, raw []byte) error {
		if count != len(parents) || i != position || id != parents[i] || string(raw) != nodes[len(nodes)-1-i].Job.ID {
			t.Fatalf("parent %d/%d returned %s with result %q", i, count, id, raw)
		}
		raw[0] = 'x'
		position++
		return nil
	}); err != nil || position != len(parents) {
		t.Fatalf("parent read decoded %d/%d results: %v", position, len(parents), err)
	}
	ids := make([]string, 0, len(nodes)+1)
	for _, node := range slices.Backward(nodes) {
		ids = append(ids, node.Job.ID)
	}
	ids = append(ids, ids[0])
	next := 0
	check := func(i int, raw []byte) error {
		if i != next || string(raw) != ids[i] {
			t.Fatalf("result %d returned %q at position %d", i, raw, next)
		}
		raw[0] = 'x'
		next++
		return nil
	}
	if err := graph.LoadGraphResults(ctx, ids, check); err != nil || next != len(ids) {
		t.Fatalf("read %d/%d results: %v", next, len(ids), err)
	}
	ids[129] = model.JobID(spec.ID, "missing")
	next = 0
	if err := graph.LoadGraphResults(ctx, ids, check); !errors.Is(err, queue.ErrResultPending) || next != 129 {
		t.Fatalf("missing result: decoded %d results, err=%v", next, err)
	}
}

func TestGraphBatchReleasesSharedDependencyOnce(t *testing.T) {
	ctx := context.Background()
	base, err := New()
	if err != nil {
		t.Fatal(err)
	}
	graph := base.Graphs()
	worker := graph.WorkerStore()
	runs := []string{"fanin", "fanin-other"}
	for _, id := range runs {
		spec := model.GraphSpec{ID: id, MaxNodes: 4, MaxParallel: 3, Sealed: true}
		if err := graph.Create(ctx, spec, []model.NodeSpec{
			graphSpecNode(id, "a"),
			graphSpecNode(id, "b"),
			graphSpecNode(id, "c"),
			graphSpecNode(id, "join", "a", "b", "c"),
		}); err != nil {
			t.Fatal(err)
		}
	}
	jobs, err := worker.Claim(ctx, "graph.run", "1", 6, time.Minute)
	if err != nil || len(jobs) != 6 {
		t.Fatal(jobs, err)
	}
	items := make([]queue.ApplyItem, len(jobs))
	for i, job := range jobs {
		items[i] = queue.ApplyItem{Job: job, Transition: queue.Transition{Complete: true, Result: []byte(job.ID)}}
	}
	for _, err := range worker.(queue.BatchApplier).ApplyBatch(ctx, items) {
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range runs {
		snapshot, err := graph.Snapshot(ctx, id)
		if err != nil || snapshot.Terminal != 3 || snapshot.InFlight != 1 ||
			snapshot.Nodes[3].Remaining != 0 || snapshot.Nodes[3].Status != model.Queued {
			t.Fatalf("after completing parents of %q: snapshot = %+v, error = %v", id, snapshot, err)
		}
	}
	jobs, err = worker.Claim(ctx, "graph.run", "1", 3, time.Minute)
	if err != nil || len(jobs) != 2 || jobs[0].Subject == jobs[1].Subject {
		t.Fatal(jobs, err)
	}
	for _, job := range jobs {
		if job.ID != model.JobID(job.Subject, "join") {
			t.Fatal(job)
		}
	}
	signals := make(map[string]<-chan struct{}, len(runs))
	for _, id := range runs {
		signal, release := base.graphResults.SubscribeResult(id)
		defer release()
		signals[id] = signal
	}
	items = items[:0]
	for _, job := range jobs {
		items = append(items, queue.ApplyItem{Job: job, Transition: queue.Transition{Complete: true}})
	}
	for _, err := range worker.(queue.BatchApplier).ApplyBatch(ctx, items) {
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range runs {
		select {
		case <-signals[id]:
		default:
			t.Fatalf("terminal batch did not notify observer of %q", id)
		}
	}
}

func TestGraphStagedJobRetainsOwnedPayloadAndMetadata(t *testing.T) {
	ctx := context.Background()
	base, err := New()
	if err != nil {
		t.Fatal(err)
	}
	graph := base.Graphs()
	worker := graph.WorkerStore()
	spec := model.GraphSpec{ID: "staged", MaxNodes: 2, MaxParallel: 1}
	child := graphSpecNode(spec.ID, "child", "root")
	child.Job.Kind, child.Job.Version, child.Job.Subject = "graph.child", "v2", "subject"
	child.Job.TraceParent, child.Job.TraceState = "trace-parent", "trace-state"
	child.Job.Payload = []byte("input")
	if err := graph.Create(ctx, spec, []model.NodeSpec{
		graphSpecNode(spec.ID, "root"), child,
	}); err != nil {
		t.Fatal(err)
	}
	child.Job.Payload[0] = 'x'
	roots, err := worker.Claim(ctx, "graph.run", "1", 1, time.Minute)
	if err != nil || len(roots) != 1 {
		t.Fatal(roots, err)
	}
	if err := worker.Apply(ctx, roots[0], queue.Transition{Complete: true}); err != nil {
		t.Fatal(err)
	}
	children, err := worker.Claim(ctx, child.Job.Kind, child.Job.Version, 1, time.Minute)
	if err != nil || len(children) != 1 {
		t.Fatal(children, err)
	}
	job := children[0]
	if job.ID != child.Job.ID || job.Kind != child.Job.Kind || job.Version != child.Job.Version ||
		job.Subject != child.Job.Subject || job.TraceParent != child.Job.TraceParent ||
		job.TraceState != child.Job.TraceState || !job.ReadyAt.Equal(child.Job.ReadyAt) ||
		string(job.Payload) != "input" {
		t.Fatalf("unexpected staged job: %+v, payload %q", job, job.Payload)
	}
	job.Payload[0] = 'y'
	if err := worker.Retry(ctx, job, time.Now(), errors.New("try again")); err != nil {
		t.Fatal(err)
	}
	retried, err := worker.Claim(ctx, job.Kind, job.Version, 1, time.Minute)
	if err != nil || len(retried) != 1 || retried[0].ID != job.ID || string(retried[0].Payload) != "input" {
		t.Fatalf("retry lost ownership of the staged input: %v, err=%v", retried, err)
	}
}

func TestGraphPageSnapshotsAreIsolatedAcrossAppendAndCompletion(t *testing.T) {
	ctx := context.Background()
	base, err := New()
	if err != nil {
		t.Fatal(err)
	}
	graph := base.Graphs()
	worker := graph.WorkerStore()
	const runID = "pages"
	initial := make([]model.NodeSpec, graphPageSize-1)
	for i := range initial {
		initial[i] = graphSpecNode(runID, strconv.Itoa(i))
	}
	spec := model.GraphSpec{ID: runID, MaxNodes: len(initial) + 3, MaxParallel: 1}
	if err := graph.Create(ctx, spec, initial); err != nil {
		t.Fatal(err)
	}
	reader := base.db.Txn(false)
	defer reader.Abort()
	oldRun, err := loadGraph(reader, runID)
	if err != nil {
		t.Fatal(err)
	}

	jobs, err := worker.Claim(ctx, "graph.run", "1", 1, time.Minute)
	if err != nil || len(jobs) != 1 {
		t.Fatal(jobs, err)
	}
	if err := worker.Apply(ctx, jobs[0], queue.Transition{Complete: true}); err != nil {
		t.Fatal(err)
	}
	extra := []model.NodeSpec{
		graphSpecNode(runID, "edge", "0"),
		graphSpecNode(runID, "next", "edge"),
		graphSpecNode(runID, "tail", "next"),
	}
	if err := graph.Append(ctx, runID, extra); err != nil {
		t.Fatal(err)
	}
	if err := graph.Cancel(ctx, runID, "stop"); err != nil {
		t.Fatal(err)
	}

	var old []graphNode
	if err := visitGraphNodes(reader, oldRun, func(node graphNode) { old = append(old, node) }); err != nil {
		t.Fatal(err)
	}
	if oldRun.Terminal != 0 || len(old) != len(initial) || old[0].Status != nodeQueued || old[1].Status != nodePending {
		t.Fatalf("earlier snapshot changed: count=%d, run=%+v", len(old), oldRun)
	}
	fresh, err := graph.Snapshot(ctx, runID)
	if err != nil || !fresh.Done() || len(fresh.Nodes) != spec.MaxNodes || fresh.Nodes[0].Status != model.Succeeded {
		t.Fatalf("committed snapshot: %+v, error=%v", fresh, err)
	}
	for i, node := range extra {
		got := fresh.Nodes[len(initial)+i]
		if got.ID != node.ID || got.Status != model.Cancelled {
			t.Fatalf("node %d after append and cancellation: %+v", i, got)
		}
	}
}

func TestGraphChildrenKeepAppendOrderAndRollbackIsolation(t *testing.T) {
	ctx := context.Background()
	base, err := New()
	if err != nil {
		t.Fatal(err)
	}
	const runID = "adjacency"
	graph := base.Graphs()
	spec := model.GraphSpec{ID: runID, MaxNodes: 8, MaxParallel: 8}
	if err := graph.Create(ctx, spec, []model.NodeSpec{
		graphSpecNode(runID, "root"), graphSpecNode(runID, "a", "root"),
	}); err != nil {
		t.Fatal(err)
	}
	reader := base.db.Txn(false)
	defer reader.Abort()

	rollback := errors.New("rollback append")
	if err := base.Transact(ctx, func(raw queue.Transaction) error {
		tx := raw.(*transaction)
		run, err := loadGraph(tx.inner, runID)
		if err != nil {
			return err
		}
		if err := graph.append(ctx, tx, &run, []model.NodeSpec{graphSpecNode(runID, "rolled-back", "root")}); err != nil {
			return err
		}
		return rollback
	}); !errors.Is(err, rollback) {
		t.Fatal(err)
	}
	want := []string{"a", "b", "c", "d", "e", "f"}
	for _, id := range want[1:] {
		if err := graph.Append(ctx, runID, []model.NodeSpec{graphSpecNode(runID, id, "root")}); err != nil {
			t.Fatal(err)
		}
	}
	key := graphPageKey{run: runID}
	old, err := reader.First("dag_children", "id", key)
	if err != nil || old == nil {
		t.Fatal(old, err)
	}
	if first := old.(*graphChildrenPage).lists[0]; first == nil || first.previous != nil || len(first.children) != 1 || first.children[0].NodeID != "a" {
		t.Fatalf("past transaction gained children: %+v", first)
	}
	worker := graph.WorkerStore()
	root, err := worker.Claim(ctx, "graph.run", "1", 1, time.Minute)
	if err != nil || len(root) != 1 || root[0].ID != model.JobID(runID, "root") {
		t.Fatal(root, err)
	}
	if err := worker.Apply(ctx, root[0], queue.Transition{Complete: true}); err != nil {
		t.Fatal(err)
	}
	fresh := base.db.Txn(false)
	defer fresh.Abort()
	raw, err := fresh.First("dag_children", "id", key)
	if err != nil || raw == nil {
		t.Fatal(raw, err)
	}
	var got []string
	for child := range raw.(*graphChildrenPage).lists[0].visit {
		got = append(got, child.NodeID)
	}
	snapshot, err := graph.Snapshot(ctx, runID)
	if err != nil || !slices.Equal(got, want) || snapshot.InFlight != len(want) || len(snapshot.Nodes) != len(want)+1 {
		t.Fatalf("children=%v, snapshot=%+v, err=%v", got, snapshot, err)
	}
}
