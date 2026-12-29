package server

import (
	"net/http"
	"strings"

	"github.com/gorilla/websocket"

	"github.com/daoleno/mewla/daemon/auth"
)

// appSubprotocolPrefix starts the WebSocket subprotocol an app offers, beside
// its auth subprotocol, to say which app it is: mewla.app.<platform>.<version>
// ("mewla.app.android.0.4.6"). The daemon never selects it; one from before
// ignores it. `mewla devices list` shows what each device said, so it is
// known when no paired device still runs an app that needs an old path.
const appSubprotocolPrefix = "mewla.app."

// The app says beside it which build it is, each in a subprotocol of its own (an
// older daemon would keep what follows a version as part of it):
// mewla.channel.<channel>, and on Android mewla.phone-data.<kind>.<kind>, the
// kinds of phone data that build has, or mewla.phone-data.none.
const (
	channelSubprotocolPrefix   = "mewla.channel."
	phoneDataSubprotocolPrefix = "mewla.phone-data."
)

var appChannels = map[string]bool{"github": true, "play": true, "app-store": true, "testflight": true}

var appPlatforms = map[string]bool{"android": true, "ios": true, "web": true, "desktop": true}

// clientAppFromRequest is what the app connection's handshake says about the
// app. An app that names none and signs in with an Authorization header is the
// Expo app (before 0.4); every app since signs in with the mewla.auth.
// subprotocol.
func clientAppFromRequest(r *http.Request) auth.ClientApp {
	app := auth.ClientApp{AppLegacy: strings.TrimSpace(r.Header.Get("Authorization")) != ""}
	var channel, phoneData string
	for _, protocol := range websocket.Subprotocols(r) {
		if said, ok := strings.CutPrefix(protocol, channelSubprotocolPrefix); ok && appChannels[said] {
			channel = said
		}
		if said, ok := strings.CutPrefix(protocol, phoneDataSubprotocolPrefix); ok && validPhoneData(said) {
			phoneData = said
		}
		rest, ok := strings.CutPrefix(protocol, appSubprotocolPrefix)
		if !ok {
			continue
		}
		platform, version, ok := strings.Cut(rest, ".")
		if !ok || !appPlatforms[platform] || !validAppVersion(version) {
			continue
		}
		app = auth.ClientApp{AppVersion: version, AppPlatform: platform}
	}
	if app.AppVersion != "" {
		app.AppChannel, app.AppPhoneData = channel, phoneData
	}
	return app
}

// validPhoneData admits a short list of kinds' names, also ones this daemon
// does not know: a newer app has more.
func validPhoneData(kinds string) bool {
	if kinds == "" || len(kinds) > 512 {
		return false
	}
	for _, c := range kinds {
		if !(c >= 'a' && c <= 'z' || c == '_' || c == '.') {
			return false
		}
	}
	return true
}

// validAppVersion admits a SemVer-shaped version ("0.4.6", "0.4.7-beta.1"),
// short and in a token's characters, so a device cannot store anything else.
func validAppVersion(version string) bool {
	if version == "" || len(version) > 32 || version[0] < '0' || version[0] > '9' {
		return false
	}
	for _, c := range version {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '.' || c == '-' || c == '+') {
			return false
		}
	}
	return true
}
