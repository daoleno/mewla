package computers_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/daoleno/mewla/daemon/computers"
)

// A computer that signs in to Mewla remote access while its channel is up
// says so in its next hello, and the computer that dials it keeps the new
// address in the pairing (12-11: the relay path held while the tailnet path
// to two Macs dropped every half minute).
func TestTheOtherComputersNewAddressArrivesInItsHello(t *testing.T) {
	t.Cleanup(computers.FastTimings())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	linux := newComputer(t, ctx, "linux")
	mac := newComputer(t, ctx, "mac")
	p := pairPhone(t, linux, mac)
	connectWithPhone(t, p, linux, mac)
	eventually(t, "online", func() bool { return linux.peer("mac").Online })

	relay := []string{"https://mac-otter-1234.m.mewla.ai"}
	mac.addresses.Store(&relay)
	eventually(t, "the relay address learned", func() bool {
		raw, err := os.ReadFile(filepath.Join(linux.auth.StorageDir(), "computers", "computers.json"))
		if err != nil {
			return false
		}
		var state struct {
			Peers []struct {
				URLs []string `json:"urls"`
			} `json:"peers"`
		}
		if json.Unmarshal(raw, &state) != nil || len(state.Peers) != 1 {
			return false
		}
		return slices.Contains(state.Peers[0].URLs, relay[0])
	})
	if !linux.peer("mac").Online {
		t.Fatal("learning an address dropped the channel")
	}
}
