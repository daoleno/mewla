package agentuse

import (
	"slices"
	"testing"
)

// 12-23: macOS told the owner that Mewla was prevented from modifying apps:
// a Chrome started by the daemon itself copies its app in Mewla's name.
func TestAMacStartsChromeInChromesOwnName(t *testing.T) {
	const mac = "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"
	for _, one := range []struct {
		goos, executable string
		want             []string
	}{
		{"darwin", mac, []string{"/usr/bin/open", "-n", "-a", "/Applications/Google Chrome.app", "--args", "--profile-directory=Default", "https://example.com"}},
		{"linux", "/opt/google/chrome/chrome", []string{"/opt/google/chrome/chrome", "--profile-directory=Default", "https://example.com"}},
		{"windows", `C:\Chrome\chrome.exe`, []string{`C:\Chrome\chrome.exe`, "--profile-directory=Default", "https://example.com"}},
	} {
		if got := chromeCommand(one.goos, one.executable, []string{"-n"}, []string{"--profile-directory=Default", "https://example.com"}).Args; !slices.Equal(got, one.want) {
			t.Errorf("%s: %q, want %q", one.goos, got, one.want)
		}
	}
}
