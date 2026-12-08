package screen

import (
	"errors"
	"testing"
)

// switchBackend is a backend whose agents' display has a switch (Windows's).
type switchBackend struct {
	*FakeBackend
	on      bool
	dirs    []string
	install error
}

func (b *switchBackend) SetAgentDisplayOn(on bool, dir string, done func(error)) {
	b.on = on
	b.dirs = append(b.dirs, dir)
	if on && done != nil {
		if b.install != nil {
			b.on = false
		}
		done(b.install)
	}
}

func (b *switchBackend) AgentDisplayOn() (bool, bool) { return b.on, false }

func TestTheAgentDisplaySwitchIsKeptAndGivenBackAtStart(t *testing.T) {
	dir := t.TempDir()
	b := &switchBackend{FakeBackend: NewFakeBackend(64, 48)}
	s := NewServiceWith(dir, b)
	if on, ok := s.AgentDisplaySwitch(); !ok || on {
		t.Fatalf("a new computer's switch: on=%v supported=%v", on, ok)
	}
	if err := s.SetAgentDisplaySwitch(true); err != nil {
		t.Fatal(err)
	}
	if cfg, _ := LoadConfig(dir); !cfg.AgentDisplay {
		t.Fatal("the choice wasn't kept")
	}
	// A new daemon gives the backend the kept choice.
	again := &switchBackend{FakeBackend: NewFakeBackend(64, 48)}
	NewServiceWith(dir, again).applyAgentDisplaySwitch()
	if !again.on || len(again.dirs) != 1 || again.dirs[0] != dir {
		t.Fatalf("at start the backend heard on=%v dirs=%v", again.on, again.dirs)
	}
}

func TestAnInstallThatFailsTurnsTheSwitchOffAgain(t *testing.T) {
	dir := t.TempDir()
	b := &switchBackend{FakeBackend: NewFakeBackend(64, 48), install: errors.New("not given")}
	s := NewServiceWith(dir, b)
	if err := s.SetAgentDisplaySwitch(true); err != nil {
		t.Fatal(err)
	}
	if cfg, _ := LoadConfig(dir); cfg.AgentDisplay {
		t.Fatal("a refused install left the switch on")
	}
	if on, _ := s.AgentDisplaySwitch(); on {
		t.Fatal("the switch reads on")
	}
}

func TestAComputerWithoutASwitchSaysSo(t *testing.T) {
	s := NewServiceWith(t.TempDir(), NewFakeBackend(64, 48))
	if _, ok := s.AgentDisplaySwitch(); ok {
		t.Fatal("the fake has no switch")
	}
	if err := s.SetAgentDisplaySwitch(true); !errors.Is(err, errNoAgentDisplaySwitch) {
		t.Fatalf("got %v", err)
	}
}
