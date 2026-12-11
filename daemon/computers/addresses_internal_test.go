package computers

import (
	"slices"
	"testing"

	"github.com/daoleno/mewla/daemon/auth"
)

func addressManager(t *testing.T) *Manager {
	t.Helper()
	identity, err := auth.NewManager(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	m, err := NewManager(Options{Auth: identity, StateDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	m.state.Peers = []outboundPeer{{Name: "mini", DaemonID: "d1", URLs: []string{"http://100.105.37.16:9876"}}}
	return m
}

// A computer that gained an address since it was paired (it signed in to
// Mewla remote access) says so in its hello; the computer that dials it keeps
// the usable ones, for good.
func TestAComputersNewAddressIsLearnedFromItsHello(t *testing.T) {
	m := addressManager(t)
	m.learnAddresses("d1", []string{
		"https://brave-otter-1234.m.mewla.ai/",
		"http://100.105.37.16:9876", // known already
		"http://127.0.0.1:9876",     // the dialing computer itself
		"http://203.0.113.7:9876",   // plain HTTP on a shared network
	})
	want := []string{"http://100.105.37.16:9876", "https://brave-otter-1234.m.mewla.ai"}
	if got := m.state.Peers[0].URLs; !slices.Equal(got, want) {
		t.Fatalf("urls = %v, want %v", got, want)
	}
	saved, err := loadState(m.dir)
	if err != nil || !slices.Equal(saved.Peers[0].URLs, want) {
		t.Fatalf("saved = %+v, %v", saved.Peers, err)
	}
	for i := 0; i < 20; i++ {
		m.learnAddresses("d1", []string{"https://a" + string(rune('a'+i)) + ".example"})
	}
	if n := len(m.state.Peers[0].URLs); n != maxPeerURLs {
		t.Fatalf("kept %d addresses, want at most %d", n, maxPeerURLs)
	}
}

// The address whose channel keeps ending (the tailnet path at peak hours) is
// dialed after the one that holds (the relay); without trouble the stored
// order stands.
func TestDialingPrefersTheAddressThatHolds(t *testing.T) {
	m := addressManager(t)
	tailnet, relay := "http://100.105.37.16:9876", "https://brave-otter-1234.m.mewla.ai"
	urls := []string{tailnet, relay}
	if got := m.dialOrder("out:d1", urls); !slices.Equal(got, urls) {
		t.Fatalf("no trouble: %v", got)
	}
	for i := 0; i < 3; i++ {
		m.noteAddrTrouble("out:d1", tailnet)
	}
	m.noteAddrTrouble("out:d1", relay)
	if got := m.dialOrder("out:d1", urls); !slices.Equal(got, []string{relay, tailnet}) {
		t.Fatalf("after the tailnet path dropped 3 times: %v", got)
	}
}
