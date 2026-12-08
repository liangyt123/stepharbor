package main

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"sort"
	"strings"
)

// Mechanism sites are typed observations, not semantic duplicate proofs.
// The catalog is deliberately explicit; an identically named foreign method
// is not equivalent to a queue, database or synchronization operation.
type MechanismSite struct {
	Category  string
	Operation string
	Owner     string
	Package   string
	File      string
	Line      int
	Column    int
}

type MechanismGroup struct {
	Category  string
	Operation string
	Packages  []string
	Owners    int
	Sites     int
}

type MechanismReport struct {
	Sites  []MechanismSite
	Groups []MechanismGroup
}

const frameworkModule = "github.com/liangyt123/stepharbor"

func mechanismCategory(module, id string) string {
	// Downstream modules import the canonical framework package identities.
	if strings.HasPrefix(id, frameworkModule+"/") {
		module = frameworkModule
	}
	switch id {
	case module + "/src/queue.Store.Apply", module + "/src/queue.Store.Retry",
		module + "/src/queue.Store.Fail", module + "/src/queue.ContinuationStore.Advance",
		module + "/src/queue.BatchApplier.ApplyBatch", module + "/src/queue.BatchAdvancer.AdvanceBatch",
		module + "/src/queue.TaskCanceller.CancelTask", module + "/src/queue.Transition.Validate":
		return "state-transition"
	case module + "/src/queue.Store.Transact", module + "/src/queue.Store.Enqueue",
		module + "/src/queue.BatchEnqueuer.EnqueueBatch", module + "/src/queue.Events.EmitEvent",
		"database/sql.DB.Begin", "database/sql.DB.BeginTx", "database/sql.Tx.Commit", "database/sql.Tx.Rollback",
		"database/sql.DB.Exec", "database/sql.DB.ExecContext", "database/sql.Tx.Exec", "database/sql.Tx.ExecContext",
		"gorm.io/gorm.DB.Transaction", "gorm.io/gorm.DB.Create", "gorm.io/gorm.DB.Save",
		"gorm.io/gorm.DB.Update", "gorm.io/gorm.DB.Updates", "gorm.io/gorm.DB.Exec", "gorm.io/gorm.DB.Delete":
		return "persistence"
	case module + "/src/queue.Store.Claim", module + "/src/queue.Store.Renew",
		module + "/src/queue.BatchRenewer.RenewBatch", module + "/src/queue.LeaseReleaser.ReleaseUnstarted",
		module + "/src/scheduler.RunTasks", module + "/src/scheduler.Poll",
		module + "/src/scheduler.Periodic", module + "/src/scheduler.ParallelEach",
		module + "/src/batch.ExecuteOne", module + "/src/batch.Processor.Submit",
		module + "/src/batch.Processor.SubmitWhile", "time.NewTimer", "time.NewTicker",
		"time.After", "time.Timer.Reset":
		return "scheduling"
	case "sync.Mutex.Lock", "sync.Mutex.Unlock", "sync.RWMutex.Lock", "sync.RWMutex.Unlock",
		"sync.RWMutex.RLock", "sync.RWMutex.RUnlock", "sync.WaitGroup.Add", "sync.WaitGroup.Done",
		"sync.WaitGroup.Wait", "sync.Once.Do", "golang.org/x/sync/semaphore.Weighted.Acquire",
		"golang.org/x/sync/semaphore.Weighted.Release", "golang.org/x/sync/errgroup.Group.Go",
		"golang.org/x/sync/errgroup.Group.Wait":
		return "concurrency"
	case module + "/src/codec.RecordCodec.Marshal", module + "/src/codec.RecordCodec.Unmarshal",
		module + "/src/codec.Codec.Encode", module + "/src/codec.Codec.Decode",
		"encoding/json.Marshal", "encoding/json.Unmarshal", "encoding/json.Encoder.Encode",
		"encoding/json.Decoder.Decode", "encoding/gob.Encoder.Encode", "encoding/gob.Decoder.Decode",
		"google.golang.org/protobuf/proto.Marshal", "google.golang.org/protobuf/proto.Unmarshal":
		return "serialization"
	}
	return ""
}

func mechanismAudit(module string, sources []sourceFile) MechanismReport {
	var report MechanismReport
	typed := graphBuilder{}
	for _, source := range sources {
		if source.generated || source.info == nil {
			continue
		}
		emit := func(owner, category, operation string, pos token.Pos) {
			p := source.fset.PositionFor(pos, false)
			report.Sites = append(report.Sites, MechanismSite{
				Category: category, Operation: operation, Owner: owner, Package: source.pkg,
				File: source.rel, Line: p.Line, Column: p.Column,
			})
		}
		var walk func(string, ast.Node, map[*ast.FuncLit]string)
		walk = func(owner string, body ast.Node, ids map[*ast.FuncLit]string) {
			ast.Inspect(body, func(n ast.Node) bool {
				switch x := n.(type) {
				case *ast.FuncLit:
					walk(ids[x], x.Body, ids)
					return false
				case *ast.CallExpr:
					if fn := mechanismCallee(source.info, x); fn != nil {
						id := typed.functionID(fn)
						if category := mechanismCategory(module, id); category != "" {
							emit(owner, category, id, x.Lparen)
						}
					}
				case *ast.GoStmt:
					emit(owner, "concurrency", "go-statement", x.Go)
				case *ast.SelectStmt:
					emit(owner, "concurrency", "select-statement", x.Select)
				case *ast.SendStmt:
					emit(owner, "concurrency", "channel-send", x.Arrow)
				case *ast.UnaryExpr:
					if x.Op == token.ARROW {
						emit(owner, "concurrency", "channel-receive", x.OpPos)
					}
				case *ast.BinaryExpr:
					if predicate := statePredicate(module, source.info, x); predicate != "" {
						emit(owner, "state-predicate", predicate, x.OpPos)
					}
				}
				return true
			})
		}
		ordinal := 0
		for _, raw := range source.file.Decls {
			switch decl := raw.(type) {
			case *ast.FuncDecl:
				if decl.Body != nil {
					id, _, _ := functionIdentity(source, decl)
					walk(id, decl.Body, closureIDs(id, source.rel, decl.Body))
				}
			case *ast.GenDecl:
				for _, rawSpec := range decl.Specs {
					if spec, ok := rawSpec.(*ast.ValueSpec); ok && len(spec.Values) > 0 {
						ordinal++
						id := fmt.Sprintf("%s.<initializer@%s#%d>", source.pkg, source.rel, ordinal)
						walk(id, spec, closureIDs(id, source.rel, spec))
					}
				}
			}
		}
	}
	sort.Slice(report.Sites, func(i, j int) bool {
		a, b := report.Sites[i], report.Sites[j]
		if a.Category != b.Category {
			return a.Category < b.Category
		}
		if a.Operation != b.Operation {
			return a.Operation < b.Operation
		}
		if a.File != b.File {
			return a.File < b.File
		}
		if a.Line != b.Line {
			return a.Line < b.Line
		}
		return a.Column < b.Column
	})
	for i := 0; i < len(report.Sites); {
		first := report.Sites[i]
		j := i
		owners, pkgs := map[string]bool{}, map[string]bool{}
		for ; j < len(report.Sites); j++ {
			site := report.Sites[j]
			if site.Category != first.Category || site.Operation != first.Operation {
				break
			}
			owners[site.Owner], pkgs[site.Package] = true, true
		}
		if len(owners) > 1 {
			group := MechanismGroup{Category: first.Category, Operation: first.Operation,
				Owners: len(owners), Sites: j - i}
			for pkg := range pkgs {
				group.Packages = append(group.Packages, pkg)
			}
			sort.Strings(group.Packages)
			report.Groups = append(report.Groups, group)
		}
		i = j
	}
	return report
}

func mechanismCallee(info *types.Info, call *ast.CallExpr) *types.Func {
	if info.Types[call.Fun].IsType() {
		return nil
	}
	var obj types.Object
	switch x := instantiatedCallee(info, call.Fun).(type) {
	case *ast.Ident:
		obj = info.Uses[x]
	case *ast.SelectorExpr:
		if sel := info.Selections[x]; sel != nil {
			obj = sel.Obj()
		} else {
			obj = info.Uses[x.Sel]
		}
	}
	fn, _ := obj.(*types.Func)
	return fn
}

// Only compare exact queue state/transition field identities with constants.
// Normalize symmetric equality operands, not arbitrary boolean expressions.
func statePredicate(module string, info *types.Info, expr *ast.BinaryExpr) string {
	if expr.Op != token.EQL && expr.Op != token.NEQ {
		return ""
	}
	for _, pair := range [][2]ast.Expr{{expr.X, expr.Y}, {expr.Y, expr.X}} {
		sel, ok := ast.Unparen(pair[0]).(*ast.SelectorExpr)
		if !ok {
			continue
		}
		selection := info.Selections[sel]
		if selection == nil || selection.Kind() != types.FieldVal || len(selection.Index()) != 1 {
			continue
		}
		receiver := types.Unalias(selection.Recv())
		if pointer, ok := receiver.(*types.Pointer); ok {
			receiver = types.Unalias(pointer.Elem())
		}
		named, ok := receiver.(*types.Named)
		if !ok || named.Obj().Pkg() == nil {
			continue
		}
		packagePath := named.Obj().Pkg().Path()
		if packagePath != module+"/src/queue" && packagePath != frameworkModule+"/src/queue" {
			continue
		}
		field := named.Obj().Name() + "." + selection.Obj().Name()
		switch field {
		case "JobStatus.State", "Transition.Next", "Transition.Complete", "Transition.Wait",
			"Transition.KeepPayload", "Transition.Spawn", "Transition.BatchEffect":
		default:
			continue
		}
		value := info.Types[pair[1]]
		constant := ""
		if value.IsNil() {
			constant = "nil"
		} else if value.Value != nil {
			constant = value.Value.ExactString()
		}
		if constant != "" {
			return strings.Join([]string{packagePath + "." + field, expr.Op.String(), constant}, " ")
		}
	}
	return ""
}
