package enrollment

import "strings"

// BrowserName names a browser by its User-Agent: "Chrome on macOS",
// "Headless Chrome on Linux". It is the browser's own word, good for telling
// devices apart and for spotting a scanner, not for trust. "" when nothing is
// recognised.
func BrowserName(userAgent string) string {
	ua := userAgent
	browser := ""
	switch {
	case strings.Contains(ua, "HeadlessChrome"):
		browser = "Headless Chrome"
	case strings.Contains(ua, "Edg/") || strings.Contains(ua, "EdgA/") || strings.Contains(ua, "EdgiOS/"):
		browser = "Edge"
	case strings.Contains(ua, "OPR/") || strings.Contains(ua, "OPiOS/"):
		browser = "Opera"
	case strings.Contains(ua, "SamsungBrowser/"):
		browser = "Samsung Internet"
	case strings.Contains(ua, "Firefox/") || strings.Contains(ua, "FxiOS/"):
		browser = "Firefox"
	case strings.Contains(ua, "CriOS/") || strings.Contains(ua, "Chrome/") || strings.Contains(ua, "Chromium/"):
		browser = "Chrome"
	case strings.Contains(ua, "Safari/") && strings.Contains(ua, "Version/"):
		browser = "Safari"
	}
	system := ""
	switch {
	case strings.Contains(ua, "iPhone") || strings.Contains(ua, "iPad") || strings.Contains(ua, "iPod"):
		system = "iOS"
	case strings.Contains(ua, "Android"):
		system = "Android"
	case strings.Contains(ua, "CrOS"):
		system = "ChromeOS"
	case strings.Contains(ua, "Mac OS X") || strings.Contains(ua, "Macintosh"):
		system = "macOS"
	case strings.Contains(ua, "Windows"):
		system = "Windows"
	case strings.Contains(ua, "Linux") || strings.Contains(ua, "X11"):
		system = "Linux"
	}
	switch {
	case browser != "" && system != "":
		return browser + " on " + system
	case browser != "":
		return browser
	case system != "":
		return "A browser on " + system
	}
	return ""
}

// ViaWords says how a request reached this computer, from clientaddr.Path:
// the rough "where" Mewla knows without looking an address up anywhere.
func ViaWords(path string) string {
	switch path {
	case "relay":
		return "remote access"
	case "lan":
		return "local network"
	case "tailscale":
		return "Tailscale"
	case "loopback":
		return "this computer"
	case "direct":
		return "internet"
	}
	return ""
}
