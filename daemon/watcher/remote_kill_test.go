package watcher

import (
	"errors"
	"fmt"
	"testing"
	"time"
)

type fakeRemote struct {
	owns   string
	fault  *RemoteFault
	err    error
	called []string
}

func (f *fakeRemote) Owns(id string) bool { return id == f.owns }
func (f *fakeRemote) Invoke(id, method string, _ RemoteArgs, reply *RemoteReply) error {
	f.called = append(f.called, method)
	if f.err != nil {
		return f.err
	}
	reply.Fault = f.fault
	return nil
}

// A computer that answers a kill with "that Session has ended" has done what
// the kill asked: the cleanup is complete, not failed and retried for ever.
func TestKillOfASessionTheOtherComputerSaysHasEndedSucceeds(t *testing.T) {
	remote := &fakeRemote{owns: "rw-test0000000000", fault: EncodeRemoteFault(fmt.Errorf("%w: %s", ErrSessionEnded, "rw-test0000000000"))}
	w := New(time.Second)
	w.SetRemoteSessions(remote)
	for name, kill := range map[string]func() error{
		"completed": func() error { return w.KillCompletedSession("rw-test0000000000", "turn-1") },
		"resting":   func() error { return w.KillRestingSession("rw-test0000000000", "turn-1") },
		"session":   func() error { return w.KillSession("rw-test0000000000") },
	} {
		if err := kill(); err != nil {
			t.Errorf("%s kill of an ended remote Session = %v, want nil", name, err)
		}
	}
	if len(remote.called) != 3 {
		t.Fatalf("each kill asks the computer once: %v", remote.called)
	}
}

// Other answers are still failures, and a computer that cannot be reached is
// not proof that the Session is gone.
func TestKillOnAnotherComputerStillFailsForOtherReasons(t *testing.T) {
	for name, remote := range map[string]*fakeRemote{
		"not idle": {owns: "rw-test0000000000", fault: EncodeRemoteFault(fmt.Errorf("%w: busy", ErrSessionNotIdle))},
		"unowned":  {owns: "rw-test0000000000", fault: EncodeRemoteFault(fmt.Errorf("%w: x", ErrUnownedSession))},
		"offline":  {owns: "rw-test0000000000", err: errors.New("the other computer is not connected")},
	} {
		w := New(time.Second)
		w.SetRemoteSessions(remote)
		if err := w.KillCompletedSession("rw-test0000000000", "turn-1"); err == nil {
			t.Errorf("%s: the kill must still fail", name)
		}
	}
}
