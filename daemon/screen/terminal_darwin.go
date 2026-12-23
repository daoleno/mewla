//go:build darwin && !screenfake

package screen

import "strings"

// terminals are the terminal apps by bundle id (Warp's channels each have
// their own, all starting the same).
var terminals = map[string]bool{
	"com.apple.Terminal":     true,
	"com.googlecode.iterm2":  true,
	"com.mitchellh.ghostty":  true,
	"net.kovidgoyal.kitty":   true,
	"com.github.wez.wezterm": true,
	"org.alacritty":          true,
	"io.alacritty":           true,
}

func isTerminal(bundleID string) bool {
	return terminals[bundleID] || strings.HasPrefix(bundleID, "dev.warp.Warp")
}

// terminalInFront is one question to the system for the app in front; what
// app that is is read once per process.
var terminalInFront = func() bool {
	if !loadApps() {
		return false
	}
	front := false
	withPool(func() {
		if pid := frontPID(); pid != 0 {
			front = isTerminal(appBundle(pid).id)
		}
	})
	return front
}
