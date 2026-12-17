package screen

// agentDisplayInstaller is a computer whose agents' display needs a driver
// installed once (Windows: with the person's administrator consent at the
// computer). Elsewhere agents' displays need nothing installed (a Mac's) or are
// the browser's own (Linux's virtual screen).
type agentDisplayInstaller interface {
	// AddAgentDisplay installs the agents' display where it isn't yet; dir is
	// where it may keep what it downloads. An install ends later: done hears
	// how (nil when it worked). Nothing to install calls nothing.
	AddAgentDisplay(dir string, done func(error))
}

// addAgentDisplay gives agents their display at start: always, where the
// computer can have one. An install that fails or is refused is only logged;
// the next start asks again.
func (s *Service) addAgentDisplay() {
	in, ok := s.backend.(agentDisplayInstaller)
	if !ok {
		return
	}
	in.AddAgentDisplay(s.stateDir, func(err error) {
		if err != nil {
			logger.Warn("the agents' display wasn't added", "err", err.Error())
		}
	})
}
