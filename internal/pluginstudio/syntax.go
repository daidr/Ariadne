package pluginstudio

import (
	"fmt"

	"github.com/yuin/gopher-lua/ast"
)

// Check the parsed tree, never a textual blacklist. Only immutable locals,
// conditionals and acyclic expressions are admitted. In particular, no sparse
// numeric table keys, dynamic concatenation, loops or calls into user code.
func checkStatements(body []ast.Stmt) error {
	for _, stmt := range body {
		var err error
		switch s := stmt.(type) {
		case *ast.LocalAssignStmt:
			if err = names(s.Names, s.Line()); err == nil {
				err = expressions(s.Exprs...)
			}
		case *ast.ReturnStmt:
			err = expressions(s.Exprs...)
		case *ast.IfStmt:
			if err = expressions(s.Condition); err == nil {
				err = checkStatements(s.Then)
			}
			if err == nil {
				err = checkStatements(s.Else)
			}
		default:
			return fmt.Errorf("plugin.lua:%d: use local declarations, if or return", stmt.Line())
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func names(list []string, line int) error {
	for _, n := range list {
		if n == "math" || n == "string" {
			return fmt.Errorf("plugin.lua:%d: reserved name %s", line, n)
		}
	}
	return nil
}

func expressions(exprs ...ast.Expr) error {
	for _, expr := range exprs {
		var err error
		switch e := expr.(type) {
		case ast.ConstExpr, *ast.IdentExpr:
		case *ast.FunctionExpr:
			if err = names(e.ParList.Names, e.Line()); err == nil {
				err = checkStatements(e.Stmts)
			}
		case *ast.TableExpr:
			for _, f := range e.Fields {
				if _, ok := f.Key.(*ast.StringExpr); f.Key != nil && !ok {
					return fmt.Errorf("plugin.lua:%d: use named table fields", e.Line())
				}
				if err = expressions(f.Value); err != nil {
					return err
				}
			}
		case *ast.AttrGetExpr:
			err = expressions(e.Object, e.Key)
		case *ast.FuncCallExpr:
			if !safeCall(e) {
				return fmt.Errorf("plugin.lua:%d: only string.format and numeric math functions are available", e.Line())
			}
			err = expressions(e.Args...)
		case *ast.LogicalOpExpr:
			err = expressions(e.Lhs, e.Rhs)
		case *ast.RelationalOpExpr:
			err = expressions(e.Lhs, e.Rhs)
		case *ast.ArithmeticOpExpr:
			err = expressions(e.Lhs, e.Rhs)
		case *ast.UnaryMinusOpExpr:
			err = expressions(e.Expr)
		case *ast.UnaryNotOpExpr:
			err = expressions(e.Expr)
		default:
			return fmt.Errorf("plugin.lua:%d: unsupported expression; use string.format for text", expr.Line())
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func safeCall(call *ast.FuncCallExpr) bool {
	field, ok := call.Func.(*ast.AttrGetExpr)
	if !ok || call.Receiver != nil {
		return false
	}
	lib, ok := field.Object.(*ast.IdentExpr)
	if !ok {
		return false
	}
	k, ok := field.Key.(*ast.StringExpr)
	if !ok {
		return false
	}
	if lib.Value == "string" {
		return k.Value == "format"
	}
	switch k.Value {
	case "floor", "ceil", "min", "max", "abs", "sqrt", "pow":
		return lib.Value == "math"
	}
	return false
}
