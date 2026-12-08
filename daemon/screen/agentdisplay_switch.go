package screen

import "errors"

// agentDisplaySwitch is a computer whose agents' display is the person's to
// turn on (Windows: it needs a display driver, installed once with their
// administrator consent). Elsewhere agents' displays need no switch (a Mac's)
// or have the browser's own (Linux's virtual screen).
type agentDisplaySwitch interface {
	// SetAgentDisplayOn turns it on or off; dir is where it may keep what it
	// downloads. Turning it on may start an install that ends later: the
	// switch goes off again if it fails (done hears how, nil when it worked).
	SetAgentDisplayOn(on bool, dir string, done func(error))
	// AgentDisplayOn says whether it is on, and whether it is being installed.
	AgentDisplayOn() (on, installing bool)
}

// errNoAgentDisplaySwitch: this computer's agents' display has no switch.
var errNoAgentDisplaySwitch = errors.New("This computer has no agents' display switch")

// AgentDisplaySwitch says whether agents' windows go to a display of their own
// (on), on a computer where that is the person's choice (supported).
func (s *Service) AgentDisplaySwitch() (on, supported bool) {
	sw, ok := s.backend.(agentDisplaySwitch)
	if !ok {
		return false, false
	}
	on, _ = sw.AgentDisplayOn()
	return on, true
}

// SetAgentDisplaySwitch turns the agents' display on or off and keeps the
// choice; on can start the driver's install, which asks at the computer.
func (s *Service) SetAgentDisplaySwitch(on bool) error {
	sw, ok := s.backend.(agentDisplaySwitch)
	if !ok {
		return errNoAgentDisplaySwitch
	}
	if err := s.update(func(c *Config) error { c.AgentDisplay = on; return nil }); err != nil {
		return err
	}
	sw.SetAgentDisplayOn(on, s.stateDir, s.agentDisplayInstalled)
	return nil
}

// agentDisplayInstalled hears how an install the switch started ended: one
// that failed turns the switch off again, so it says what is so.
func (s *Service) agentDisplayInstalled(err error) {
	if err == nil {
		return
	}
	logger.Warn("the agents' display wasn't added", "err", err.Error())
	_ = s.update(func(c *Config) error { c.AgentDisplay = false; return nil })
}

// applyAgentDisplaySwitch gives the backend the kept choice, at start.
func (s *Service) applyAgentDisplaySwitch() {
	sw, ok := s.backend.(agentDisplaySwitch)
	if !ok {
		return
	}
	cfg, err := LoadConfig(s.stateDir)
	if err != nil {
		return
	}
	sw.SetAgentDisplayOn(cfg.AgentDisplay, s.stateDir, s.agentDisplayInstalled)
}
