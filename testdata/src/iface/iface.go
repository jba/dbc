// Package iface has contracts on interface methods.
package iface

import "math"

const limit = 100

type impl struct{ n int }

func (i *impl) Len() int        { return i.n }
func (i *impl) Pop() int        { return 0 }
func (i *impl) Push(x int)      {}
func (i *impl) Cap() (c int)    { return limit }
func (i *impl) Grow(by int)     {}
func (i *impl) Limit() float64  { return math.MaxFloat64 }
func (i *impl) Shrink(by int)   {}
func (i *impl) Shadow(recv int) {}

// Stack is a stack of ints.
type Stack interface {
	Len() int

	//dbc:require recv.Len() > 0
	Pop() int

	//dbc:require x >= 0 && x < limit
	//dbc:ensure recv.Len() > 0
	Push(x int) // want Push:`require\["x >= 0 && x < limit"\]`

	//dbc:ensure c >= recv.Len()
	Cap() (c int)

	//dbc:require c > 0 // want `dbc: undefined: c`
	Grow(by int)

	//dbc:require recv.(*impl).n >= 0 && math.MaxFloat64 > 0
	Limit() float64

	//dbc:require by // want `dbc:require expression by is not boolean \(type int\)`
	Shrink(by int)

	//dbc:require recv > 0
	Shadow(recv int) // want Shadow:`require\["recv > 0"\]`
}

// Buf is generic; its contracts see its type parameter.
type Buf[T comparable] interface {
	//dbc:require x != *new(T) && recv.Get() != x
	Put(x T)
	Get() T
}

type Bad interface {
	//dbc:require r > 0 // want `dbc:require cannot refer to result r`
	M() (r int)
}

func Use(s Stack) {
	s.Push(-1) // want `call to Push violates precondition x >= 0 && x < limit`
	s.Push(3)
	s.Push(limit) // want `call to Push violates precondition x >= 0 && x < limit`
}

// Locals before a local interface are visible.
func Local(a int) {
	before := 1
	type L interface {
		//dbc:require x < a+before
		//dbc:require x < after // want `dbc: undefined: after`
		M(x int)
	}
	after := 2
	_, _, _ = before, after, L(nil)
}

type S struct {
	//dbc:require true // want `dbc:require must be in the doc comment of a function declaration or interface method`
	f func(int)
}
