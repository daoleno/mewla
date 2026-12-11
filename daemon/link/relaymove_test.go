package link_test

import (
	"context"
	"crypto/x509"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/auth"
	"github.com/daoleno/mewla/daemon/link"
)

type relayPair struct {
	connector *link.Connector
	config    link.ConnectorConfig
	identity  *link.TransportIdentity
	cancel    context.CancelFunc
	done      chan error

	mu       sync.Mutex
	reported []string
}

func (pair *relayPair) reports() []string {
	pair.mu.Lock()
	defer pair.mu.Unlock()
	return append([]string(nil), pair.reported...)
}

// startTwoRelayConnector runs a connector offered the relays near and far.
func startTwoRelayConnector(t *testing.T, near, far relayFixture, roots *x509.CertPool, serverName string) *relayPair {
	t.Helper()
	stateDir := t.TempDir()
	authManager, err := auth.NewManager(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	identity, err := link.LoadOrCreateTransportIdentity(stateDir, []string{"near.link.test", "far.link.test"})
	if err != nil {
		t.Fatal(err)
	}
	pair := &relayPair{identity: identity, done: make(chan error, 1)}
	pair.config = link.ConnectorConfig{
		ConnectorToken: testConnectorToken,
		ReconnectMax:   time.Second,
		// Under the relay fixture's 5 s idle timeout.
		KeepAliveInterval: time.Second,
		ControlTimeout:    time.Second,
		ReprobeInterval:   300 * time.Millisecond,
		ReprobeSettle:     400 * time.Millisecond,
		MoveDrain:         1500 * time.Millisecond,
		Candidates: []link.RelayCandidate{
			{Name: "near", ControlAddress: near.controlAddress, ControlServerName: serverName, ControlRootCAs: roots, ClientDomain: "near.link.test", ClientPort: near.clientPort},
			{Name: "far", ControlAddress: far.controlAddress, ControlServerName: serverName, ControlRootCAs: roots, ClientDomain: "far.link.test", ClientPort: far.clientPort},
		},
		StateObserver: func(state link.ConnectorState) {
			if state.Phase == "connected" {
				pair.mu.Lock()
				pair.reported = append(pair.reported, state.Relay)
				pair.mu.Unlock()
			}
		},
	}
	pair.connector, err = link.NewConnector(pair.config, authManager, identity, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("ok"))
	}))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	pair.cancel = cancel
	go func() { pair.done <- pair.connector.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		select {
		case <-pair.done:
		case <-time.After(3 * time.Second):
			t.Error("connector did not stop")
		}
	})
	return pair
}

func onRelay(pair *relayPair, name string, fixture relayFixture) func() bool {
	return func() bool {
		state := pair.connector.State()
		return state.Phase == "connected" && state.Relay == name && fixture.server.Snapshot().ActiveRoutes == 1
	}
}

// 12-11 23:52: the Hong Kong relay restarted, a computer in Hong Kong fell
// back to Quebec and never came back, its link stalling across the Pacific.
// A computer that fell back looks at the nearer relay again, moves once it
// has answered healthy for the settle time, reports it, and keeps serving on
// the relay it left until the drain ends.
func TestAComputerReturnsToTheNearerRelayAfterItRestarts(t *testing.T) {
	_, counts, cleanup := link.SetRelayDelays(map[string]time.Duration{"far": 200 * time.Millisecond})
	defer cleanup()
	relayTLS, roots, serverName := relayTLSFixture(t)
	near := startRelayFixture(t, relayTLS, "", "")
	far := startRelayFixture(t, relayTLS, "", "")
	pair := startTwoRelayConnector(t, near, far, roots, serverName)
	waitFor(t, 4*time.Second, onRelay(pair, "near", near))

	near.stop()
	waitFor(t, 6*time.Second, onRelay(pair, "far", far))
	restartedAt := time.Now()
	restarted := startRelayFixture(t, relayTLS, near.clientAddress, near.controlAddress)
	defer restarted.stop()
	waitFor(t, 6*time.Second, onRelay(pair, "near", restarted))
	if moved := time.Since(restartedAt); moved < pair.config.ReprobeSettle {
		t.Fatalf("moved %v after the near relay came back, before it was healthy for %v", moved, pair.config.ReprobeSettle)
	}
	if got := pair.reports(); len(got) != 3 || got[0] != "near" || got[1] != "far" || got[2] != "near" {
		t.Fatalf("relays reported: %v, want near, far, near", got)
	}

	// The relay left still serves a client that holds its address, until the
	// drain ends.
	if far.server.Snapshot().ActiveRoutes != 1 {
		t.Fatal("the relay left dropped the route at once")
	}
	farHost := link.StableHost(pair.config, pair.identity, pair.config.Candidates[0])
	for _, candidate := range pair.config.Candidates {
		if candidate.Name == "far" {
			farHost = link.StableHost(pair.config, pair.identity, candidate)
		}
	}
	if response, body := requestThroughLink(t, far.clientAddress, farHost, pair.identity.SPKISHA256); response.StatusCode != http.StatusOK || body != "ok" {
		t.Fatalf("through the relay left, during the drain: %d %q", response.StatusCode, body)
	}
	waitFor(t, 4*time.Second, func() bool { return far.server.Snapshot().ActiveRoutes == 0 })
	if state := pair.connector.State(); state.Relay != "near" {
		t.Fatalf("after the drain the computer is on %q (%+v), reports %v", state.Relay, state, pair.reports())
	}

	// Every relay is known now: no more looking.
	looked := counts("near") + counts("far")
	time.Sleep(4 * pair.config.ReprobeInterval)
	if again := counts("near") + counts("far"); again != looked {
		t.Fatalf("still registering with relays after the move: %d more", again-looked)
	}
}

// Two relays about as near: after a fallback the computer stays where it is
// once the other answers healthy, rather than trading places, and stops
// looking.
func TestAComputerDoesNotTradeRelaysThatAreAboutAsNear(t *testing.T) {
	_, counts, cleanup := link.SetRelayDelays(map[string]time.Duration{"far": 10 * time.Millisecond})
	defer cleanup()
	relayTLS, roots, serverName := relayTLSFixture(t)
	near := startRelayFixture(t, relayTLS, "", "")
	far := startRelayFixture(t, relayTLS, "", "")
	pair := startTwoRelayConnector(t, near, far, roots, serverName)
	waitFor(t, 4*time.Second, onRelay(pair, "near", near))

	near.stop()
	waitFor(t, 6*time.Second, onRelay(pair, "far", far))
	before := counts("near")
	restarted := startRelayFixture(t, relayTLS, near.clientAddress, near.controlAddress)
	defer restarted.stop()
	waitFor(t, 4*time.Second, func() bool { return counts("near") > before })
	time.Sleep(10 * pair.config.ReprobeInterval)
	if state := pair.connector.State(); state.Relay != "far" || restarted.server.Snapshot().ActiveRoutes != 0 {
		t.Fatalf("moved to a relay about as near: on %q, near routes %d", state.Relay, restarted.server.Snapshot().ActiveRoutes)
	}
	if got := pair.reports(); len(got) != 2 {
		t.Fatalf("relays reported: %v, want near, far", got)
	}
	if looks := counts("near") - before; looks != 1 {
		t.Fatalf("looked at the near relay %d times after it answered healthy and not nearer", looks)
	}
}
