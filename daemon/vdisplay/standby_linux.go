package vdisplay

import "errors"

// Reserve only binds the current monitor's identity. It takes no picture,
// installs no input/clipboard hooks and does not count a viewer or touch the
// worker's idle deadline. Reopening after Stop needs a fresh grant.
func (s *Service) Reserve(worker string) (int, int, <-chan struct{}, func() (*Viewer, error), error) {
	w := s.live(worker)
	if w == nil {
		return 0, 0, nil, nil, errNoScreen
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.detached || s.displays[worker] != w {
		return 0, 0, nil, nil, errNoScreen
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.halted || w.windows == 0 && w.liveApps() == 0 {
		return 0, 0, nil, nil, errors.New("display unavailable")
	}
	if w.standby == nil {
		w.standby = make(chan struct{})
	}
	generation := w.standby
	r := w.shownLocked()
	return r.Dx(), r.Dy(), generation, func() (*Viewer, error) {
		if s.live(worker) != w {
			return nil, errNoScreen
		}
		w.mu.Lock()
		valid := w.standby == generation && !w.halted && (w.windows > 0 || w.liveApps() > 0)
		w.mu.Unlock()
		if !valid {
			return nil, errNoScreen
		}
		view := s.viewMonitor(w)
		select {
		case <-generation:
			view.Close()
			return nil, errNoScreen
		default:
			return view, nil
		}
	}, nil
}

func (w *workerDisplay) invalidateStandby() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.invalidateStandbyLocked()
}
func (w *workerDisplay) invalidateStandbyLocked() {
	if w.standby != nil {
		close(w.standby)
		w.standby = nil
	}
}
