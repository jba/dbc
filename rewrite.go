package dbc

import (
	"go/ast"

	"golang.org/x/tools/go/ast/astutil"
)

// rewrite replaces, in place, each subexpression x of e for which f
// returns (y, true) with y, and returns the resulting expression.
// Replaced subexpressions are not visited further.
func rewrite(e ast.Expr, f func(ast.Expr) (ast.Expr, bool)) ast.Expr {
	root := &ast.ParenExpr{X: e}
	astutil.Apply(root, func(c *astutil.Cursor) bool {
		x, ok := c.Node().(ast.Expr)
		if !ok || c.Node() == root {
			return true
		}
		// Don't replace the Sel of a selector, the Key of a key-value
		// pair in a composite literal, and similar non-expression
		// identifier positions.
		if _, isSel := c.Parent().(*ast.SelectorExpr); isSel && c.Name() == "Sel" {
			return false
		}
		if y, ok := f(x); ok {
			c.Replace(y)
			return false
		}
		return true
	}, nil)
	return root.X
}
