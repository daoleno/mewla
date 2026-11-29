//go:build screenrestart

package screencast

// A rig build (go build -tags screenrestart) restarts every view once.
func init() { restartAlways = true }
