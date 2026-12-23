package computers

import "time"

// FastTimings shortens redial delays for tests.
func FastTimings() func() {
	saved := []time.Duration{sendTick, redialMin, loadEvery, factRetryEvery, signInRetryWait, disownGrace, disownSweep}
	sendTick, redialMin, loadEvery, factRetryEvery, signInRetryWait = 50*time.Millisecond, 50*time.Millisecond, 100*time.Millisecond, 100*time.Millisecond, 200*time.Millisecond
	disownGrace, disownSweep = 1500*time.Millisecond, 100*time.Millisecond
	return func() {
		sendTick, redialMin, loadEvery, factRetryEvery, signInRetryWait = saved[0], saved[1], saved[2], saved[3], saved[4]
		disownGrace, disownSweep = saved[5], saved[6]
	}
}

// ShortLedgerCalls makes an owner that takes longer than d to answer a ledger
// call one that did not answer in time (twice d for a call about an input).
func ShortLedgerCalls(d time.Duration) func() {
	saved := []time.Duration{ledgerCallTimeout, ledgerAdmissionTimeout}
	ledgerCallTimeout, ledgerAdmissionTimeout = d, 2*d
	return func() { ledgerCallTimeout, ledgerAdmissionTimeout = saved[0], saved[1] }
}

// LentWorkers are the Workers this computer runs for others, by id, with
// whether their owner said it does not have them.
func LentWorkers(m *Manager) map[string]bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := map[string]bool{}
	for id, record := range m.state.Lent {
		out[id] = record.DisownedAt != nil
	}
	return out
}

// FastQuiet shortens how long a link may answer nothing before it is not
// called online, and before it is opened anew.
func FastQuiet(quiet, renew time.Duration) func() {
	saved := []time.Duration{quietAfter, renewAfter, renewBusyAfter}
	quietAfter, renewAfter, renewBusyAfter = quiet, renew, 4*renew
	return func() { quietAfter, renewAfter, renewBusyAfter = saved[0], saved[1], saved[2] }
}
