package computers

import "time"

// FastTimings shortens redial delays for tests.
func FastTimings() func() {
	saved := []time.Duration{sendTick, redialMin, loadEvery, factRetryEvery, signInRetryWait}
	sendTick, redialMin, loadEvery, factRetryEvery, signInRetryWait = 50*time.Millisecond, 50*time.Millisecond, 100*time.Millisecond, 100*time.Millisecond, 200*time.Millisecond
	return func() {
		sendTick, redialMin, loadEvery, factRetryEvery, signInRetryWait = saved[0], saved[1], saved[2], saved[3], saved[4]
	}
}

// ShortLedgerCalls makes an owner that takes longer than d to answer a ledger
// call one that did not answer in time (twice d for a call about an input).
func ShortLedgerCalls(d time.Duration) func() {
	saved := []time.Duration{ledgerCallTimeout, ledgerAdmissionTimeout}
	ledgerCallTimeout, ledgerAdmissionTimeout = d, 2*d
	return func() { ledgerCallTimeout, ledgerAdmissionTimeout = saved[0], saved[1] }
}
