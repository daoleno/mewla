package main

import (
	"testing"
	"time"
)

// A CLI call waits at least as long as the work it waits for is allowed to
// take, so a slow success is never reported as a failure (a run on another
// computer, an input to a Worker there, a spawn there).
func TestCLICallsWaitAsLongAsTheirWork(t *testing.T) {
	if got := computersControlTimeout("run", 15*time.Minute); got <= 15*time.Minute {
		t.Fatalf("computers run -timeout 15m waits %s", got)
	}
	if got := computersControlTimeout("run", 2*time.Minute); got <= 2*time.Minute {
		t.Fatalf("computers run with the default timeout waits %s", got)
	}
	if got := computersControlTimeout("list", 0); got != 30*time.Second {
		t.Fatalf("computers list waits %s", got)
	}
	if got := workerSendControlTimeout("rw-0123456789abcdef01"); got <= 3*time.Minute {
		t.Fatalf("worker send to a Worker on another computer waits %s", got)
	}
	if got := workerSendControlTimeout("mh-0123456789abcdef01234567"); got != 30*time.Second {
		t.Fatalf("worker send to a local Worker waits %s", got)
	}
	if got := workerReadControlTimeout("rw-0123456789abcdef01"); got <= 40*time.Second {
		t.Fatalf("worker capture of a Worker on another computer waits %s", got)
	}
	if got := workerReadControlTimeout("mh-0123456789abcdef01234567"); got != 30*time.Second {
		t.Fatalf("worker capture of a local Worker waits %s", got)
	}
	if got := workerCloseControlTimeout("rw-0123456789abcdef01"); got <= 2*20*time.Second+3*time.Minute {
		t.Fatalf("worker close of a Worker on another computer waits %s", got)
	}
	if got := workerCloseControlTimeout("mh-0123456789abcdef01234567"); got != 30*time.Second {
		t.Fatalf("worker close of a local Worker waits %s", got)
	}
	if got := workerSpawnControlTimeoutFor("Acelabs-Mac-Mini"); got <= 5*time.Minute {
		t.Fatalf("worker spawn -computer waits %s", got)
	}
	if got := workerSpawnControlTimeoutFor(""); got != workerSpawnControlTimeout {
		t.Fatalf("a local worker spawn waits %s", got)
	}
}
