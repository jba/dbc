package a

import (
	"math"
	"strings"
)

// The compiler does not see directives, so an import used only in a
// contract would be "imported and not used".
var (
	_ = math.MaxInt32
	_ = strings.HasPrefix
)

var limit = 10

const third = 1.0 / 3

// Index returns s[i].
//
//dbc:require i >= 0 && i < len(s)
//dbc:ensure r == s[i]
func Index[T comparable](s []T, i int) (r T) { return s[i] }

// Params, globals, imported constants and functions are all in scope.
//
//dbc:require x < math.MaxInt32 && x < limit
//dbc:require strings.HasPrefix(name, "x")
//dbc:ensure n >= 0
func Global(x int, name string) (n int) { return 0 }

// Positive requires a positive argument; callers are checked.
//
//dbc:require x > 0 // a trailing comment is allowed
//dbc:require x < math.MaxInt8 && f < third*3
func Positive(x int, f float64) {} // want Positive:`require\["x > 0" "x < math.MaxInt8 && f < third \* 3"\]`

type T struct{ n int }

// Methods see their receiver.
//
//dbc:require t.n > 0
//dbc:ensure t.n == 0
func (t *T) Reset() { t.n = 0 }

//dbc:require x + 1 // want `dbc:require expression x \+ 1 is not boolean \(type int\)`
func NotBool(x int) {}

//dbc:require y > 0 // want `dbc: undefined: y`
func Undefined(x int) {}

//dbc:require r > 0 // want `dbc:require cannot refer to result r`
func UsesResult() (r int) { return 1 }

//dbc:require x > ( // want `dbc: syntax error: expected operand, found 'EOF'`
func Syntax(x int) {}

//dbc:require x.missing // want `dbc: x.missing undefined`
func Field(x T) {}

//dbc:require // want `dbc:require requires a boolean expression`
func Empty() {}

//dbc:frobnicate x // want `dbc: unknown directive //dbc:frobnicate`
func Unknown(x int) {}

// gofmt rewrites a malformed directive in a doc comment, like "//dbc: x",
// into an ordinary comment by inserting a space after the slashes.
// It leaves comments inside function bodies alone.
func Malformed(x int) {
	//dbc: x > 0 // want `dbc: malformed directive`
	for range x {
	}
}

//dbc:require x > 0 // want `dbc:require on function NoBody, which has no body`
func NoBody(x int)

//dbc:invariant true // want `dbc:invariant must immediately precede a for statement`
var notALoop int

// Local variables declared after the function starts are not visible.
//
//dbc:ensure local > 0 // want `dbc: undefined: local`
func Local() {
	local := 1
	_ = local
}

func Loops(s []int) int {
	lo, hi := 0, len(s)
	//dbc:invariant 0 <= lo && lo <= hi && hi <= len(s)
	for lo < hi {
		lo++
	}

	sum := 0
	//dbc:invariant i >= 0 && sum >= 0
	for i, v := range s {
		sum += v * i
	}

	//dbc:invariant later > 0 // want `dbc: undefined: later`
	for range 3 {
		later := 1
		_ = later
	}

	//dbc:invariant sum // want `dbc:invariant expression sum is not boolean \(type int\)`
	for range 3 {
	}
	return sum
}

func Calls() {
	Positive(1, 0)
	Positive(0, 0)       // want `call to Positive violates precondition x > 0`
	Positive(-3+2, 0)    // want `call to Positive violates precondition x > 0`
	Positive(200, 0)     // want `call to Positive violates precondition x < math.MaxInt8 && f < third \* 3`
	Positive(1, 1)       // want `call to Positive violates precondition x < math.MaxInt8 && f < third \* 3`
	Positive(limit, 0.5) // not constant: not checked
	Global(1<<40, "x")   // refers to a global: not checked at call sites
}
