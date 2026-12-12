package screen

import (
	"context"
	"fmt"
	"image"
	"sort"
	"strings"
	"time"
)

// The agent display is where the apps an agent works in wait: a display of
// its own, made when first needed, that the person's screen doesn't show. An
// app an agent acts on is moved there, so its windows never sit under the
// person's, never pop up over what they are doing, and keep drawing. They go
// back to where they were when the agent is done, stops, or the person takes
// over. Input reaches them the way it reaches any app behind others (see
// bgclick.go): to the app alone, with the pointer and the app in front left
// where they were.
//
// Without such a display (an older macOS, a refused window move) agents work
// as before, behind the person's windows, and the answer says so once.

// appParker is a backend that has an agent display.
type appParker interface {
	// AgentDisplayAvailable says whether this computer can have an agent
	// display at all (it may still fail to make one right now).
	AgentDisplayAvailable() bool
	// ParkApp moves the app's windows onto the agent display, making it when
	// needed. It is safe to call again: windows already there stay, and the
	// positions to go back to are kept from the first call.
	ParkApp(ctx context.Context, pid int) error
	// RestoreApp puts the app's windows back, and lets the display go when no
	// app is left on it.
	RestoreApp(pid int) error
	// ParkedOnDisplay says whether the app's windows are on the agent display
	// now (a display that slept or was lost takes them back).
	ParkedOnDisplay(pid int) bool
	// ParkedImage is the agent display's picture of rect, in global points.
	ParkedImage(ctx context.Context, rect image.Rectangle) (*image.RGBA, error)
}

// agentDisplayReady is an agent display the person turns on (Windows's): while
// it is off or not installed, apps stay where they are, with nothing said.
type agentDisplayReady interface{ AgentDisplayReady() bool }

// maybePark moves the app an action works on to the agent display, once. It
// returns a line to put before the answer, or "".
func (a *agentSession) maybePark(ctx context.Context, action AgentAction) (string, error) {
	parker, ok := a.apps.(appParker)
	if !ok || a.apps == nil || a.onScreen || !parker.AgentDisplayAvailable() {
		return "", nil
	}
	if ready, ok := a.apps.(agentDisplayReady); ok && !ready.AgentDisplayReady() {
		return "", nil
	}
	name := action.App
	switch action.Action {
	case "left_click", "right_click", "middle_click", "double_click", "triple_click", "type", "key", "hold_key", "menu":
	case "element":
		a.appMu.Lock()
		if a.tree != nil {
			name = a.treeApp.Name
		}
		a.appMu.Unlock()
	default:
		return "", nil
	}
	if name == "" {
		return "", nil
	}
	apps, err := a.apps.Apps(ctx)
	if err != nil {
		return "", nil
	}
	app, err := resolveApp(apps, name)
	if err != nil || app.Active || app.Hidden {
		// The app in front is the person's, and an app with no window on a
		// screen has nothing to move.
		return "", nil
	}
	a.parkMu.Lock()
	defer a.parkMu.Unlock()
	if a.parked[app.PID] && parker.ParkedOnDisplay(app.PID) {
		return "", nil
	}
	if a.claimApp != nil {
		if err := a.claimApp(app.PID, a.worker); err != nil {
			return "", err
		}
	}
	if err := parker.ParkApp(ctx, app.PID); err != nil {
		delete(a.parked, app.PID)
		if a.freeApp != nil {
			a.freeApp(app.PID, a.worker)
		}
		if a.parkTold {
			return "", nil
		}
		a.parkTold = true
		return fmt.Sprintf("No agent display here (%s), so %s stays behind your windows.", firstSentence(err.Error()), oneLine(app.Name)), nil
	}
	if a.parked == nil {
		a.parked = map[int]bool{}
	}
	again := a.parked[app.PID]
	a.parked[app.PID] = true
	if again {
		return fmt.Sprintf("%s was back on your screen (the agent display went away, as it does when the Mac sleeps) and is on the agent display again.", oneLine(app.Name)), nil
	}
	return fmt.Sprintf("%s is on the agent display, off your screen, until the agent is done. Coordinates for it are on its window screenshot (screenshot with app).", oneLine(app.Name)), nil
}

// isParked says whether the app is on the agent display.
func (a *agentSession) isParked(pid int) bool {
	a.parkMu.Lock()
	defer a.parkMu.Unlock()
	return a.parked[pid]
}

// unpark puts one app back; bring_forward does it before raising the app.
func (a *agentSession) unpark(pid int) {
	a.parkMu.Lock()
	defer a.parkMu.Unlock()
	if !a.parked[pid] {
		return
	}
	if parker, ok := a.apps.(appParker); ok {
		_ = parker.RestoreApp(pid)
	}
	delete(a.parked, pid)
	if a.freeApp != nil {
		a.freeApp(pid, a.worker)
	}
}

// unparkAll puts every parked app back: the agent is done.
func (a *agentSession) unparkAll() {
	a.parkMu.Lock()
	pids := make([]int, 0, len(a.parked))
	for pid := range a.parked {
		pids = append(pids, pid)
	}
	a.parkMu.Unlock()
	sort.Ints(pids)
	for _, pid := range pids {
		a.unpark(pid)
	}
}

func firstSentence(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexAny(s, ".\n"); i > 0 {
		s = s[:i]
	}
	return s
}

// agentDisplayHolder is a backend whose agent display can be held by
// something other than an app moved onto it: a browser window.
type agentDisplayHolder interface {
	HoldAgentDisplay(key string) (image.Rectangle, error)
	ReleaseAgentDisplay(key string)
}

// agentDisplayKeeper is a backend whose agent display can outlive the daemon (a Mac's, kept by a helper process).
type agentDisplayKeeper interface {
	AgentDisplaySurvives() bool
	DetachAgentDisplay()
}

// AgentDisplaySurvives says whether the agent display, and the windows on it, stay while Mewla restarts: the
// extension then keeps the agents' windows for the next daemon instead of closing them.
func (s *Service) AgentDisplaySurvives() bool {
	k, ok := s.backend.(agentDisplayKeeper)
	return ok && k.AgentDisplaySurvives()
}

// DetachAgentDisplay leaves the agent display to what keeps it as this daemon goes: nothing this daemon does on its
// way out closes it.
func (s *Service) DetachAgentDisplay() {
	if k, ok := s.backend.(agentDisplayKeeper); ok {
		k.DetachAgentDisplay()
	}
}

// AgentDisplay is the way to hold the agent display, or false on a computer
// that has none.
func (s *Service) AgentDisplay() (hold func(key string) (image.Rectangle, error), release func(key string), ok bool) {
	holder, ok := s.backend.(agentDisplayHolder)
	if !ok {
		return nil, nil, false
	}
	if parker, isParker := s.backend.(appParker); isParker && !parker.AgentDisplayAvailable() {
		return nil, nil, false
	}
	return holder.HoldAgentDisplay, holder.ReleaseAgentDisplay, true
}

// parkLeaseDefault is how long an idle agent's apps stay on the agent display
// before they go back. An agent that is thinking between two steps comes back
// well within it; one that is simply gone (closed, crashed) does not keep
// the person's apps off their screen for long.
const parkLeaseDefault = 10 * time.Minute // after the Worker's turn ends

// parkHold is the apps an idle agent left on the agent display.
type parkHold struct {
	pids  []int
	timer *time.Timer
	// display is the agent's hold on the display, kept with its apps.
	display func()
}

// DisplayKeptForAgents says whether the display is held on for agents: one is
// using the screen, or one went quiet and its time is not over (see
// holdParked). Without it the Mac's own display sleep, and the lock that
// follows it, run as usual.
func (s *Service) DisplayKeptForAgents() bool {
	s.agentMu.Lock()
	defer s.agentMu.Unlock()
	for _, agent := range s.agents {
		if agent.ctx.Err() == nil {
			return true
		}
	}
	for _, hold := range s.parkHolds {
		if hold.display != nil {
			return true
		}
	}
	return false
}

// holdParked keeps what the ending agent holds, for its next session or until
// the lease ends: the apps it moved to the agent display, and the display
// itself, which stays on so the Mac doesn't dim and lock between two steps.
// It says whether anything is held. Without idle (stopped, taken over, its
// Worker gone) nothing is.
func (s *Service) holdParked(agent *agentSession, idle bool) bool {
	if !idle {
		return false
	}
	agent.parkMu.Lock()
	var pids []int
	for pid, on := range agent.parked {
		if on {
			pids = append(pids, pid)
		}
	}
	agent.parkMu.Unlock()
	_, canHold := s.backend.(displayHolder)
	if len(pids) == 0 && !(canHold && agent.releaseDisplay != nil) {
		return false
	}
	sort.Ints(pids)
	lease := s.parkLease
	if lease == 0 {
		lease = parkLeaseDefault
	}
	// The lease counts from the agent's last action, not from the idle end.
	agent.mu.Lock()
	lastUse := agent.lastUse
	agent.mu.Unlock()
	remaining := max(lease-time.Since(lastUse), time.Second)
	worker := agent.worker
	s.agentMu.Lock()
	defer s.agentMu.Unlock()
	// Stopped or taken over after the idle end began: nothing is kept. Checked
	// under the lock a stop's dropHold takes next, so either the stop is seen
	// here or the hold made below is seen by it.
	if agent.stopped.Load() {
		return false
	}
	if s.parkHolds == nil {
		s.parkHolds = map[string]*parkHold{}
	}
	if old := s.parkHolds[worker]; old != nil {
		if old.timer != nil {
			old.timer.Stop()
		}
		if old.display != nil {
			old.display()
		}
	}
	hold := &parkHold{pids: pids}
	if canHold && agent.releaseDisplay != nil {
		// The hold on the display is handed over, not let go.
		hold.display, agent.releaseDisplay = agent.releaseDisplay, nil
	}
	turnActive := s.turnActive
	if turnActive == nil {
		// Without a way to tell a turn is running, the time since the
		// agent's last action decides.
		hold.timer = time.AfterFunc(remaining, func() { s.dropHold(worker) })
	}
	s.parkHolds[worker] = hold
	if alive := s.alive; alive != nil || turnActive != nil {
		every := s.aliveEvery
		if every == 0 {
			every = 3 * time.Second
		}
		go s.watchHold(worker, hold, alive, turnActive, lease, every)
	}
	return true
}

// watchHold gives back what an idle agent left, when it should go: at once
// when its Worker has ended (closed, or its Work done), and lease after its
// turn ended. While the Worker's turn is running the hold stays, however
// quiet the agent is (a build, a long wait); a new turn before the lease is
// up starts the count again.
func (s *Service) watchHold(worker string, hold *parkHold, alive, turnActive func(string) bool, lease, every time.Duration) {
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	missing := 0
	var turnEnded time.Time
	for range ticker.C {
		s.agentMu.Lock()
		current := s.parkHolds[worker] == hold
		s.agentMu.Unlock()
		if !current {
			return
		}
		if alive != nil {
			if alive(worker) {
				missing = 0
			} else if missing++; missing >= 2 {
				s.dropHold(worker)
				return
			}
		}
		if turnActive == nil {
			continue
		}
		switch {
		case turnActive(worker):
			turnEnded = time.Time{}
		case turnEnded.IsZero():
			turnEnded = time.Now()
		case time.Since(turnEnded) >= lease:
			s.dropHold(worker)
			return
		}
	}
}

// dropHold puts back the apps a Worker's idle agent left on the agent display.
func (s *Service) dropHold(worker string) {
	s.agentMu.Lock()
	hold := s.parkHolds[worker]
	delete(s.parkHolds, worker)
	s.agentMu.Unlock()
	if hold == nil {
		return
	}
	if hold.timer != nil {
		hold.timer.Stop()
	}
	if hold.display != nil {
		hold.display()
	}
	parker, _ := s.backend.(appParker)
	for _, pid := range hold.pids {
		if parker != nil {
			_ = parker.RestoreApp(pid)
		}
		s.freeApp(pid, worker)
	}
}

func (s *Service) releaseAllHolds() {
	s.agentMu.Lock()
	workers := make([]string, 0, len(s.parkHolds))
	for worker := range s.parkHolds {
		workers = append(workers, worker)
	}
	s.agentMu.Unlock()
	for _, worker := range workers {
		s.dropHold(worker)
	}
}
