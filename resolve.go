package dbc

import (
	"go/ast"
	"go/token"
	"go/types"
)

// This file contains an alternative to types.CheckExpr, for comparison:
// resolving the identifiers of a contract expression using only
// parser.ParseExpr and Scope lookups. The analyzer does not use it.
// See the README for the comparison.

// A resolution is the result of resolveIdents.
type resolution struct {
	uses map[*ast.Ident]types.Object // identifiers resolved by scope lookup
	// unresolved lists identifiers that are not in scope.
	unresolved []*ast.Ident
	// needTypes lists identifiers that cannot be resolved without type
	// information: field and method names in selectors (other than
	// package-qualified names) and keys in composite literals.
	needTypes []*ast.Ident
	// unsupported lists nodes that introduce scopes of their own, such
	// as function literals, which this simple resolver does not handle.
	unsupported []ast.Node
}

// resolveIdents resolves the identifiers in expr as if expr appeared at pos
// in pkg, using the same scope that types.CheckExpr would use.
func resolveIdents(pkg *types.Package, pos token.Pos, expr ast.Expr) resolution {
	r := resolution{uses: make(map[*ast.Ident]types.Object)}
	scope := innermost(pkg, pos)
	var visit func(ast.Node) bool
	visit = func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.Ident:
			// LookupParent with a position sees only objects declared
			// before pos, exactly as the type checker does.
			if _, obj := scope.LookupParent(n.Name, pos); obj != nil {
				r.uses[n] = obj
			} else if n.Name != "_" {
				r.unresolved = append(r.unresolved, n)
			}
		case *ast.SelectorExpr:
			if x, ok := n.X.(*ast.Ident); ok {
				if _, obj := scope.LookupParent(x.Name, pos); obj != nil {
					if pn, ok := obj.(*types.PkgName); ok {
						// A qualified identifier: look in the package.
						r.uses[x] = pn
						if obj := pn.Imported().Scope().Lookup(n.Sel.Name); obj != nil && obj.Exported() {
							r.uses[n.Sel] = obj
						} else {
							r.unresolved = append(r.unresolved, n.Sel)
						}
						return false
					}
				}
			}
			// A field or method: we would need the type of n.X.
			ast.Inspect(n.X, visit)
			r.needTypes = append(r.needTypes, n.Sel)
			return false
		case *ast.KeyValueExpr:
			// In a struct literal the key is a field name; in a map or
			// slice literal it is an expression. We can't tell which
			// without the type of the literal.
			if id, ok := n.Key.(*ast.Ident); ok {
				r.needTypes = append(r.needTypes, id)
			} else {
				ast.Inspect(n.Key, visit)
			}
			ast.Inspect(n.Value, visit)
			return false
		case *ast.FuncLit:
			r.unsupported = append(r.unsupported, n)
			return false
		}
		return true
	}
	ast.Inspect(expr, visit)
	return r
}

// innermost returns the innermost scope of pkg containing pos,
// computed as types.CheckExpr does.
func innermost(pkg *types.Package, pos token.Pos) *types.Scope {
	for fscope := range pkg.Scope().Children() {
		if s := fscope.Innermost(pos); s != nil {
			return s
		}
	}
	return pkg.Scope()
}
