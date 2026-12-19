// Package dbc is a prototype design-by-contract analyzer.
//
// Contracts are written as directives whose argument is a Go boolean
// expression:
//
//	//dbc:require x >= 0 && x < len(s)
//	//dbc:ensure r != nil
//	func F[T any](s []T, x int) (r *T) { ... }
//
//	//dbc:invariant lo <= hi
//	for lo < hi { ... }
//
// require and ensure apply to the function declaration or interface method
// they document. In a contract of an interface method, recv denotes the
// receiver, unless a parameter or result has that name:
//
//	type Stack interface {
//		//dbc:require recv.Len() > 0
//		Pop() int
//	}
//
// invariant applies to the for or range statement it precedes.
//
// An expression may refer to anything in scope at the start of the function
// body (for require and ensure; for an interface method, its parameters,
// results and anything in scope where the interface appears) or the loop body (for invariant): parameters,
// results, type parameters, package-level declarations, and imported
// packages. A require may not refer to results.
//
// The analyzer type-checks each expression with [types.CheckExpr] at the
// position where it applies and reports expressions that are malformed,
// fail to type-check, or are not boolean. It also exports the preconditions
// of each function as a fact and reports calls whose constant arguments
// make a precondition false.
package dbc

import (
	"fmt"
	"go/ast"
	"go/scanner"
	"go/token"
	"go/types"
	"reflect"

	"github.com/jba/directives"
	"golang.org/x/tools/go/analysis"
)

// DirectivePath identifies dbc to [directives.Inspector.FilterPath]. A file
// can replace the directive prefix "dbc" with
//
//	//go:directive PREFIX github.com/jba/dbc
const DirectivePath = "github.com/jba/dbc"

// RecvName is the name by which a contract of an interface method refers to
// the method's receiver.
const RecvName = "recv"

// Analyzer checks dbc contracts.
var Analyzer = &analysis.Analyzer{
	Name:       "dbc",
	Doc:        "check design-by-contract directives (//dbc:require, //dbc:ensure, //dbc:invariant)",
	URL:        "https://github.com/jba/dbc",
	Run:        run,
	Requires:   []*analysis.Analyzer{directives.Analyzer},
	ResultType: reflect.TypeFor[*Result](),
	FactTypes:  []analysis.Fact{new(requireFact)},
}

// Kind is the kind of a contract.
type Kind string

const (
	Require   Kind = "require"
	Ensure    Kind = "ensure"
	Invariant Kind = "invariant"
)

// A Contract is a checked contract directive.
type Contract struct {
	Kind      Kind
	Directive ast.Directive
	// Expr is the parsed expression. Its positions are those of the
	// directive in the source file.
	Expr ast.Expr
	// Info holds the type information recorded by type-checking Expr,
	// including the object each identifier in Expr refers to.
	Info *types.Info
}

// Result is the result of the analyzer: the well-formed contracts of
// the package, for use by other analyzers.
type Result struct {
	Funcs map[*types.Func][]*Contract // require and ensure
	Loops map[ast.Stmt][]*Contract    // invariant; keys are *ast.ForStmt or *ast.RangeStmt
}

func run(pass *analysis.Pass) (any, error) {
	res := &Result{
		Funcs: make(map[*types.Func][]*Contract),
		Loops: make(map[ast.Stmt][]*Contract),
	}
	in := pass.ResultOf[directives.Analyzer].(*directives.Inspector).
		FilterPath(DirectivePath, "dbc", string(Require), string(Ensure), string(Invariant))
	// Malformed directives and those with unknown names.
	for _, e := range in.Errors() {
		pass.Report(analysis.Diagnostic{Pos: e.Pos, End: e.End, Message: "dbc: " + e.Msg})
	}
	for d := range in.All() {
		checkDirective(pass, res, in.Node(d), d)
	}
	exportRequireFacts(pass, res)
	checkCalls(pass)
	return res, nil
}

// checkDirective checks one directive, which is associated with node,
// and adds it to res if it is well formed.
func checkDirective(pass *analysis.Pass, res *Result, node ast.Node, d ast.Directive) {
	kind := Kind(d.Name) // FilterPath has checked it
	if onlyComments(d.Args) {
		pass.Reportf(d.Pos(), "dbc:%s requires a boolean expression", kind)
		return
	}

	// Determine where to check the expression. For a function or loop,
	// it is the start of the body, so that parameters, results and
	// loop variables are in scope.
	var pos token.Pos
	var method *ast.Field // an interface method, checked with CheckMethodExpr
	var fn *types.Func
	switch kind {
	case Require, Ensure:
		var name *ast.Ident
		switch n := node.(type) {
		case *ast.FuncDecl:
			if n.Body == nil {
				pass.Reportf(d.Pos(), "dbc:%s on function %s, which has no body", kind, n.Name.Name)
				return
			}
			pos = n.Body.Lbrace
			name = n.Name
		case *ast.Field:
			if _, ok := n.Type.(*ast.FuncType); ok && len(n.Names) == 1 {
				method, name = n, n.Names[0]
			}
		}
		if name == nil {
			pass.Reportf(d.Pos(), "dbc:%s must be in the doc comment of a function declaration or interface method", kind)
			return
		}
		obj := pass.TypesInfo.Defs[name]
		if obj == nil {
			return // type error in the declaration
		}
		fn, _ = obj.(*types.Func)
		if fn == nil {
			// A struct field of function type.
			pass.Reportf(d.Pos(), "dbc:%s must be in the doc comment of a function declaration or interface method", kind)
			return
		}
	case Invariant:
		var body *ast.BlockStmt
		switch loop := node.(type) {
		case *ast.ForStmt:
			body = loop.Body
		case *ast.RangeStmt:
			body = loop.Body
		default:
			pass.Reportf(d.Pos(), "dbc:invariant must immediately precede a for statement")
			return
		}
		pos = body.Lbrace
	}

	c, err := checkExpr(pass, d, func(expr ast.Expr, info *types.Info) error {
		if method != nil {
			// The receiver of an interface method has no name;
			// contracts call it recv.
			return directives.CheckMethodExpr(pass, method, RecvName, expr, info)
		}
		return types.CheckExpr(pass.Fset, pass.Pkg, pos, expr, info)
	})
	if err != nil {
		pass.Report(*err)
		return
	}
	c.Kind = kind

	switch kind {
	case Require:
		// A precondition is evaluated before the body runs,
		// so it cannot depend on the results.
		results := fn.Signature().Results()
		for id, obj := range c.Info.Uses {
			for i := range results.Len() {
				if obj == results.At(i) {
					pass.Report(analysis.Diagnostic{Pos: id.Pos(), End: id.End(),
						Message: fmt.Sprintf("dbc:require cannot refer to result %s", id.Name)})
					return
				}
			}
		}
		res.Funcs[fn] = append(res.Funcs[fn], c)
	case Ensure:
		res.Funcs[fn] = append(res.Funcs[fn], c)
	case Invariant:
		res.Loops[node.(ast.Stmt)] = append(res.Loops[node.(ast.Stmt)], c)
	}
}

// checkExpr parses the argument of d as an expression and type-checks it
// with check. It reports an error unless the expression is a boolean value.
func checkExpr(pass *analysis.Pass, d ast.Directive, check func(ast.Expr, *types.Info) error) (*Contract, *analysis.Diagnostic) {
	// The positions of expr are those of the directive in the source.
	expr, err := directives.ParseArgsExpr(d)
	if err != nil {
		perr := err.(*directives.ParseError)
		return nil, &analysis.Diagnostic{Pos: perr.Pos, Message: "dbc: syntax error: " + perr.Msg}
	}
	c := &Contract{Directive: d, Expr: expr}

	// types.CheckExpr resolves identifiers in the scope that contains pos,
	// seeing only objects declared before pos, and records the result
	// in info. The positions of expr itself are ignored for lookup.
	c.Info = &types.Info{
		Types: make(map[ast.Expr]types.TypeAndValue),
		Uses:  make(map[*ast.Ident]types.Object),
	}
	if err := check(expr, c.Info); err != nil {
		p, msg := d.ArgsPos, err.Error()
		if terr, ok := err.(types.Error); ok && terr.Pos.IsValid() {
			p, msg = terr.Pos, terr.Msg
		}
		return nil, &analysis.Diagnostic{Pos: p, Message: "dbc: " + msg}
	}
	tv := c.Info.Types[expr]
	if b, ok := tv.Type.Underlying().(*types.Basic); !tv.IsValue() || !ok || b.Info()&types.IsBoolean == 0 {
		return nil, &analysis.Diagnostic{Pos: expr.Pos(), End: expr.End(),
			Message: fmt.Sprintf("dbc:%s expression %s is not boolean (type %s)", d.Name, types.ExprString(expr), tv.Type)}
	}
	return c, nil
}

// onlyComments reports whether src contains no Go tokens other than comments.
// Directive arguments are parsed as Go source, so a directive may end with
// a comment: //dbc:require x > 0 // x is a count.
func onlyComments(src string) bool {
	var s scanner.Scanner
	fset := token.NewFileSet()
	s.Init(fset.AddFile("", -1, len(src)), []byte(src), nil, 0) // comments are skipped
	for {
		switch _, tok, lit := s.Scan(); {
		case tok == token.EOF:
			return true
		case tok == token.SEMICOLON && lit == "\n":
			// automatically inserted
		default:
			return false
		}
	}
}
