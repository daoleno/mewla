package computers

import "time"

// FastTimings shortens redial delays for tests.
func FastTimings() func() {
	saved := []time.Duration{sendTick, redialMin}
	sendTick, redialMin = 50*time.Millisecond, 50*time.Millisecond
	return func() {
		sendTick, redialMin = saved[0], saved[1]
	}
}
