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
// require and ensure apply to the function declaration they document.
// invariant applies to the for or range statement it precedes.
//
// An expression may refer to anything in scope at the start of the function
// body (for require and ensure) or the loop body (for invariant): parameters,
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
	"go/parser"
	"go/scanner"
	"go/token"
	"go/types"
	"reflect"

	"golang.org/x/tools/go/analysis"

	"github.com/jba/dbc/internal/directives"
)

// Analyzer checks dbc contracts.
var Analyzer = &analysis.Analyzer{
	Name:       "dbc",
	Doc:        "check design-by-contract directives (//dbc:require, //dbc:ensure, //dbc:invariant)",
	URL:        "https://github.com/jba/dbc",
	Run:        run,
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
	// Expr is the parsed expression. Its positions are not those of
	// the source file; use Directive.ArgsPos to locate it.
	Expr ast.Expr
	// Info holds the type information recorded by type-checking Expr,
	// including the object each identifier in Expr refers to.
	Info *types.Info

	efset *token.FileSet // FileSet for the positions of Expr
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
	for _, file := range pass.Files {
		for node, list := range directives.ExtractDirectives(pass.Fset, file, "dbc") {
			for _, d := range list {
				checkDirective(pass, res, node, d)
			}
		}
	}
	exportRequireFacts(pass, res)
	checkCalls(pass)
	return res, nil
}

// checkDirective checks one directive, which ExtractDirectives associated
// with node, and adds it to res if it is well formed.
func checkDirective(pass *analysis.Pass, res *Result, node ast.Node, d ast.Directive) {
	kind := Kind(d.Name)
	switch kind {
	case "":
		pass.Reportf(d.Pos(), "malformed dbc directive")
		return
	case Require, Ensure, Invariant:
	default:
		pass.Reportf(d.Pos(), "unknown dbc directive %q", d.Name)
		return
	}
	if onlyComments(d.Args) {
		pass.Reportf(d.Pos(), "dbc:%s requires a boolean expression", kind)
		return
	}

	// Determine the position at which to check the expression.
	// It must be inside the body, so that parameters, results and
	// loop variables are in scope.
	var pos token.Pos
	var fn *types.Func
	switch kind {
	case Require, Ensure:
		decl, ok := node.(*ast.FuncDecl)
		if !ok {
			pass.Reportf(d.Pos(), "dbc:%s must be in the doc comment of a function declaration", kind)
			return
		}
		if decl.Body == nil {
			pass.Reportf(d.Pos(), "dbc:%s on function %s, which has no body", kind, decl.Name.Name)
			return
		}
		pos = decl.Body.Lbrace
		fn, _ = pass.TypesInfo.Defs[decl.Name].(*types.Func)
		if fn == nil {
			return // type error in the declaration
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

	c, err := checkExpr(pass, pos, d)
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
					pass.Report(diagAt(d, c, id.Pos(), id.End(),
						fmt.Sprintf("dbc:require cannot refer to result %s", id.Name)))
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
// as if it appeared at pos. It reports an error unless the expression is
// a boolean value.
func checkExpr(pass *analysis.Pass, pos token.Pos, d ast.Directive) (*Contract, *analysis.Diagnostic) {
	// Parse with a private FileSet: the expression gets positions in a
	// synthetic file, which diagAt maps back into the directive.
	efset := token.NewFileSet()
	expr, err := parser.ParseExprFrom(efset, "", d.Args, 0)
	c := &Contract{Directive: d, Expr: expr, efset: efset}
	if err != nil {
		p := d.ArgsPos
		msg := err.Error()
		if el, ok := err.(scanner.ErrorList); ok && len(el) > 0 {
			p = d.ArgsPos + token.Pos(el[0].Pos.Offset)
			msg = el[0].Msg
		}
		return nil, &analysis.Diagnostic{Pos: p, Message: "dbc: syntax error: " + msg}
	}

	// CheckExpr resolves identifiers in the scope that contains pos,
	// seeing only objects declared before pos, and records the result
	// in info. The positions of expr itself are ignored for lookup.
	c.Info = &types.Info{
		Types: make(map[ast.Expr]types.TypeAndValue),
		Uses:  make(map[*ast.Ident]types.Object),
	}
	if err := types.CheckExpr(efset, pass.Pkg, pos, expr, c.Info); err != nil {
		if terr, ok := err.(types.Error); ok {
			d := diagAt(d, c, terr.Pos, token.NoPos, "dbc: "+terr.Msg)
			return nil, &d
		}
		return nil, &analysis.Diagnostic{Pos: d.ArgsPos, Message: "dbc: " + err.Error()}
	}
	tv := c.Info.Types[expr]
	if b, ok := tv.Type.Underlying().(*types.Basic); !tv.IsValue() || !ok || b.Info()&types.IsBoolean == 0 {
		d := diagAt(d, c, expr.Pos(), expr.End(),
			fmt.Sprintf("dbc:%s expression %s is not boolean (type %s)", d.Name, types.ExprString(expr), tv.Type))
		return nil, &d
	}
	return c, nil
}

// diagAt returns a diagnostic for positions start and end (which may be NoPos)
// in c.Expr, mapped back to the directive's location in the source.
func diagAt(d ast.Directive, c *Contract, start, end token.Pos, msg string) analysis.Diagnostic {
	mapPos := func(p token.Pos) token.Pos {
		if !p.IsValid() {
			return token.NoPos
		}
		return d.ArgsPos + token.Pos(c.efset.Position(p).Offset)
	}
	diag := analysis.Diagnostic{Pos: mapPos(start), End: mapPos(end), Message: msg}
	if !diag.Pos.IsValid() {
		diag.Pos = d.ArgsPos
	}
	return diag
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
