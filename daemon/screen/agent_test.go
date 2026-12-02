package screen

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// A Retina-sized display: screenshots are half its size.
func newAgentService(t *testing.T) (*Service, *FakeBackend, string) {
	t.Helper()
	dir := t.TempDir()
	backend := NewFakeBackend(2560, 1600)
	s := NewServiceWith(dir, backend)
	t.Cleanup(func() {
		s.StopAgent()
		waitFor(t, func() bool { _, ok := s.Agent(); return !ok })
	})
	return s, backend, dir
}

func act(t *testing.T, s *Service, worker string, action AgentAction) AgentResult {
	t.Helper()
	result, err := s.Act(context.Background(), worker, action)
	if err != nil {
		t.Fatalf("%s: %v", action.Action, err)
	}
	return result
}

func TestAgentSeesAScaledScreenAndClicksWhereItPoints(t *testing.T) {
	s, backend, _ := newAgentService(t)
	shot := act(t, s, "%7", AgentAction{Action: "screenshot"})
	if shot.Width != 1280 || shot.Height != 800 {
		t.Fatalf("screenshot %dx%d", shot.Width, shot.Height)
	}
	img, err := jpeg.Decode(bytes.NewReader(shot.Image))
	if err != nil || img.Bounds().Dx() != 1280 || img.Bounds().Dy() != 800 {
		t.Fatalf("jpeg %v %v", img.Bounds(), err)
	}

	act(t, s, "%7", AgentAction{Action: "left_click", Coordinate: []int{640, 400}})
	pointers, _ := backend.Snapshot()
	last := pointers[len(pointers)-2:]
	if last[0] != (FakePointer{1280, 800, 1}) || last[1] != (FakePointer{1280, 800, 0}) {
		t.Fatalf("click reached %v", last)
	}
	if got := act(t, s, "%7", AgentAction{Action: "cursor_position"}).Text; got != "X=640,Y=400" {
		t.Fatalf("cursor %q", got)
	}
	if _, err := s.Act(context.Background(), "%7", AgentAction{Action: "left_click", Coordinate: []int{1281, 10}}); err == nil || !strings.Contains(err.Error(), "outside") {
		t.Fatalf("off-screen click: %v", err)
	}

	act(t, s, "%7", AgentAction{Action: "left_click_drag", StartCoordinate: []int{10, 10}, Coordinate: []int{110, 60}})
	pointers, _ = backend.Snapshot()
	if end := pointers[len(pointers)-1]; end != (FakePointer{220, 120, 0}) {
		t.Fatalf("drag ended at %v", end)
	}
	act(t, s, "%7", AgentAction{Action: "scroll", Coordinate: []int{100, 100}, ScrollDirection: "down", ScrollAmount: 2})
	pointers, _ = backend.Snapshot()
	downs := 0
	for _, p := range pointers[len(pointers)-4:] {
		if p.Buttons == 16 {
			downs++
		}
	}
	if downs != 2 {
		t.Fatalf("scroll: %v", pointers[len(pointers)-4:])
	}
}

func TestAgentTypesAnyTextAndPressesCombos(t *testing.T) {
	s, backend, _ := newAgentService(t)
	act(t, s, "%7", AgentAction{Action: "type", Text: "Hi 收到\n"})
	_, keys := backend.Snapshot()
	want := []uint32{'H', 'i', ' ', 0x01000000 + '收', 0x01000000 + '到', 0xff0d}
	var downs []uint32
	for _, k := range keys {
		if k.Down {
			downs = append(downs, k.Keysym)
		}
	}
	if len(downs) != len(want) {
		t.Fatalf("typed %x", downs)
	}
	for i := range want {
		if downs[i] != want[i] {
			t.Fatalf("typed %x, want %x", downs, want)
		}
	}

	act(t, s, "%7", AgentAction{Action: "key", Text: "cmd+Shift+4"})
	_, keys = backend.Snapshot()
	combo := keys[len(keys)-6:]
	expect := []FakeKey{{0xffeb, true}, {0xffe1, true}, {'4', true}, {'4', false}, {0xffe1, false}, {0xffeb, false}}
	for i := range expect {
		if combo[i] != expect[i] {
			t.Fatalf("combo %v", combo)
		}
	}
	if _, err := s.Act(context.Background(), "%7", AgentAction{Action: "key", Text: "cmd+hyper"}); err == nil {
		t.Fatal("unknown key accepted")
	}
}

func TestAPersonComesFirst(t *testing.T) {
	s, _, _ := newAgentService(t)
	act(t, s, "%7", AgentAction{Action: "screenshot"})
	if state, ok := s.Agent(); !ok || state.Worker != "%7" {
		t.Fatalf("agent state %+v %v", state, ok)
	}
	// A second Worker works at the same time; neither shuts the other out.
	act(t, s, "%8", AgentAction{Action: "screenshot"})
	if states := s.Agents(); len(states) != 2 || states[0].Worker != "%7" || states[1].Worker != "%8" {
		t.Fatalf("agents %+v", states)
	}

	// A viewer connects: every agent's control ends at once.
	ctx, cancel := context.WithCancelCause(context.Background())
	person := s.TakeControl(cancel)
	if _, err := s.Act(context.Background(), "%7", AgentAction{Action: "screenshot"}); !errors.Is(err, ErrAgentStopped) && !errors.Is(err, ErrPersonControlling) {
		t.Fatalf("agent kept the screen from a person: %v", err)
	}
	waitFor(t, func() bool { _, ok := s.Agent(); return !ok })
	if _, err := s.Act(context.Background(), "%8", AgentAction{Action: "screenshot"}); !errors.Is(err, ErrPersonControlling) {
		t.Fatalf("agent took the screen from a person: %v", err)
	}
	if ctx.Err() != nil {
		t.Fatal("the agent's attempt ended the person's control")
	}
	s.ReleaseControl(person)
	act(t, s, "%8", AgentAction{Action: "screenshot"})

	// An agent never ends a person's viewer the other way round either:
	// a person who connects later still replaces the agent.
	s.StopAgent()
	waitFor(t, func() bool { _, ok := s.Agent(); return !ok })
}

// A person who takes over mid-action gets the screen at once, with nothing
// left pressed.
func TestTakingOverInterruptsAnActionAndLetsGo(t *testing.T) {
	s, backend, _ := newAgentService(t)
	act(t, s, "%7", AgentAction{Action: "left_mouse_down", Coordinate: []int{10, 10}})
	done := make(chan error, 1)
	start := time.Now()
	go func() {
		_, err := s.Act(context.Background(), "%7", AgentAction{Action: "hold_key", Text: "shift+a", Duration: 5})
		done <- err
	}()
	waitFor(t, func() bool {
		_, keys := backend.Snapshot()
		return len(keys) == 2
	})
	_, cancel := context.WithCancelCause(context.Background())
	person := s.TakeControl(cancel)
	defer s.ReleaseControl(person)
	if err := <-done; !errors.Is(err, ErrAgentStopped) || time.Since(start) > 2*time.Second {
		t.Fatalf("held on for %v: %v", time.Since(start), err)
	}
	waitFor(t, func() bool { _, ok := s.Agent(); return !ok })
	pointers, keys := backend.Snapshot()
	want := []FakeKey{{0xffe1, true}, {'a', true}, {'a', false}, {0xffe1, false}}
	if len(keys) != len(want) {
		t.Fatalf("keys %v", keys)
	}
	for i := range want {
		if keys[i] != want[i] {
			t.Fatalf("keys %v", keys)
		}
	}
	if last := pointers[len(pointers)-1]; last.Buttons != 0 {
		t.Fatalf("button left pressed: %v", pointers)
	}
}

// The person's Stop tells the agent plainly, once, and does not lock it out:
// with no action under way, its next one is refused saying so and the one
// after runs; an action under way hears it itself and the next one runs.
func TestStopTellsTheAgentOnceAndLocksNothing(t *testing.T) {
	for name, stop := range map[string]func(*Service){
		"one":   func(s *Service) { s.StopAgentFor("%7") },
		"every": func(s *Service) { s.StopAgentsByPerson() },
	} {
		t.Run(name, func(t *testing.T) {
			s, _, _ := newAgentService(t)
			act(t, s, "%7", AgentAction{Action: "screenshot"})
			stop(s)
			_, err := s.Act(context.Background(), "%7", AgentAction{Action: "screenshot"})
			if !errors.Is(err, ErrStoppedByPerson) || !strings.Contains(err.Error(), "pressed Stop") {
				t.Fatalf("the action after Stop: %v", err)
			}
			act(t, s, "%7", AgentAction{Action: "screenshot"})
		})
	}
	// Turned off is not a Stop: nothing is said for it later.
	s, _, _ := newAgentService(t)
	act(t, s, "%7", AgentAction{Action: "screenshot"})
	s.StopAgent()
	act(t, s, "%7", AgentAction{Action: "screenshot"})
}

// A held Stop (Brain in Quick Chat) refuses every action an agent already sent, not just the first, and
// starts no session for them, until the person asks again.
func TestAHeldStopRefusesEveryActionUntilReleased(t *testing.T) {
	s, _, _ := newAgentService(t)
	act(t, s, "%7", AgentAction{Action: "screenshot"})
	s.HoldStop("%7")
	s.StopAgentFor("%7")
	waitFor(t, func() bool { return len(s.Agents()) == 0 })
	for range 3 {
		if _, err := s.Act(context.Background(), "%7", AgentAction{Action: "type", Text: "1"}); !errors.Is(err, ErrStoppedByPerson) {
			t.Fatalf("an action after a held Stop: %v", err)
		}
	}
	if agents := s.Agents(); len(agents) != 0 {
		t.Fatalf("a refused action started a session: %+v", agents)
	}
	// Another Worker is not held.
	act(t, s, "%8", AgentAction{Action: "screenshot"})
	s.ReleaseStop("%7")
	act(t, s, "%7", AgentAction{Action: "screenshot"})
}

// A Stop for a Worker that is not using the screen says nothing to it later: its next action runs.
func TestStopForAWorkerWithNoSessionTellsItNothing(t *testing.T) {
	s, _, _ := newAgentService(t)
	s.StopAgentFor("%9")
	act(t, s, "%9", AgentAction{Action: "screenshot"})
}

// However the agent's control ends, a button it left down comes up.
func TestAnEndedAgentLeavesNoButtonDown(t *testing.T) {
	for name, end := range map[string]func(*Service){
		"take over": func(s *Service) {
			_, cancel := context.WithCancelCause(context.Background())
			s.ReleaseControl(s.TakeControl(cancel))
		},
		"stop": func(s *Service) { s.StopAgent() },
	} {
		t.Run(name, func(t *testing.T) {
			s, backend, _ := newAgentService(t)
			act(t, s, "%7", AgentAction{Action: "left_mouse_down", Coordinate: []int{10, 10}})
			end(s)
			waitFor(t, func() bool { _, ok := s.Agent(); return !ok })
			waitFor(t, func() bool {
				pointers, _ := backend.Snapshot()
				return pointers[len(pointers)-1] == FakePointer{20, 20, 0}
			})
		})
	}
}

func TestTurningScreenOrAgentsOffStopsTheAgent(t *testing.T) {
	s, _, dir := newAgentService(t)
	act(t, s, "%7", AgentAction{Action: "screenshot"})
	if err := s.Disable(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { _, ok := s.Agent(); return !ok })

	// Turned off by another process: the agent sees it within seconds.
	if err := SaveConfig(dir, Config{}); err != nil {
		t.Fatal(err)
	}
	s.agentIdle = 4 * time.Second // looks every second
	act(t, s, "%7", AgentAction{Action: "screenshot"})
	if err := SaveConfig(dir, Config{Disabled: true}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { _, ok := s.Agent(); return !ok })

	if err := SaveConfig(dir, Config{}); err != nil {
		t.Fatal(err)
	}
	var on atomic.Bool
	on.Store(true)
	s.SetAgentGate(on.Load)
	act(t, s, "%7", AgentAction{Action: "screenshot"})
	on.Store(false)
	waitFor(t, func() bool { _, ok := s.Agent(); return !ok })
}

func TestAgentsNeedScreenToBeOnAndAllowed(t *testing.T) {
	s, backend, dir := newAgentService(t)
	backend.Missing = []string{"accessibility"}
	if _, err := s.Act(context.Background(), "%7", AgentAction{Action: "screenshot"}); !errors.Is(err, ErrPermissions) {
		t.Fatalf("missing permission: %v", err)
	}
	backend.Missing = nil
	if err := SaveConfig(dir, Config{Disabled: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Act(context.Background(), "%7", AgentAction{Action: "screenshot"}); !errors.Is(err, ErrDisabled) {
		t.Fatalf("Screen turned off: %v", err)
	}
	backend.Unsupported = true
	if _, err := s.Act(context.Background(), "%7", AgentAction{Action: "screenshot"}); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("unsupported: %v", err)
	}
	if _, err := s.Act(context.Background(), "", AgentAction{Action: "screenshot"}); err == nil {
		t.Fatal("acted for no Worker")
	}
}

func TestAnIdleAgentLetsGo(t *testing.T) {
	s, _, _ := newAgentService(t)
	s.agentIdle = 80 * time.Millisecond
	act(t, s, "%7", AgentAction{Action: "screenshot"})
	waitFor(t, func() bool { _, ok := s.Agent(); return !ok })
	s.control.Lock()
	held := s.current != nil
	s.control.Unlock()
	if held {
		t.Fatal("an idle agent still holds the screen")
	}
}

func TestAuditNeverHoldsWhatWasTyped(t *testing.T) {
	s, _, dir := newAgentService(t)
	act(t, s, "%7", AgentAction{Action: "type", Text: "my secret reply"})
	act(t, s, "%7", AgentAction{Action: "key", Text: "cmd+v"})
	_, _ = s.Act(context.Background(), "%7", AgentAction{Action: "left_click", Coordinate: []int{5000, 5000}})
	path := filepath.Join(dir, "screen-agent-audit.jsonl")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	if strings.Contains(text, "secret") || !strings.Contains(text, `"text_length":15`) || !strings.Contains(text, `"keys":"cmd+v"`) || !strings.Contains(text, `"error"`) {
		t.Fatalf("audit: %s", text)
	}
	if info, _ := os.Stat(path); info.Mode().Perm() != 0o600 {
		t.Fatalf("audit mode %v", info.Mode())
	}
}

// Every audit line says how long the action took and how big its answer was;
// a read of an app also counts its rows and whether it was cut. Never text.
func TestAuditCountsTimeRowsAndBytes(t *testing.T) {
	s, backend, dir := newAgentService(t)
	long := []Element{{Role: "AXWindow", Title: "Big", Enabled: true}}
	for i := 0; i < elementsShown+20; i++ {
		long = append(long, Element{Depth: 1, Role: "AXButton", Title: fmt.Sprintf("Button %d", i), Enabled: true})
	}
	backend.RunningApps = append(fakeApps()[:1], FakeApp{App: App{Name: "Big", PID: 404}, Elements: long})
	short := act(t, s, "%7", AgentAction{Action: "app_state", App: "Notes"})
	big := act(t, s, "%7", AgentAction{Action: "app_state", App: "Big"})
	shot := act(t, s, "%7", AgentAction{Action: "screenshot"})
	act(t, s, "%7", AgentAction{Action: "type", Text: "my secret reply"})

	raw, err := os.ReadFile(filepath.Join(dir, "screen-agent-audit.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	var lines []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		var entry map[string]any
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			t.Fatalf("%v: %s", err, line)
		}
		lines = append(lines, entry)
	}
	if len(lines) != 4 {
		t.Fatalf("%d lines:\n%s", len(lines), raw)
	}
	for i, line := range lines {
		if _, ok := line["ms"]; !ok {
			t.Fatalf("line %d has no ms: %v", i, line)
		}
	}
	if lines[0]["rows"] != float64(3) || lines[0]["truncated"] != nil || lines[0]["bytes"] != float64(len(short.Text)) {
		t.Fatalf("a short read: %v", lines[0])
	}
	if lines[1]["rows"] != float64(elementsShown) || lines[1]["truncated"] != true || lines[1]["bytes"] != float64(len(big.Text)) {
		t.Fatalf("a read that was cut: %v", lines[1])
	}
	if lines[2]["bytes"] != float64(len(shot.Image)+len(shot.Text)) || lines[2]["rows"] != nil {
		t.Fatalf("a screenshot: %v", lines[2])
	}
	if strings.Contains(string(raw), "secret") || strings.Contains(string(raw), "Button 1") {
		t.Fatalf("audit holds content:\n%s", raw)
	}
}

func waitFor(t *testing.T, check func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !check() {
		if time.Now().After(deadline) {
			t.Fatal("timed out")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// The system may count an agent's own events as input: they never pause it.
func TestAnAgentNeverPausesItself(t *testing.T) {
	s, _, _ := newAgentService(t)
	act(t, s, "%7", AgentAction{Action: "type", Text: strings.Repeat("long text ", 30)})
	act(t, s, "%7", AgentAction{Action: "left_click_drag", StartCoordinate: []int{10, 10}, Coordinate: []int{300, 200}})
	act(t, s, "%7", AgentAction{Action: "screenshot"})
}

// Someone using the computer itself does not stop an agent by rule, but what
// it holds is never pressed under their hand: a key hold is cut with the keys
// let go, and the agent is told its hold was interrupted.
func TestAKeyHoldIsCutWhenThePersonUsesTheComputer(t *testing.T) {
	s, backend, _ := newAgentService(t)
	act(t, s, "%7", AgentAction{Action: "screenshot"})

	done := make(chan AgentResult, 1)
	go func() {
		r, err := s.Act(context.Background(), "%7", AgentAction{Action: "hold_key", Text: "shift+a", Duration: 5})
		if err != nil {
			t.Errorf("a cut hold is an answer, not an error: %v", err)
		}
		done <- r
	}()
	waitFor(t, func() bool { _, keys := backend.Snapshot(); return len(keys) == 2 })
	time.Sleep(personMargin + 50*time.Millisecond)
	backend.PersonInput()
	var result AgentResult
	select {
	case result = <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("the agent kept holding keys while someone used the computer")
	}
	if !strings.Contains(result.Text, "cut short") || !strings.Contains(result.Text, "key hold was interrupted") {
		t.Fatalf("the agent was not told its hold was cut: %q", result.Text)
	}
	if _, keys := backend.Snapshot(); len(keys) != 4 || keys[2] != (FakeKey{'a', false}) || keys[3] != (FakeKey{0xffe1, false}) {
		t.Fatalf("keys %v", keys)
	}
	if _, ok := s.Agent(); !ok {
		t.Fatal("the person's input ended the agent's control")
	}
	// Nothing is refused afterwards: the agent goes on, and has heard.
	r := act(t, s, "%7", AgentAction{Action: "key", Text: "b"})
	if strings.Contains(r.Text, "interrupted") {
		t.Fatalf("told twice: %q", r.Text)
	}
}

// A button the agent left down between actions comes up when the person uses
// the computer, and the agent's next answer says so.
func TestAButtonHeldBetweenActionsIsLetGo(t *testing.T) {
	s, backend, _ := newAgentService(t)
	act(t, s, "%7", AgentAction{Action: "screenshot"})
	act(t, s, "%7", AgentAction{Action: "left_mouse_down", Coordinate: []int{10, 10}})
	time.Sleep(personMargin + 50*time.Millisecond)
	backend.PersonInput()
	r := act(t, s, "%7", AgentAction{Action: "mouse_move", Coordinate: []int{20, 20}})
	if pointers, _ := backend.Snapshot(); pointers[len(pointers)-2].Buttons != 0 {
		t.Fatalf("button left down under the person's hand: %v", pointers)
	}
	if !strings.Contains(r.Text, "let go") || !strings.Contains(r.Text, "person used") {
		t.Fatalf("the agent was not told: %q", r.Text)
	}
}

// A drag the person's input lands in is cut: the button comes up, the rest of
// the drag does not run, and the agent is told.
func TestADragIsCutWhenThePersonUsesTheComputer(t *testing.T) {
	s, backend, _ := newAgentService(t)
	act(t, s, "%7", AgentAction{Action: "screenshot"})
	time.Sleep(personMargin + 50*time.Millisecond)
	// The person uses the computer right after the drag pressed: their input is
	// stamped ahead of the agent's own events, which the fake performs in no time.
	backend.mu.Lock()
	base := len(backend.Pointers)
	backend.AfterPointer = func(seen int) {
		if seen == base+2 {
			backend.PersonInputIn(InputKey, personMargin+300*time.Millisecond)
		}
	}
	backend.mu.Unlock()
	r, err := s.Act(context.Background(), "%7", AgentAction{Action: "left_click_drag", StartCoordinate: []int{10, 10}, Coordinate: []int{300, 200}})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(r.Text, "cut short") || !strings.Contains(r.Text, "drag or button press was interrupted") {
		t.Fatalf("answer %q", r.Text)
	}
	if pointers, _ := backend.Snapshot(); pointers[len(pointers)-1].Buttons != 0 {
		t.Fatalf("button left down: %v", pointers)
	}
}

func TestALockedScreenStopsAgents(t *testing.T) {
	s, backend, _ := newAgentService(t)
	backend.SetLocked(true)
	if _, err := s.Act(context.Background(), "%7", AgentAction{Action: "screenshot"}); !errors.Is(err, ErrScreenLocked) {
		t.Fatalf("locked: %v", err)
	}
	backend.SetLocked(false)
	act(t, s, "%7", AgentAction{Action: "screenshot"})
}

// An agent reads the focused window as elements it can click, placed on its
// screenshot: what is off screen, empty or secret stays out.
func TestAgentReadsTheFocusedWindow(t *testing.T) {
	s, backend, _ := newAgentService(t)
	backend.Tree = &ElementTree{App: "Notes", Window: "Inbox", Elements: []Element{
		{Depth: 0, Role: "AXWindow", Title: "Inbox", Frame: image.Rect(0, 0, 2560, 1600), Enabled: true},
		{Depth: 1, Role: "AXGroup", Frame: image.Rect(0, 0, 2560, 1600), Enabled: true},
		{Depth: 2, Role: "AXButton", Title: "New Note", Frame: image.Rect(100, 40, 300, 80), Enabled: true},
		{Depth: 2, Role: "AXTextArea", Value: "明天 10 点\n交周报", Frame: image.Rect(400, 200, 2400, 1500), Enabled: true, Focused: true},
		{Depth: 2, Role: "AXSecureTextField", Title: "Password", Value: "hunter2", Frame: image.Rect(400, 100, 800, 140), Enabled: true},
		{Depth: 2, Role: "AXButton", Title: "Share", Frame: image.Rect(3000, 40, 3100, 80), Enabled: true},
		{Depth: 2, Role: "AXButton", Title: "Delete", Frame: image.Rect(320, 40, 420, 80)},
		{Depth: 2, Role: "AXStaticText", Title: strings.Repeat("长", 100), Frame: image.Rect(10, 1550, 500, 1590), Enabled: true},
	}}
	text := act(t, s, "%7", AgentAction{Action: "elements"}).Text
	for _, want := range []string{
		`Focused app: Notes, window "Inbox"`,
		`  button "New Note" at (100, 30) size 100×20`,
		`  textarea = "明天 10 点 交周报" at (700, 425) size 1000×650, focused`,
		`  securetextfield "Password" at (300, 60) size 200×20`,
		`  button "Delete" at (185, 30) size 50×20, disabled`,
		`statictext "` + strings.Repeat("长", 79) + `…"`,
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %q in:\n%s", want, text)
		}
	}
	for _, unwanted := range []string{"hunter2", "Share", "group"} {
		if strings.Contains(text, unwanted) {
			t.Fatalf("%q shown in:\n%s", unwanted, text)
		}
	}

	backend.Tree = nil
	if _, err := s.Act(context.Background(), "%7", AgentAction{Action: "elements"}); !errors.Is(err, ErrNoElements) {
		t.Fatalf("without accessibility: %v", err)
	}
}

func TestALongWindowIsCut(t *testing.T) {
	tree := ElementTree{App: "Mail"}
	for i := 0; i < 400; i++ {
		tree.Elements = append(tree.Elements, Element{Role: "AXButton", Title: "Message", Frame: image.Rect(0, i*2, 100, i*2+2), Enabled: true})
	}
	text := formatElements(tree, image.Rect(0, 0, 1000, 1000), func(p image.Point) (int, int) { return p.X, p.Y })
	if lines := strings.Count(text, "\n"); lines != 2+elementsShown+1 || !strings.Contains(text, "More elements were left out") {
		t.Fatalf("%d lines:\n%s", lines, text[len(text)-200:])
	}
	if empty := formatElements(ElementTree{App: "Electron"}, image.Rect(0, 0, 10, 10), nil); !strings.Contains(empty, "Use a screenshot") {
		t.Fatalf("empty: %s", empty)
	}
}

// A MacBook on battery turns its display off after two minutes, which ends
// the capture. The agent keeps the display on while it works; if it goes off
// anyway, the agent hears why, and its next action wakes it.
func TestASleepingDisplayDoesNotStrandTheAgent(t *testing.T) {
	s, backend, _ := newAgentService(t)
	act(t, s, "%7", AgentAction{Action: "screenshot"})
	backend.mu.Lock()
	held := backend.DisplayHeld
	backend.mu.Unlock()
	if !held {
		t.Fatal("the display may sleep while an agent works")
	}

	backend.SleepDisplay()
	waitFor(t, func() bool { _, ok := s.Agent(); return !ok })
	pointers, _ := backend.Snapshot()
	if _, err := s.Act(context.Background(), "%7", AgentAction{Action: "left_click", Coordinate: []int{10, 10}}); err != nil {
		t.Fatalf("after the display slept: %v", err)
	}
	presses := 0
	after, _ := backend.Snapshot()
	for _, p := range after[len(pointers):] {
		if p.Buttons == 1 {
			presses++
		}
	}
	if presses != 1 {
		t.Fatalf("one click expected, got %v", after[len(pointers):])
	}
	act(t, s, "%7", AgentAction{Action: "screenshot"})

	// Lost in the middle of an action: said plainly, and not repeated. The display sleeps once the action is under
	// way: a sleep the capture notices before the action takes the agent only starts a new session, which the part
	// above covers (seen on a loaded macOS runner, where the wait then ran on the new session and answered nil).
	waited := make(chan error, 1)
	go func() {
		_, err := s.Act(context.Background(), "%7", AgentAction{Action: "wait", Duration: 1})
		waited <- err
	}()
	waitFor(t, func() bool {
		s.agentMu.Lock()
		agent := s.agents["%7"]
		s.agentMu.Unlock()
		if agent == nil {
			return false
		}
		agent.mu.Lock()
		defer agent.mu.Unlock()
		return agent.inflight > 0
	})
	backend.SleepDisplay()
	if err := <-waited; !errors.Is(err, ErrDisplayAsleep) {
		t.Fatalf("lost during an action: %v", err)
	}
	act(t, s, "%7", AgentAction{Action: "screenshot"})

	s.StopAgent()
	waitFor(t, func() bool {
		backend.mu.Lock()
		defer backend.mu.Unlock()
		return !backend.DisplayHeld
	})
}
