package main

import (
	"go/ast"
	"go/format"
	"strings"
)

// SemanticFlow preserves lexical control flow, not runtime observations.
// Loops retain a body rule instead of predicting iterations.
type SemanticFlow struct {
	Kind, Text string
	Line       int
	Then, Else []SemanticFlow
}

func flowText(s sourceFile, n ast.Node) string {
	if n == nil {
		return ""
	}
	var b strings.Builder
	_ = format.Node(&b, s.fset, n)
	r := []rune(b.String())
	if len(r) > 320 {
		return string(r[:320]) + " …"
	}
	return string(r)
}

func semanticFlow(s sourceFile, body *ast.BlockStmt) []SemanticFlow {
	budget := 80
	var block func([]ast.Stmt) []SemanticFlow
	block = func(stmts []ast.Stmt) []SemanticFlow {
		var out []SemanticFlow
		for _, stmt := range stmts {
			if budget <= 0 {
				out = append(out, SemanticFlow{Kind: "opaque", Text: "Remaining source omitted (statement budget)"})
				break
			}
			budget--
			row := SemanticFlow{Line: s.fset.PositionFor(stmt.Pos(), false).Line}
			switch x := stmt.(type) {
			case *ast.IfStmt:
				if x.Init != nil {
					out = append(out, block([]ast.Stmt{x.Init})...)
				}
				row.Kind, row.Text = "if", flowText(s, x.Cond)
				row.Then = block(x.Body.List)
				if x.Else != nil {
					if b, ok := x.Else.(*ast.BlockStmt); ok {
						row.Else = block(b.List)
					} else {
						row.Else = block([]ast.Stmt{x.Else})
					}
				}
			case *ast.ReturnStmt:
				row.Kind, row.Text = "return", flowText(s, x)
			case *ast.ForStmt:
				row.Kind, row.Text = "rule", "for " + flowText(s, x.Init) + "; " + flowText(s, x.Cond) + "; " + flowText(s, x.Post)
				row.Then = block(x.Body.List)
			case *ast.RangeStmt:
				row.Kind, row.Text = "rule", "range " + flowText(s, x.X)
				row.Then = block(x.Body.List)
			case *ast.BlockStmt:
				out = append(out, block(x.List)...)
				continue
			case *ast.ExprStmt, *ast.AssignStmt, *ast.DeclStmt, *ast.IncDecStmt, *ast.DeferStmt, *ast.GoStmt, *ast.SendStmt:
				row.Kind, row.Text = "statement", flowText(s, stmt)
			case *ast.EmptyStmt:
				continue
			default:
				row.Kind, row.Text = "opaque", flowText(s, stmt)
			}
			out = append(out, row)
			if row.Kind == "return" || row.Kind == "opaque" {
				break
			}
		}
		return out
	}
	if body == nil {
		return nil
	}
	return block(body.List)
}

func semanticCallbackFlow(s sourceFile, handler ast.Expr) []SemanticFlow {
	if lit, ok := ast.Unparen(handler).(*ast.FuncLit); ok {
		return semanticFlow(s, lit.Body)
	}
	return nil
}
