package dbc

import (
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"slices"
	"strings"
	"testing"
)

const compareSrc = `package p

import "math"

type Point struct{ X, Y int }

func (p Point) Norm() int { return p.X*p.X + p.Y*p.Y }

var origin Point

const Max = 100

var _ = math.Pi

func F[T ~int](p Point, s []T, m map[string]int, x T) (r int) {
	return 0 // BODY
}
`

// TestCompareResolvers compares resolveIdents (scope lookup only) with
// types.CheckExpr on contract expressions for F above. Run with -v to
// see the table used in the README.
func TestCompareResolvers(t *testing.T) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "p.go", compareSrc, 0)
	if err != nil {
		t.Fatal(err)
	}
	conf := types.Config{Importer: importer.Default()}
	pkg, err := conf.Check("p", fset, []*ast.File{f}, nil)
	if err != nil {
		t.Fatal(err)
	}
	pos := f.Decls[len(f.Decls)-1].(*ast.FuncDecl).Body.Lbrace

	for _, test := range []struct {
		expr string
		// what each approach should determine
		lookupNeedsTypes, lookupUnresolved, lookupUnsupported int
		checkType                                             string // "" means a type error
	}{
		{expr: "len(s) > 0 && r == 0", checkType: "untyped bool"},
		{expr: "x < Max && Max < math.MaxInt", checkType: "untyped bool"},
		{expr: "p.X >= 0", lookupNeedsTypes: 1, checkType: "untyped bool"},
		{expr: "p.Norm() < Max", lookupNeedsTypes: 1, checkType: "untyped bool"},
		{expr: "p.Z > 0", lookupNeedsTypes: 1}, // no such field
		{expr: "p != origin", checkType: "untyped bool"},
		{expr: "p == Point{X: 1}", lookupNeedsTypes: 1, checkType: "untyped bool"},
		{expr: "m[\"a\"] > 0", checkType: "untyped bool"},
		{expr: "s[0] == x", checkType: "untyped bool"},
		{expr: "T(r) == x", checkType: "untyped bool"},
		{expr: "x + 1", checkType: "T"},                // not bool
		{expr: "p == 1"},                               // mismatched types
		{expr: "y > 0", lookupUnresolved: 1},           // undefined
		{expr: "math.maxInt > 0", lookupUnresolved: 1}, // unexported
		{expr: "func() bool { var y int; return y == 0 }()", lookupUnsupported: 1, checkType: "bool"},
	} {
		expr, err := parser.ParseExpr(test.expr)
		if err != nil {
			t.Fatal(err)
		}
		r := resolveIdents(pkg, pos, expr)

		info := &types.Info{Types: make(map[ast.Expr]types.TypeAndValue), Uses: make(map[*ast.Ident]types.Object)}
		checkType := ""
		if err := types.CheckExpr(fset, pkg, pos, expr, info); err == nil {
			checkType = info.Types[expr].Type.String()
			checkType = strings.TrimPrefix(checkType, "p.")
		}

		got := []int{len(r.needTypes), len(r.unresolved), len(r.unsupported)}
		want := []int{test.lookupNeedsTypes, test.lookupUnresolved, test.lookupUnsupported}
		if !slices.Equal(got, want) || checkType != test.checkType {
			t.Errorf("%s: lookup (needTypes, unresolved, unsupported) = %v, want %v; CheckExpr type %q, want %q",
				test.expr, got, want, checkType, test.checkType)
		}
		var names []string
		for id := range r.uses {
			names = append(names, id.Name)
		}
		slices.Sort(names)
		t.Logf("%-45s lookup: resolved %v needTypes %d unresolved %d unsupported %d | CheckExpr: %s",
			test.expr, names, len(r.needTypes), len(r.unresolved), len(r.unsupported), cmpOr(checkType, "error"))
	}
}

func cmpOr(s, def string) string {
	if s == "" {
		return def
	}
	return s
}
