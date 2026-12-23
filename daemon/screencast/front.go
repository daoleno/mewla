package screencast

import "time"

// A PC keyboard's Control+C is Command+C on a Mac, but in a terminal there it
// must stop the program. The viewer decides what a key becomes
// (client/core/screen/remoteKeys.ts), so it is told when the app in front
// becomes a terminal and when it no longer is, on the "input" channel:
//
//	247, 1 or 0
//
// Only a viewer that says it takes this computer's messages (clipHello) gets
// it, and it takes "no terminal" until told.
const (
	terminalMessage = 247
	// terminalEvery is how often the app in front is looked at: sooner than
	// a person who switched to a terminal presses the next shortcut.
	terminalEvery = 200 * time.Millisecond
)

// watchTerminal tells the viewer about the app in front until the session ends.
func (s *Session) watchTerminal() {
	tick := time.NewTicker(terminalEvery)
	defer tick.Stop()
	told := false
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-tick.C:
		}
		s.inMu.Lock()
		listens := s.clip.wanted
		s.inMu.Unlock()
		if !listens || s.input == nil {
			continue
		}
		now := s.cfg.Terminal()
		if now == told {
			continue
		}
		msg := []byte{terminalMessage, 0}
		if now {
			msg[1] = 1
		}
		if s.input.Send(msg) == nil {
			told = now
		}
	}
}
