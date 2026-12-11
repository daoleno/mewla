package computers

import "time"

// FastTimings shortens redial delays for tests.
func FastTimings() func() {
	saved := []time.Duration{sendTick, redialMin, loadEvery}
	sendTick, redialMin, loadEvery = 50*time.Millisecond, 50*time.Millisecond, 100*time.Millisecond
	return func() {
		sendTick, redialMin, loadEvery = saved[0], saved[1], saved[2]
	}
}
