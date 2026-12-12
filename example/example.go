// Package example shows the dbc analyzer at work.
// Run: go run github.com/jba/dbc/cmd/dbc ./example
package example

import "math"

var _ = math.MaxInt // math is used only in contracts

// Sqrt returns the square root of x.
//
//dbc:require x >= 0
//dbc:require !math.IsInf(x, 1)
//dbc:ensure r*r <= x*(1+1e-9) && r >= 0
func Sqrt(x float64) (r float64) { return math.Sqrt(x) }

// Search returns the index of the first element of s that is >= v.
//
//dbc:require isSorted(s)
//dbc:ensure 0 <= i && i <= len(s)
func Search[E ~int | ~string](s []E, v E) (i int) {
	lo, hi := 0, len(s)
	//dbc:invariant 0 <= lo && lo <= hi && hi <= len(s)
	for lo < hi {
		mid := int(uint(lo+hi) >> 1)
		if s[mid] < v {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	return lo
}

func isSorted[E ~int | ~string](s []E) bool {
	for i := 1; i < len(s); i++ {
		if s[i] < s[i-1] {
			return false
		}
	}
	return true
}

// Clamp limits x to [lo, hi].
//
//dbc:require lo <= hi
//dbc:ensure lo <= r && r <= hi && r == y // deliberate error: y is undefined
func Clamp(x, lo, hi int) (r int) { return max(lo, min(x, hi)) }

// Use has two deliberate precondition violations.
func Use() {
	_ = Sqrt(-1)
	_ = Clamp(5, 10, 0)
	_ = Sqrt(2) // ok
}
