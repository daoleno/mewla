//go:build darwin && !screenfake

package screen

import "testing"

func TestTerminalApps(t *testing.T) {
	for _, id := range []string{"com.apple.Terminal", "com.googlecode.iterm2", "com.mitchellh.ghostty", "dev.warp.Warp-Stable", "net.kovidgoyal.kitty", "com.github.wez.wezterm", "org.alacritty"} {
		if !isTerminal(id) {
			t.Errorf("%s is a terminal", id)
		}
	}
	for _, id := range []string{"", "com.apple.TextEdit", "com.google.Chrome", "com.microsoft.VSCode"} {
		if isTerminal(id) {
			t.Errorf("%s is no terminal", id)
		}
	}
}
