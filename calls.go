package dbc

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/parser"
	"go/token"
	"go/types"
	"strings"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/types/typeutil"
)

// A requireFact records the preconditions of a function that can be
// evaluated at a call site by substituting the arguments: those that refer
// only to the function's parameters, constants, and predeclared identifiers.
//
// Each expression is stored as source text in which parameter i is written
// as the placeholder identifier _dbc_param_i and every reference to a named
// constant is replaced by the constant's value, so the text means the same
// thing in any package.
type requireFact struct {
	Exprs   []string
	Sources []string // the original directive arguments, for messages
}

func (*requireFact) AFact() {}

func (f *requireFact) String() string { return fmt.Sprintf("require%q", f.Sources) }

func placeholder(i int) string { return fmt.Sprintf("_dbc_param_%d", i) }

// exportRequireFacts exports a requireFact for each function with
// preconditions that can be evaluated at call sites.
func exportRequireFacts(pass *analysis.Pass, res *Result) {
	for fn, contracts := range res.Funcs {
		sig := fn.Signature()
		if sig.Variadic() || sig.TypeParams().Len() > 0 || genericRecv(sig) {
			continue // keep the prototype simple
		}
		var fact requireFact
		for _, c := range contracts {
			if c.Kind != Require {
				continue
			}
			if text, ok := freeze(c, sig); ok {
				fact.Exprs = append(fact.Exprs, text)
				fact.Sources = append(fact.Sources, types.ExprString(c.Expr))
			}
		}
		if len(fact.Exprs) > 0 {
			pass.ExportObjectFact(fn, &fact)
		}
	}
}

// genericRecv reports whether sig is a method of a generic type.
func genericRecv(sig *types.Signature) bool {
	if sig.Recv() == nil {
		return false
	}
	t := sig.Recv().Type()
	if p, ok := t.(*types.Pointer); ok {
		t = p.Elem()
	}
	n, ok := t.(*types.Named)
	return ok && n.TypeParams().Len() > 0
}

// freeze rewrites the expression of c into package-independent source
// text, as described at requireFact. It reports false if the expression
// refers to anything other than parameters of sig, constants, and
// predeclared objects.
//
// It works on the text of the directive, replacing the source ranges of
// parameters and constant subexpressions, so c.Expr is not modified.
func freeze(c *Contract, sig *types.Signature) (string, bool) {
	paramIndex := make(map[types.Object]int)
	for i := range sig.Params().Len() {
		paramIndex[sig.Params().At(i)] = i
	}
	type repl struct {
		start, end int
		text       string
	}
	var repls []repl
	off := func(p token.Pos) int { return int(p - c.Directive.ArgsPos) }
	ok := true
	var visit func(n ast.Node) bool
	visit = func(n ast.Node) bool {
		e, isExpr := n.(ast.Expr)
		if !isExpr || !ok {
			return ok
		}
		// A constant expression, including a qualified name like
		// math.MaxInt, is replaced by its value.
		if tv := c.Info.Types[e]; tv.Value != nil {
			if _, isLit := e.(*ast.BasicLit); !isLit {
				repls = append(repls, repl{off(e.Pos()), off(e.End()), constText(tv.Value)})
			}
			return false
		}
		switch e := e.(type) {
		case *ast.SelectorExpr:
			// Visit only the operand; Sel names a field or method.
			ast.Inspect(e.X, visit)
			return false
		case *ast.Ident:
			switch obj := c.Info.Uses[e]; {
			case obj == nil:
				// Not a use (e.g. a field name in a composite literal).
			case obj.Parent() == types.Universe:
				// Predeclared, like len or nil.
			default:
				if i, isParam := paramIndex[obj]; isParam {
					repls = append(repls, repl{off(e.Pos()), off(e.End()), placeholder(i)})
				} else {
					ok = false
				}
			}
		}
		return true
	}
	ast.Inspect(c.Expr, visit)
	if !ok {
		return "", false
	}
	// Replacements are in source order and do not overlap.
	text := c.Directive.Args
	for i := len(repls) - 1; i >= 0; i-- {
		r := repls[i]
		text = text[:r.start] + r.text + text[r.end:]
	}
	return text, true
}

// constText returns source text for the constant value v.
func constText(v constant.Value) string {
	switch v.Kind() {
	case constant.Bool:
		return v.String()
	case constant.Float:
		// ExactString may produce a fraction like 1/3, which would
		// be integer division in Go; make the numerator a float.
		if num, den, ok := strings.Cut(v.ExactString(), "/"); ok {
			return "(" + num + ".0/" + den + ")"
		}
	}
	return "(" + v.ExactString() + ")"
}

// checkCalls reports calls whose constant arguments violate a precondition
// of the callee: substituting the arguments for the parameters gives a
// constant false.
func checkCalls(pass *analysis.Pass) {
	for _, file := range pass.Files {
		ast.Inspect(file, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			// Callee includes calls of interface methods.
			fn, _ := typeutil.Callee(pass.TypesInfo, call).(*types.Func)
			var fact requireFact
			if fn == nil || !pass.ImportObjectFact(fn.Origin(), &fact) {
				return true
			}
			if call.Ellipsis.IsValid() || len(call.Args) != fn.Signature().Params().Len() {
				return true
			}
			for i, text := range fact.Exprs {
				if violated(pass, call, text) {
					pass.Reportf(call.Pos(), "call to %s violates precondition %s", fn.Name(), fact.Sources[i])
				}
			}
			return true
		})
	}
}

// violated reports whether the frozen precondition text, with the
// arguments of call substituted for the parameter placeholders, is the
// constant false when type-checked at the call.
func violated(pass *analysis.Pass, call *ast.CallExpr, text string) bool {
	expr, err := parser.ParseExpr(text)
	if err != nil {
		return false
	}
	args := make(map[string]ast.Expr)
	for i, arg := range call.Args {
		args[placeholder(i)] = arg
	}
	expr = rewrite(expr, func(e ast.Expr) (ast.Expr, bool) {
		if id, ok := e.(*ast.Ident); ok {
			if arg, ok := args[id.Name]; ok {
				return &ast.ParenExpr{X: arg}, true
			}
		}
		return nil, false
	})
	info := &types.Info{Types: make(map[ast.Expr]types.TypeAndValue)}
	// The arguments have positions in the caller's file, the rest of the
	// expression has none; CheckExpr uses only call.Pos() for scoping.
	if err := types.CheckExpr(pass.Fset, pass.Pkg, call.Pos(), expr, info); err != nil {
		return false
	}
	v := info.Types[expr].Value
	return v != nil && v.Kind() == constant.Bool && !constant.BoolVal(v)
}
