# dbc: a design-by-contract analyzer prototype

This is a prototype [go/analysis](https://pkg.go.dev/golang.org/x/tools/go/analysis)
analyzer for contracts written as Go directives whose argument is an arbitrary
Go boolean expression:

```go
//dbc:require x >= 0
//dbc:ensure r*r <= x*(1+1e-9) && r >= 0
func Sqrt(x float64) (r float64) { ... }

func Search[E ~int | ~string](s []E, v E) (i int) {
	lo, hi := 0, len(s)
	//dbc:invariant 0 <= lo && lo <= hi && hi <= len(s)
	for lo < hi { ... }
}
```

It exists to explore how a tool can associate directives with code
(using [github.com/jba/directives](https://github.com/jba/directives)) and resolve and type-check
references to Go symbols inside directive arguments.

```
go run github.com/jba/dbc/cmd/dbc ./example
example/example.go:46:41: dbc: undefined: y
example/example.go:51:6: call to Sqrt violates precondition x >= 0
example/example.go:52:6: call to Clamp violates precondition lo <= hi
```

## Directives

| Directive | Applies to | Expression may refer to |
|---|---|---|
| `//dbc:require E` | the function declaration or interface method it documents | anything in scope at the start of the function body: receiver, type parameters, parameters, package-level declarations, imported packages, predeclared identifiers. Not results. |
| `//dbc:ensure E` | the function declaration or interface method it documents | the same, plus named results |
| `//dbc:invariant E` | the `for` or `range` statement it immediately precedes | anything in scope at the start of the loop body, including loop variables and locals declared before the loop |

For an interface method, the expression sees the method's parameters and
named results, the type parameters of a generic interface, and everything in
scope where the interface appears. Since the receiver has no name, `recv`
denotes it (unless a parameter is named `recv`); its type is the interface
type, instantiated with its own type parameters if generic:

```go
type Stack interface {
	//dbc:require recv.Len() > 0
	Pop() int
	//dbc:require x >= 0 && x < limit
	Push(x int)
}
```

Go makes an interface method's parameters visible at no position, so
`types.CheckExpr` can't be used; dbc calls `directives.CheckMethodExpr`,
which type-checks in a synthetic package with the same import path whose
scope holds the visible objects. Preconditions of interface methods are
exported as facts and checked at calls through the interface
(`s.Push(-1)`), in any package.

The analyzer reports directives that are malformed, unknown, misplaced, have no
expression, don't parse, don't type-check, or aren't boolean, with positions
pointing into the directive's text. It also exports each function's
preconditions as a fact and reports calls whose constant arguments make a
precondition false (`Sqrt(-1)` above), within and across packages.

The analyzer's `Result` gives other analyzers the parsed and type-checked
contracts (`map[*types.Func][]*Contract` and `map[ast.Stmt][]*Contract`).

## How it works

1. **Association.** The analyzer requires `directives.Analyzer` and selects
   its directives with
   `FilterPath("github.com/jba/dbc", "dbc", "require", "ensure", "invariant")`,
   so a file can rename the prefix with
   `//go:directive PREFIX github.com/jba/dbc`. Malformed directives
   (`//dbc: x`) and unknown names (`//dbc:frobnicate`) come back as
   `Errors()`, which are reported as is. `Node(d)` gives the AST node of each
   directive, and the node type decides validity: `*ast.FuncDecl` for
   `require`/`ensure`, `*ast.ForStmt`/`*ast.RangeStmt` for `invariant`.

2. **Parsing.** `directives.ParseArgsExpr` parses `Directive.Args` so that the
   expression's positions are those of the directive in the source file.
   Syntax and type errors, and positions recorded in `Info`, need no mapping.

3. **Resolution and type checking.** `types.CheckExpr(fset, pass.Pkg, pos, expr, info)`
   type-checks the expression "as if it had appeared at position pos". `pos` is
   the `{` of the function body (or loop body). This one call:
   - finds the innermost scope containing `pos`, so parameters, results, type
     parameters and loop variables are visible, then file scope (imports),
     package scope, and universe;
   - honors declaration order: a local declared after `pos` is reported as
     undefined, just like the compiler would;
   - resolves selectors fully: package-qualified names (`math.MaxInt`), fields
     and methods including promoted ones (`p.X`, `p.Norm()`), with
     export rules;
   - type-checks everything: operator types, calls, conversions, generic types;
   - records the result in `info`: `info.Uses` maps each identifier to its
     `types.Object`; `info.Types[expr]` gives the expression's type (and constant
     value, if any).

   Then "is it boolean" is one check: `info.Types[expr].Type.Underlying()` is a
   `*types.Basic` with `IsBoolean`. (For a comparison the type is
   `untyped bool`.) A `require` that refers to a result is found by looking
   for result variables among `info.Uses`.

4. **Call-site checking.** For a precondition that refers only to parameters,
   constants and predeclared identifiers, the analyzer "freezes" it into
   package-independent text: parameters become placeholders and constant
   subexpressions (including `math.MaxInt8` or a package constant) are
   replaced by their values, using `info.Types[e].Value`. That text is
   exported as a fact. At each static call, the caller's argument expressions
   are substituted for the placeholders and the result is type-checked with
   `CheckExpr` at the call's position. If its constant value is `false`, the
   call is reported.

## CheckExpr vs. ParseExpr + Scope.Lookup

`resolve.go` implements the alternative: walk the parsed expression and look up
each identifier with `Scope.LookupParent(name, pos)` in the scope `CheckExpr`
would use (`Scope.Innermost`). It is *not* used by the analyzer;
`TestCompareResolvers` (run with `-v`) compares the two on expressions in the
context of

```go
func F[T ~int](p Point, s []T, m map[string]int, x T) (r int)
```

| Expression | Scope lookup only | CheckExpr |
|---|---|---|
| `len(s) > 0 && r == 0` | resolves `len`, `r`, `s` | `untyped bool` |
| `x < Max && Max < math.MaxInt` | resolves all (qualified name via the imported package's scope) | `untyped bool` |
| `p.X >= 0` | `p` only; `X` needs the type of `p` | `untyped bool` |
| `p.Norm() < Max` | `Norm` needs types | `untyped bool` |
| `p.Z > 0` (no such field) | can't tell | error |
| `p == Point{X: 1}` | the key `X` needs the literal's type | `untyped bool` |
| `x + 1` | resolves `x`, but can't tell it's not boolean | `T`, so not boolean |
| `p == 1` | resolves `p`; can't detect the mismatch | error |
| `y > 0` | unresolved | error |
| `math.maxInt > 0` | unresolved (unexported) | error |
| `func() bool { var y int; return y == 0 }()` | needs its own scope handling | `bool` |

Scope lookup gets the *roots* right: everything a bare identifier can mean,
with the same declaration-order rule as the compiler, because `LookupParent`
with a position is exactly what the type checker uses. It can't go further.
Fields, methods, composite-literal keys, local scopes inside the expression
and the type of the result all need type checking, and implementing those is
reimplementing `go/types`. `CheckExpr` is the type checker's own entry point
for this, and does everything in one call with no extra code.

The scope-lookup approach is the right tool only when the directive language is
a list of names rather than expressions (like checklocks' `f.mu` or
gomemsafe's parameter names), and even then `LookupFieldOrMethod` is needed for
the selectors.

## Findings

Things this prototype ran into that matter for directive design in general:

- **Imports used only in directives are "imported and not used".** The
  compiler doesn't see directives, so a file whose only use of `math` is in
  `//dbc:require x < math.MaxInt` doesn't compile. The prototype's tests and
  example add `var _ = math.MaxInt`. A real design would need a way to mark
  such imports, or the compiler would have to know about directive arguments.
  (The same problem was raised for the `@annotation` proposal.)
- **gofmt turns malformed directives in doc comments into ordinary comments.**
  `//dbc: x > 0` (space after the colon) above a function is rewritten by gofmt
  to `// dbc: x > 0`, because doc-comment reformatting adds a space after `//`
  unless the line is a well-formed directive. Comments inside function bodies
  are left alone. So "malformed directive" errors are mostly seen for
  code that hasn't been gofmt'd, or for `invariant`.
- **Trailing comments come for free.** Because `Args` is parsed as Go source,
  `//dbc:require x > 0 // x counts bytes` works: the parser skips the comment.
  The analyzer prints `types.ExprString(expr)` rather than the raw `Args`, and
  treats an argument consisting only of a comment as empty.
- **CheckExpr needs source scopes.** It relies on the position information of
  the scope tree, which exists only for packages type-checked from source.
  That's fine for the package being analyzed, but a contract can't be
  re-checked in an importing package (which has only export data, so no
  position-indexed scopes). That's why the call-site check exports frozen,
  package-independent text as a fact rather than re-resolving the original
  expression.
- **Expression positions.** `CheckExpr` resolves names using its `pos`
  argument, not the expression's own positions, so the expression can be
  parsed with any `FileSet`. `directives.ParseArgsExpr` parses it in a private
  `FileSet` whose positions coincide with the source's, so `pass.Fset` can be
  used for errors. `CheckExpr` returns only the first error.
- **`untyped bool`.** The doc for `CheckExpr` notes that untyped constants aren't
  converted to a context type; for comparisons the recorded type is
  `untyped bool`, so the boolean check must look at the underlying basic kind,
  not compare with `types.Typ[types.Bool]`.
- **Unnamed results can't be referenced** by `ensure`. A real design might
  predeclare a name like `result` (by type-checking in a synthetic scope whose
  parent is the function scope, which `CheckExpr` doesn't support directly).
- **Where `invariant` attaches.** `NewCommentMap` attaches a comment on its own
  line before a loop to the loop statement. A trailing comment on the `for`
  line (`for ... { //dbc:invariant ...`) attaches to the first statement in the
  body instead, and is reported as misplaced.

## Limitations of the prototype

- Contracts are only checked for well-formedness; nothing is verified or
  instrumented, except the constant-argument call check.
- The call check skips methods of generic types, variadic functions, generic functions, and
  preconditions that mention globals or non-constant package-level functions.
- There is no `old(x)` for postconditions.
