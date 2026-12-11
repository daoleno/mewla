package computers

import "time"

// FastTimings shortens redial delays for tests.
func FastTimings() func() {
	saved := []time.Duration{sendTick, redialMin, loadEvery, factRetryEvery}
	sendTick, redialMin, loadEvery, factRetryEvery = 50*time.Millisecond, 50*time.Millisecond, 100*time.Millisecond, 100*time.Millisecond
	return func() {
		sendTick, redialMin, loadEvery, factRetryEvery = saved[0], saved[1], saved[2], saved[3]
	}
}

// ShortLedgerCalls makes an owner that takes longer than d to answer a ledger
// call one that did not answer in time.
func ShortLedgerCalls(d time.Duration) func() {
	saved := ledgerCallTimeout
	ledgerCallTimeout = d
	return func() { ledgerCallTimeout = saved }
}
