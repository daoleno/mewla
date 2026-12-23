package computers

import (
	"slices"
	"testing"
	"time"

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

// troubleAt records trouble on address ago before now.
func troubleAt(m *Manager, key, address string, ago ...time.Duration) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.state.AddrTrouble == nil {
		m.state.AddrTrouble = map[string]map[string][]time.Time{}
	}
	if m.state.AddrTrouble[key] == nil {
		m.state.AddrTrouble[key] = map[string][]time.Time{}
	}
	for _, d := range ago {
		m.state.AddrTrouble[key][address] = append(m.state.AddrTrouble[key][address], time.Now().Add(-d))
	}
	m.saveLocked()
}

// The address whose channel keeps ending (the tailnet path at peak hours) is
// dialed after the one that holds (the relay); without trouble the stored
// order stands, and trouble older than addrMemory no longer counts.
func TestDialingPrefersTheAddressThatHolds(t *testing.T) {
	m := addressManager(t)
	tailnet, relay := "http://100.105.37.16:9876", "https://brave-otter-1234.m.mewla.ai"
	urls := []string{tailnet, relay}
	if got := m.dialOrder("out:d1", urls); !slices.Equal(got, urls) {
		t.Fatalf("no trouble: %v", got)
	}
	troubleAt(m, "out:d1", tailnet, 40*time.Minute, 25*time.Minute, 3*time.Minute)
	m.noteAddrTrouble("out:d1", relay)
	if got := m.dialOrder("out:d1", urls); !slices.Equal(got, []string{relay, tailnet}) {
		t.Fatalf("after the tailnet path dropped 3 times in the hour: %v", got)
	}
	// Trouble within a minute of the last is one trouble.
	m.noteAddrTrouble("out:d1", relay)
	m.noteAddrTrouble("out:d1", relay)
	if n := len(m.state.AddrTrouble["out:d1"][relay]); n != 1 {
		t.Fatalf("relay trouble = %d entries, want 1", n)
	}
	m.state.AddrTrouble = nil
	troubleAt(m, "out:d1", tailnet, 2*time.Hour, 90*time.Minute)
	if got := m.dialOrder("out:d1", urls); !slices.Equal(got, urls) {
		t.Fatalf("trouble over an hour old still counts: %v", got)
	}
}

// 12-11 22:00: the daemon restarted (a reload) and forgot which path had been
// dropping, so it dialed mini-2 over the lossy tailnet again rather than the
// relay that held. What it knew is kept across the restart.
func TestAddressTroubleOutlivesARestart(t *testing.T) {
	m := addressManager(t)
	tailnet, relay := "http://100.105.37.16:9876", "https://brave-otter-1234.m.mewla.ai"
	troubleAt(m, "out:d1", tailnet, 20*time.Minute, 8*time.Minute, 2*time.Minute)
	again, err := NewManager(Options{Auth: m.opts.Auth, StateDir: m.opts.StateDir})
	if err != nil {
		t.Fatal(err)
	}
	if got := again.dialOrder("out:d1", []string{tailnet, relay}); !slices.Equal(got, []string{relay, tailnet}) {
		t.Fatalf("after a restart: %v, want the relay first", got)
	}
}

// The person (or a proof that must ride one path) names the address to dial
// first; it goes first whatever the trouble, an unknown one is refused, and
// -clear goes back to choosing by trouble.
func TestAChosenAddressIsDialedFirst(t *testing.T) {
	m := addressManager(t)
	tailnet, relay := "http://100.105.37.16:9876", "https://brave-otter-1234.m.mewla.ai"
	m.state.Peers[0].URLs = []string{tailnet, relay}
	troubleAt(m, "out:d1", relay, 30*time.Minute, 10*time.Minute)
	if _, err := m.prefer(Request{Computer: "mini", URLs: []string{"https://other.example"}}); err == nil {
		t.Fatal("an address the computer does not have was chosen")
	}
	if _, err := m.prefer(Request{Computer: "mini", URLs: []string{relay + "/"}}); err != nil {
		t.Fatal(err)
	}
	if got := m.dialOrder("out:d1", []string{tailnet, relay}); !slices.Equal(got, []string{relay, tailnet}) {
		t.Fatalf("chosen relay: %v", got)
	}
	if saved, _ := loadState(m.dir); saved.Peers[0].Prefer != relay {
		t.Fatalf("saved prefer = %q", saved.Peers[0].Prefer)
	}
	if _, err := m.prefer(Request{Computer: "mini", Deny: true}); err != nil {
		t.Fatal(err)
	}
	if got := m.dialOrder("out:d1", []string{tailnet, relay}); !slices.Equal(got, []string{tailnet, relay}) {
		t.Fatalf("cleared: %v", got)
	}
}

// An address left because it was bad is not gone back to for hours: not by a
// restart, not when the better one drops now and then, not by a look at the
// others. It is still dialed when nothing else answers.
func TestABadAddressIsRememberedForHoursAndThroughARestart(t *testing.T) {
	m := addressManager(t)
	const key, tailnet, relay = "out:d1", "http://100.105.37.16:9876", "https://brave-otter-1234.m.mewla.ai"
	urls := []string{tailnet, relay}
	m.state.Peers[0].URLs = urls
	m.noteMove(key, tailnet, relay, true)
	for range 3 { // the better one drops; its place is forgotten
		troubleAt(m, key, relay, 0)
	}
	state, err := loadState(m.dir)
	if err != nil {
		t.Fatal(err)
	}
	m.state = state
	troubleAt(m, key, relay, 0)
	want := []string{relay, tailnet}
	for _, using := range []string{"", relay, tailnet} {
		m.state.Using = map[string]string{key: using}
		if got := m.dialOrder(key, urls); !slices.Equal(got, want) {
			t.Fatalf("in use %q: order = %v", using, got)
		}
	}
	if got := m.withoutBad(key, relay, urls); !slices.Equal(got, []string{relay}) {
		t.Fatalf("measured at leisure: %v", got)
	}
	wait := func(want time.Duration) {
		t.Helper()
		b := m.state.BadPaths[key][tailnet]
		if got := time.Until(b.Next); (got - want).Abs() > time.Minute {
			t.Fatalf("left alone for %v, want %v", got, want)
		}
	}
	wait(2 * time.Hour)
	// Two hours on it may be measured; no better, it waits as long again.
	m.state.BadPaths[key][tailnet].Next = time.Now().Add(-time.Second)
	if got := m.withoutBad(key, relay, urls); len(got) != 2 {
		t.Fatalf("measured at leisure: %v", got)
	}
	m.stillBad(key, map[string]time.Duration{tailnet: time.Second, relay: time.Second})
	wait(2 * time.Hour)
	// It got well, was moved to, and proved bad again, and again.
	for _, d := range []time.Duration{4 * time.Hour, 8 * time.Hour, 8 * time.Hour} {
		m.noteMove(key, relay, tailnet, false)
		if m.badLocked(key, tailnet, time.Now()) {
			t.Fatal("the address moved to counts as bad")
		}
		m.noteMove(key, tailnet, relay, true)
		wait(d)
	}
	// A week without that, and it is like any other.
	m.state.BadPaths[key][tailnet].Left = time.Now().Add(-8 * 24 * time.Hour)
	m.noteMove(key, relay, tailnet, false)
	if len(m.state.BadPaths[key]) != 0 {
		t.Fatalf("still remembered: %+v", m.state.BadPaths[key][tailnet])
	}
}
