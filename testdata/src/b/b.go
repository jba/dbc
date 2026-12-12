package b

import "a"

const zero = 0

func Calls(n int) {
	a.Positive(n, 0)
	a.Positive(zero, 0) // want `call to Positive violates precondition x > 0`
	a.Positive(1, 0)
}
