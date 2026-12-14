// Package screen lets paired devices view and control this computer's screen.
//
// A platform Backend captures the display and injects input; the daemon
// pushes it as video over WebRTC (package screencast), signalled over the
// device-authenticated WebSocket, so the phone's viewer is the same on every
// platform. Each device needs the
// owner's one-time approval on this computer, and the operating system's own
// permissions where it has them.
package screen

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"github.com/daoleno/mewla/daemon/atomicfile"
	"github.com/daoleno/mewla/daemon/vdisplay"
)

const configFile = "screen.json"

var (
	// ErrDisabled is the owner's local kill switch.
	ErrDisabled = errors.New("Screen is turned off on this computer. Run `mewla screen enable` there to allow it again")
	// ErrNotApproved means this device has not been allowed on this computer.
	ErrNotApproved = errors.New("This device isn't allowed to use Screen on this computer yet")
	// ErrDenied means the person at the computer declined or didn't answer.
	ErrDenied = errors.New("Screen wasn't allowed on the computer. Someone there has to click Allow")
)

// Approval records that the owner allowed one device, at the computer.
type Approval struct {
	Name       string    `json:"name"`
	ApprovedAt time.Time `json:"approved_at"`
}

// Config is stored 0600 in the daemon state dir.
type Config struct {
	// Disabled is set by `mewla screen disable` and blocks every device.
	Disabled bool                `json:"disabled,omitempty"`
	Devices  map[string]Approval `json:"devices,omitempty"`
	// AllowSleep turns off the default keep-awake.
	AllowSleep bool `json:"allow_sleep,omitempty"`
	// AgentDisplay: agents' windows go to a display of their own where that
	// is the person's choice (Windows: Settings › Agents › Virtual screen,
	// which installs a display driver with their consent).
	AgentDisplay bool `json:"agent_display,omitempty"`
}

// Approved reports whether a device may open the screen.
func (c Config) Approved(deviceID string) bool {
	_, ok := c.Devices[deviceID]
	return !c.Disabled && ok
}

// KeepAwake reports whether this computer should stay awake for viewers:
// once any device is allowed, unless the owner turned it off.
func (c Config) KeepAwake() bool { return !c.Disabled && len(c.Devices) > 0 && !c.AllowSleep }

func LoadConfig(stateDir string) (Config, error) {
	raw, err := os.ReadFile(filepath.Join(stateDir, configFile))
	if errors.Is(err, os.ErrNotExist) {
		return Config{}, nil
	}
	if err != nil {
		return Config{}, err
	}
	var cfg Config
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return Config{}, fmt.Errorf("read %s: %w", configFile, err)
	}
	return cfg, nil
}

func SaveConfig(stateDir string, cfg Config) error {
	raw, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return err
	}
	return atomicfile.Write(filepath.Join(stateDir, configFile), append(raw, '\n'), 0o600)
}

// Status is what a paired device sees before it opens a viewer.
type Status struct {
	Supported bool   `json:"supported"`
	Platform  string `json:"platform"`
	Reason    string `json:"reason,omitempty"`
	// Started names the daemon process answering (set by the server): a
	// restart changes it.
	Started string `json:"started,omitempty"`
	// Name is this computer's name.
	Name     string `json:"name,omitempty"`
	Disabled bool   `json:"disabled"`
	// Approved is about the device that asked.
	Approved    bool         `json:"approved"`
	Permissions []Permission `json:"permissions,omitempty"`
	// Ready means the device can open a viewer now.
	Ready bool `json:"ready"`
	// Video is how the viewer gets the picture: "webrtc" (pushed H.264). An
	// app looks for it before it opens a viewer; a computer from before the
	// video sends none.
	Video string `json:"video,omitempty"`
	// KeepAwake is the owner's setting; Power.KeepingAwake is what holds now.
	KeepAwake bool   `json:"keep_awake"`
	Power     *Power `json:"power,omitempty"`
	// CanRestart means a service manager restarts Mewla, so Restart may be
	// offered for a permission that needs it.
	CanRestart bool `json:"can_restart,omitempty"`
	// Agent is the agent using the screen now.
	Agent *AgentState `json:"agent,omitempty"`
	// Agents are all the agents using the screen, longest first: Agent is the
	// first of them.
	Agents []AgentState `json:"agents,omitempty"`
	// Locked means the computer is locked now, so a viewer sees its login
	// window and the display may sleep.
	Locked bool `json:"locked,omitempty"`
	// AgentDisplays means agents here each use a display of their own (Linux),
	// listed and viewed one by one, instead of this computer's screen.
	AgentDisplays bool `json:"agent_displays,omitempty"`
	// Local means the device that asked is on this computer itself: its
	// screen is the one the person is looking at, so a live view of it would
	// only mirror the viewer. The server sets it from the request.
	Local bool `json:"local,omitempty"`
}

// Service reads its config on every use, so `mewla screen enable|disable`
// takes effect without restarting the daemon.
type Service struct {
	stateDir string
	backend  Backend
	awake    keeper
	// confirm serializes approval prompts: one question on screen at a time.
	confirm sync.Mutex
	// write serializes config changes; reads go straight to disk.
	write sync.Mutex
	// restart, when set, stops Mewla so its service manager starts it again.
	restart func()

	// control holds who controls the screen: one person or one agent.
	control sync.Mutex
	// current is a person's viewer, if one has the screen. agentControls are
	// the agents acting on it: any number of them at once, each on its own
	// apps, until a person's viewer takes it.
	current       *Control
	agentControls map[*Control]struct{}
	agentMu       sync.Mutex
	// agents are the agents using this computer, by Worker.
	agents map[string]*agentSession
	// screenSem lets one agent at a time act on the screen itself (the
	// pointer and keyboard are one set); actions on an app that isn't in front
	// don't take it.
	screenSem chan struct{}
	// posts is what any agent last posted, so no agent reads another's events
	// as a person's.
	posts     sharedPosts
	appOwners map[int]string
	// appSince is when each app's owner took it; slotHolder and slotSince
	// who acts on the screen itself now, and since when (screenSlot).
	appSince   map[int]time.Time
	slotHolder string
	slotSince  time.Time
	// parkHolds are the apps an idle agent left on the agent display, by Worker
	// (see parking.go); parkLease is how long, 0 for the default.
	parkHolds map[string]*parkHold
	parkLease time.Duration
	// agentWindows are the agents' browser windows on the agent display, as
	// Screen lists them (made on first use; see AgentWindows).
	agentWindows *AgentWindows
	// alive says whether a Worker is still running (see SetWorkerAlive);
	// aliveEvery is how often to ask, 0 for the default.
	alive      func(worker string) bool
	aliveEvery time.Duration
	// turnActive says whether a Worker has a turn running (SetWorkerTurnActive).
	turnActive func(worker string) bool
	workerName func(id string) string
	// onScreen says a Worker acts on the person's own screen, where they see
	// it (Brain in Quick Chat): the apps it works in are never moved to the
	// agent display.
	onScreen  func(worker string) bool
	agentGate func() bool
	// stopHook hears of each Worker the person stops (SetStopHook).
	stopHook func(worker string)
	// stopTold holds the Workers the person stopped that have not heard so
	// yet: the next action of each is refused once, saying so (agentMu).
	stopTold map[string]bool
	// stopHeld holds the Workers whose Stop lasts until ReleaseStop: every action is refused, saying the
	// person pressed Stop (agentMu). Quick Chat's Stop of Brain holds until the person asks Brain again.
	stopHeld map[string]bool
	// agentPosted is when an ended agent session last posted input.
	agentPosted time.Time
	// elementIDs is the last element id given out: every app read numbers
	// its elements after it, so an id never comes back meaning another.
	elementIDs atomic.Int64
	// auditMu serializes the agent audit log.
	auditMu     sync.Mutex
	auditPruned bool
	// agentIdle ends an agent's control after this long unused; tests
	// shorten it.
	agentIdle time.Duration
	// holds counts who needs the display awake; lockPoll, when set, is how
	// often a viewer looks at the lock (tests shorten it).
	holds    displayHolds
	lockPoll time.Duration
}

func NewService(stateDir string) *Service { return NewServiceWith(stateDir, newBackend()) }

// NewPlatformService is the daemon's Service: this computer's own screen, or
// on Linux the agents' displays on the agent screen.
func NewPlatformService(stateDir string, displays *vdisplay.Service) *Service {
	return NewServiceWith(stateDir, platformBackend(displays))
}

// NewServiceWith uses an explicit backend, for tests.
func NewServiceWith(stateDir string, backend Backend) *Service {
	if b, ok := backend.(interface{ setStateDir(string) }); ok {
		b.setStateDir(stateDir)
	}
	return &Service{stateDir: stateDir, backend: backend}
}

// Run holds this computer awake while Screen is allowed and keep-awake is
// on, re-reading the config so the CLI takes effect within seconds. The hold
// ends with ctx and, on macOS, with the daemon process.
func (s *Service) Run(ctx context.Context) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	defer s.awake.set(false)
	s.applyAgentDisplaySwitch()
	for {
		s.syncAwake()
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (s *Service) syncAwake() {
	cfg, err := LoadConfig(s.stateDir)
	s.awake.set(err == nil && cfg.KeepAwake())
}

func (s *Service) update(change func(*Config) error) error {
	s.write.Lock()
	defer s.write.Unlock()
	cfg, err := LoadConfig(s.stateDir)
	if err != nil {
		return err
	}
	if err := change(&cfg); err != nil {
		return err
	}
	if err := SaveConfig(s.stateDir, cfg); err != nil {
		return err
	}
	s.syncAwake()
	return nil
}

// Status reports support, permissions and this device's approval.
func (s *Service) Status(ctx context.Context, deviceID string) Status {
	capability := s.backend.Capability(ctx)
	if _, perAgent := s.backend.(workerStarter); perAgent && capability.Supported {
		// Agents each have a display of their own (Linux): there is no
		// screen of the person's to view, and agents' displays are listed
		// and viewed on their own, so they aren't the screen's agents either.
		return Status{Platform: runtime.GOOS, Reason: errLinuxViewerText, Name: computerName(), AgentDisplays: true}
	}
	status := Status{
		Supported:   capability.Supported,
		Platform:    runtime.GOOS,
		Reason:      capability.Reason,
		Name:        computerName(),
		Permissions: capability.Permissions,
	}
	cfg, err := LoadConfig(s.stateDir)
	if err != nil {
		status.Reason = err.Error()
		return status
	}
	status.Disabled = cfg.Disabled
	status.Approved = cfg.Approved(deviceID)
	status.KeepAwake = cfg.KeepAwake()
	if capability.Supported {
		status.Power = readPower()
		if status.Power != nil {
			status.Power.KeepingAwake = s.awake.holding()
			status.Power.DisplayKeptForAgents = s.DisplayKeptForAgents()
		}
	}
	status.Ready = capability.Ready() && status.Approved
	if reporter, ok := s.backend.(presenceReporter); ok && capability.Supported {
		status.Locked = reporter.Presence().Locked
	}
	status.CanRestart = s.restart != nil
	if agents := s.Agents(); len(agents) > 0 {
		status.Agent = &agents[0]
		status.Agents = agents
	}
	return status
}

// SetRestart lets an allowed device restart Mewla to apply a permission;
// only set it when a service manager starts Mewla again.
func (s *Service) SetRestart(restart func()) {
	s.restart = restart
	if b, ok := s.backend.(interface{ SetRestart(func()) }); ok {
		b.SetRestart(restart)
	}
}

// ErrNoRestart means nothing would start Mewla again after it stops.
var ErrNoRestart = errors.New("Mewla isn't running as a service on this computer; restart it there")

// Restart stops Mewla shortly after returning, for an allowed device.
func (s *Service) Restart(deviceID string) error {
	if err := s.allowed(deviceID); err != nil {
		return err
	}
	if s.restart == nil {
		return ErrNoRestart
	}
	time.AfterFunc(300*time.Millisecond, s.restart)
	return nil
}

// RestartNow is Restart for Mewla's own permission card (no device is asking):
// Mewla stops at once so its service manager starts it again, which is what
// makes a granted Accessibility count. Where nothing would start it again it
// refuses (ErrNoRestart).
func (s *Service) RestartNow() error {
	if s.restart == nil {
		return ErrNoRestart
	}
	s.restart()
	return nil
}

// Enable asks the person at this computer to allow a device, once, and then
// asks the operating system for any missing permission while they are there.
func (s *Service) Enable(ctx context.Context, deviceID, deviceName string) error {
	if !s.backend.Capability(ctx).Supported {
		return ErrUnsupported
	}
	cfg, err := LoadConfig(s.stateDir)
	if err != nil {
		return err
	}
	if cfg.Disabled {
		return ErrDisabled
	}
	if !cfg.Approved(deviceID) {
		s.confirm.Lock()
		allowed, err := s.backend.Confirm(ctx, deviceName)
		s.confirm.Unlock()
		if err != nil {
			return err
		}
		if !allowed {
			return ErrDenied
		}
		err = s.update(func(cfg *Config) error {
			if cfg.Disabled {
				return ErrDisabled
			}
			if cfg.Devices == nil {
				cfg.Devices = map[string]Approval{}
			}
			cfg.Devices[deviceID] = Approval{Name: deviceName, ApprovedAt: time.Now().UTC()}
			return nil
		})
		if err != nil {
			return err
		}
	}
	s.backend.RequestPermissions(ctx)
	return nil
}

// OpenSettings shows the settings page for a permission on this computer.
func (s *Service) OpenSettings(ctx context.Context, deviceID, permission string) error {
	if err := s.allowed(deviceID); err != nil {
		return err
	}
	return s.backend.OpenSettings(ctx, permission)
}

// SetKeepAwake changes keep-awake for an allowed device.
func (s *Service) SetKeepAwake(deviceID string, keep bool) error {
	if err := s.allowed(deviceID); err != nil {
		return err
	}
	return s.update(func(cfg *Config) error {
		cfg.AllowSleep = !keep
		return nil
	})
}

// Allowed reports whether a device may keep its viewer open.
func (s *Service) Allowed(deviceID string) bool { return s.allowed(deviceID) == nil }

func (s *Service) allowed(deviceID string) error {
	cfg, err := LoadConfig(s.stateDir)
	if err != nil {
		return err
	}
	if cfg.Disabled {
		return ErrDisabled
	}
	if !cfg.Approved(deviceID) {
		return ErrNotApproved
	}
	return nil
}

// Disable is the local kill switch: it blocks every device and forgets their
// approvals, so each must be allowed again at this computer.
func (s *Service) Disable() error {
	s.StopAgent()
	return s.update(func(cfg *Config) error {
		cfg.Disabled = true
		cfg.Devices = nil
		return nil
	})
}

// Forget drops the approvals of devices that are no longer paired, so a
// revoked device stops keeping this computer awake.
func (s *Service) Forget(paired func(deviceID string) bool) error {
	s.write.Lock()
	defer s.write.Unlock()
	cfg, err := LoadConfig(s.stateDir)
	if err != nil {
		return err
	}
	forgotten := false
	for id := range cfg.Devices {
		if !paired(id) {
			delete(cfg.Devices, id)
			forgotten = true
		}
	}
	if !forgotten {
		return nil
	}
	if err := SaveConfig(s.stateDir, cfg); err != nil {
		return err
	}
	s.syncAwake()
	return nil
}

// EnableLocally lifts the kill switch. Devices still need approval.
func (s *Service) EnableLocally(allowSleep bool) error {
	return s.update(func(cfg *Config) error {
		cfg.Disabled = false
		cfg.AllowSleep = allowSleep
		return nil
	})
}

// Capability exposes the backend's state for the local CLI.
func (s *Service) Capability(ctx context.Context) Capability { return s.backend.Capability(ctx) }
