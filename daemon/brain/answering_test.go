package brain

import (
	"testing"

	"github.com/daoleno/mewla/daemon/classifier"
	"github.com/daoleno/mewla/daemon/watcher"
)

// A Worker's prompt waits for Brain only while Brain can be asked: its host
// listed and nothing known to keep it from answering.
func TestAnsweringFollowsTheHost(t *testing.T) {
	service := hostFixture(t, map[string]bool{"claude": true})
	if service.Answering() {
		t.Fatal("Brain with no host answers")
	}
	if err := service.store.SetHostSession("brain-host:@3", "claude"); err != nil {
		t.Fatal(err)
	}
	pane := &classifier.Worker{ID: "brain-host:@3", Hidden: true, Command: "claude", State: classifier.StateRunning}
	host := &fakeWatcher{sessions: map[string]*classifier.Worker{"brain-host:@3": pane}}
	service.watcher = host
	if !service.Answering() {
		t.Fatal("a running Brain does not answer")
	}
	service.noteHostActivation(watcher.ErrWorkerInputNotReady)
	pastNotReadyGrace(service)
	service.OnHostProblem(func(*HostProblem) {})
	service.recheckHostProblem()
	if service.Answering() {
		t.Fatal("a Brain that is not ready answers")
	}
	service.noteHostActivationAccepted()
	service.OnHostProblem(func(*HostProblem) {})
	service.recheckHostProblem()
	pane.State = classifier.StateFailed
	if service.Answering() {
		t.Fatal("a failed Brain answers")
	}
	delete(host.sessions, "brain-host:@3")
	if service.Answering() {
		t.Fatal("a Brain that is gone answers")
	}
}
