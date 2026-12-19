package ifaceuse

import "iface"

func Use(s iface.Stack) {
	s.Push(-5) // want `call to Push violates precondition x >= 0 && x < limit`
	s.Push(5)
}
