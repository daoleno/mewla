//go:build !linux && !darwin

package watcher

import "errors"

// releaseLocalProcess: this platform has no per-process release; Worker close
// stops the whole Session.
func (w *Watcher) releaseLocalProcess(string, int, string) error {
	return errors.New("releasing one process is not available on this computer; close the Worker instead")
}
