package main

import (
	"errors"
	"io"
	"reflect"
	"strings"
	"testing"

	"pgregory.net/rapid"
)

// Bug 016934a45: when remote access was on but admitting the phone through it
// failed, mewla pair printed a note and showed the QR the address book gave,
// which was that same hosted address as a direct pairing: the phone saved it
// without the pinned Link route and never connected. Property: for any
// addresses, an admission that failed never returns a QR whose phone address
// is the remote access address (trailing slashes aside); one that succeeded
// puts its connect link in the QR; and the links are otherwise left as given.
func TestPropFailedRemoteAdmissionNeverShowsTheRemoteAddressAsDirect(t *testing.T) {
	host := rapid.StringMatching(`https://[a-z]{1,8}\.example(:[0-9]{2,4})?`)
	rapid.Check(t, func(t *rapid.T) {
		remote := ""
		if rapid.Bool().Draw(t, "remoteOn") {
			remote = host.Draw(t, "remote") + strings.Repeat("/", rapid.IntRange(0, 2).Draw(t, "remoteSlashes"))
		}
		var in pairingLinks
		switch rapid.IntRange(0, 2).Draw(t, "ranked") {
		case 0: // the address book ranked the remote address first
			if remote != "" {
				in.phoneAddress = strings.TrimRight(remote, "/") + strings.Repeat("/", rapid.IntRange(0, 2).Draw(t, "phoneSlashes"))
			}
		case 1: // Wi-Fi or Tailscale first
			in.phoneAddress = host.Draw(t, "other")
		}
		if in.phoneAddress != "" {
			in.phoneLink = "mewla://pair?" + in.phoneAddress
		}
		in.localBrowser = "http://127.0.0.1:9876/"
		var admission error
		connect, address := "", ""
		if rapid.Bool().Draw(t, "failed") {
			admission = errors.New("relay admission timed out")
		} else if rapid.Bool().Draw(t, "linked") {
			connect, address = "mewla://connect?link", "Mewla Link"
		}

		out, err := applyRemotePairing(in, remote, connect, address, admission, io.Discard)
		switch {
		case admission != nil && err == nil && remote != "" &&
			strings.TrimRight(out.phoneAddress, "/") == strings.TrimRight(remote, "/"):
			t.Fatalf("admission failed, yet the QR shows remote access %q as a direct address", out.phoneAddress)
		case admission != nil && err == nil && !reflect.DeepEqual(out, in):
			t.Fatalf("admission failed: links changed %+v -> %+v", in, out)
		case admission == nil && err != nil:
			t.Fatalf("admission worked, yet pairing failed: %v", err)
		case admission == nil && connect != "" && (out.phoneLink != connect || out.phoneAddress != address):
			t.Fatalf("admission worked: QR %q (%q), want the connect link", out.phoneLink, out.phoneAddress)
		case admission == nil && connect == "" && !reflect.DeepEqual(out, in):
			t.Fatalf("no connect link: links changed %+v -> %+v", in, out)
		}
	})
}
