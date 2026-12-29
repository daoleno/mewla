package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/addressbook"
	"github.com/daoleno/mewla/daemon/auth"
	"github.com/daoleno/mewla/daemon/brain"
	"github.com/daoleno/mewla/daemon/control"
	"github.com/daoleno/mewla/daemon/link"
	"github.com/daoleno/mewla/daemon/remote"
)

func TestBuildConnectLinkIncludesDaemonIdentity(t *testing.T) {
	manager, err := auth.NewManager(t.TempDir())
	if err != nil {
		t.Fatalf("NewManager returned error: %v", err)
	}

	pairing := auth.PairingToken{
		Value:     "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
		ExpiresAt: time.Date(2026, 4, 5, 8, 0, 0, 0, time.UTC),
	}

	rawLink := buildConnectLinkWithPublicKey(
		"wss://mewla.example.com/ws",
		manager.PublicKeyHex(),
		pairing,
	)
	parsed, err := url.Parse(rawLink)
	if err != nil {
		t.Fatalf("Parse returned error: %v", err)
	}

	if parsed.Scheme != "mewla" {
		t.Fatalf("unexpected scheme: %s", parsed.Scheme)
	}
	payloadValue := parsed.Query().Get(connectParamPayload)
	if payloadValue == "" {
		t.Fatal("expected compact payload query param")
	}

	payload, err := base64.RawURLEncoding.DecodeString(payloadValue)
	if err != nil {
		t.Fatalf("DecodeString returned error: %v", err)
	}
	if len(payload) != 1+2+len("wss://mewla.example.com")+connectPublicKeyBytes+connectTokenBytes {
		t.Fatalf("unexpected payload size: %d", len(payload))
	}
	if payload[0] != connectPayloadVersion {
		t.Fatalf("unexpected payload version: %d", payload[0])
	}

	urlLength := int(binary.BigEndian.Uint16(payload[1:3]))
	offset := 3
	gotURL := string(payload[offset : offset+urlLength])
	offset += urlLength
	gotPublicKey := hex.EncodeToString(payload[offset : offset+connectPublicKeyBytes])
	offset += connectPublicKeyBytes
	gotToken := hex.EncodeToString(payload[offset : offset+connectTokenBytes])

	if gotURL != "wss://mewla.example.com" {
		t.Fatalf("unexpected url: %s (the app adds /ws back)", gotURL)
	}
	if gotPublicKey != manager.PublicKeyHex() {
		t.Fatalf("unexpected daemon public key: %s", gotPublicKey)
	}
	if gotToken != pairing.Value {
		t.Fatalf("unexpected enrollment token: %s", gotToken)
	}
}

func TestBuildConnectionOffersUsesEndpoint(t *testing.T) {
	manager, err := auth.NewManager(t.TempDir())
	if err != nil {
		t.Fatalf("NewManager returned error: %v", err)
	}

	pairing := auth.PairingToken{
		Value:     "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
		ExpiresAt: time.Date(2026, 4, 5, 8, 0, 0, 0, time.UTC),
	}

	offers, err := buildConnectionOffersWithPublicKey(
		"https://mewla.example.com/gateway",
		manager.PublicKeyHex(),
		pairing,
	)
	if err != nil {
		t.Fatalf("buildConnectionOffers returned error: %v", err)
	}
	if len(offers) != 1 {
		t.Fatalf("expected one offer, got %d", len(offers))
	}
	if offers[0].URL != "wss://mewla.example.com/gateway" {
		t.Fatalf("unexpected offer URL: %s", offers[0].URL)
	}

	parsed, err := url.Parse(offers[0].ConnectLink)
	if err != nil {
		t.Fatalf("Parse returned error: %v", err)
	}
	if got := parsed.Query().Get(connectParamPayload); got == "" {
		t.Fatal("expected compact payload query param")
	}
}

func testEntries(urls ...string) []addressbook.Entry {
	entries := make([]addressbook.Entry, 0, len(urls))
	seen := time.Date(2026, 10, 11, 6, 0, 0, 0, time.UTC)
	for index, raw := range urls {
		entries = append(entries, addressbook.Entry{URL: raw, Source: addressbook.SourceDiscovered, LastSeenAt: seen.Add(time.Duration(index) * time.Minute)})
	}
	return entries
}

func TestPrintStartupInfoForLoopbackWithoutPhoneAddress(t *testing.T) {
	var output bytes.Buffer
	printStartupInfo(&output, "127.0.0.1:9876", "/tmp/mewla-state", "/tmp/mewla-state", false, testEntries("http://127.0.0.1:9876"), false)

	rendered := output.String()
	for _, want := range []string{
		"Data        /tmp/mewla-state\n",
		"listening on 127.0.0.1:9876 (this computer only)",
		"Browser     mewla web -state-dir /tmp/mewla-state\n",
		"restart with mewla --lan, or add an HTTPS address (mewla address add)",
	} {
		if !strings.Contains(rendered, want) {
			t.Fatalf("startup info missing %q: %q", want, rendered)
		}
	}
	for _, unwanted := range []string{"Daemon ID", "Auth:", "your-mewla-host", "No Wi-Fi/LAN"} {
		if strings.Contains(rendered, unwanted) {
			t.Fatalf("startup info contains %q: %q", unwanted, rendered)
		}
	}
}

func TestPrintStartupInfoForLoopbackBehindHTTPS(t *testing.T) {
	var output bytes.Buffer
	printStartupInfo(&output, "127.0.0.1:9876", "", "", false, testEntries("http://127.0.0.1:9876", "https://mewla.example.com"), false)
	rendered := output.String()
	if !strings.Contains(rendered, "HTTPS       https://mewla.example.com") ||
		!strings.Contains(rendered, "Pair        mewla pair\n") ||
		strings.Contains(rendered, "restart with mewla --lan") {
		t.Fatalf("tunnel startup = %q", rendered)
	}
}

func TestPrintStartupInfoWithLink(t *testing.T) {
	var output bytes.Buffer
	printStartupInfo(&output, "127.0.0.1:9876", "/tmp/mewla-state", "/tmp/mewla-state", true, testEntries("http://127.0.0.1:9876"), false)
	rendered := output.String()
	for _, expected := range []string{
		"Mewla Relay connecting outbound",
		"Pair        mewla pair -state-dir /tmp/mewla-state",
	} {
		if !strings.Contains(rendered, expected) {
			t.Fatalf("Link startup missing %q: %q", expected, rendered)
		}
	}
}

func TestPrintStartupInfoForLANListsAddressesAndOnePairCommand(t *testing.T) {
	var output bytes.Buffer
	printStartupInfo(&output, "0.0.0.0:9876", "", "", false, testEntries(
		"http://127.0.0.1:9876",
		"http://192.168.1.42:9876",
		"http://100.101.102.103:9876",
		"https://zen.example.com",
	), false)

	rendered := output.String()
	for _, want := range []string{
		"listening on all networks, port 9876",
		"Wi-Fi/LAN   http://192.168.1.42:9876",
		"Tailscale   http://100.101.102.103:9876",
		"HTTPS       https://zen.example.com",
		"Pair        mewla pair\n",
	} {
		if !strings.Contains(rendered, want) {
			t.Fatalf("startup info missing %q: %q", want, rendered)
		}
	}
	if strings.Contains(rendered, "127.0.0.1") {
		t.Fatalf("startup offered loopback to phones: %q", rendered)
	}
	if strings.Count(rendered, "mewla pair") != 1 {
		t.Fatalf("startup should offer one pairing command: %q", rendered)
	}
}

func TestStartupWithoutPrivateAddressIsActionable(t *testing.T) {
	var output bytes.Buffer
	printStartupInfo(&output, "[::]:9876", "", "", false, nil, false)
	if !strings.Contains(output.String(), "No Wi-Fi/LAN or Tailscale address found") ||
		!strings.Contains(output.String(), "add an HTTPS address") {
		t.Fatalf("invalid no-address startup: %q", output.String())
	}
}

func TestStartupAddressesMatchTheListenSocket(t *testing.T) {
	detected := []privateNetworkAddress{
		{label: "Same Wi-Fi/LAN", ip: net.ParseIP("192.168.1.42").To4()},
		{label: "Tailscale", ip: net.ParseIP("100.101.102.103").To4()},
	}
	cases := map[string][]string{
		"127.0.0.1:9876":    {"http://127.0.0.1:9876"},
		"0.0.0.0:9988":      {"http://127.0.0.1:9988", "http://192.168.1.42:9988", "http://100.101.102.103:9988"},
		"192.168.1.42:9876": {"http://192.168.1.42:9876"},
	}
	for listen, want := range cases {
		if got := startupAddresses(listen, detected); strings.Join(got, " ") != strings.Join(want, " ") {
			t.Fatalf("startupAddresses(%s) = %v, want %v", listen, got, want)
		}
	}
}

func TestPairingNeverPutsLoopbackInThePhoneQR(t *testing.T) {
	publicKey := strings.Repeat("ab", 32)
	token := auth.PairingToken{Value: strings.Repeat("cd", 32), ExpiresAt: time.Now().Add(time.Minute)}
	links, err := buildPairingLinks(testEntries(
		"http://127.0.0.1:9876",
		"http://192.168.1.42:9876",
		"http://100.101.102.103:9876",
	), "", publicKey, "", token)
	if err != nil {
		t.Fatal(err)
	}
	if links.phoneAddress != "http://100.101.102.103:9876" {
		t.Fatalf("phone address = %q, want Tailscale over LAN", links.phoneAddress)
	}
	if !strings.HasPrefix(links.localBrowser, "http://127.0.0.1:9876/#pair=") || len(links.httpsBrowser) != 0 {
		t.Fatalf("browser links = %q %v", links.localBrowser, links.httpsBrowser)
	}

	entries := testEntries("http://127.0.0.1:9876", "https://old.example.com", "http://192.168.1.42:9876", "https://new.example.com")
	links, err = buildPairingLinks(entries, "", publicKey, "", token)
	if err != nil {
		t.Fatal(err)
	}
	if links.phoneAddress != "https://new.example.com" || len(links.httpsBrowser) != 2 {
		t.Fatalf("phone address = %q browsers = %v", links.phoneAddress, links.httpsBrowser)
	}

	links, err = buildPairingLinks(testEntries("http://127.0.0.1:9876"), "", publicKey, "", token)
	if err != nil {
		t.Fatal(err)
	}
	if links.phoneLink != "" || links.localBrowser == "" {
		t.Fatalf("loopback-only links = %#v", links)
	}
	var output bytes.Buffer
	printPairingDetails(&output, "Pair a new phone or browser.", links)
	if !strings.Contains(output.String(), "Phones can't reach this computer yet") || strings.Contains(output.String(), "█") {
		t.Fatalf("loopback-only pairing = %q", output.String())
	}
}

// A code for an address this computer listens on itself names its transport key, so the phone encrypts from pairing on;
// one for a proxy's address, an HTTPS one or this computer's own browser does not.
func TestPairingLinksToOwnAddressesNameTheTransportKey(t *testing.T) {
	publicKey, pin := strings.Repeat("ab", 32), strings.Repeat("ef", 32)
	token := auth.PairingToken{Value: strings.Repeat("cd", 32), ExpiresAt: time.Now().Add(time.Minute)}
	want := "&s=" + base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{0xef}, 32))
	own := testEntries("http://127.0.0.1:9876", "http://192.168.1.42:9876")
	proxied := append(testEntries("http://192.168.1.42:9876"), addressbook.Entry{URL: "http://192.168.1.50:8080", Source: addressbook.SourceManual})
	for name, tc := range map[string]struct {
		entries []addressbook.Entry
		address string
		pinned  bool
	}{
		"the best address":           {own, "", true},
		"an own address, asked for":  {own, "http://192.168.1.42:9876/", true},
		"a proxy the person added":   {proxied, "http://192.168.1.50:8080", false},
		"an address not in the book": {own, "http://192.168.1.77:9876", false},
		"https":                      {own, "https://tunnel.example.com", false},
		"this computer itself":       {own, "http://127.0.0.1:9876", false},
	} {
		links, err := buildPairingLinks(tc.entries, tc.address, publicKey, pin, token)
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.HasSuffix(links.phoneLink, want); got != tc.pinned || !strings.HasPrefix(links.phoneLink, "mewla://settings?p=") {
			t.Errorf("%s: phone link %q, pinned %v, want %v", name, links.phoneLink, got, tc.pinned)
		}
		if !strings.HasSuffix(links.wifiLink, want) {
			t.Errorf("%s: wifi link %q names no key", name, links.wifiLink)
		}
		if strings.Contains(links.localLink, "&s=") {
			t.Errorf("%s: this computer's own link names a key", name)
		}
	}
}

func TestPairingHonoursAnExplicitAddress(t *testing.T) {
	links, err := buildPairingLinks(testEntries("http://192.168.1.42:9876"), "https://tunnel.example.com", strings.Repeat("ab", 32), strings.Repeat("ef", 32), auth.PairingToken{
		Value:     strings.Repeat("cd", 32),
		ExpiresAt: time.Now().Add(time.Minute),
	})
	if err != nil {
		t.Fatal(err)
	}
	if links.phoneAddress != "https://tunnel.example.com" || !strings.HasPrefix(links.phoneLink, "mewla://settings?p=") {
		t.Fatalf("links = %#v", links)
	}
}

func TestBuildWebPairingURLCarriesTheConnectLinkInTheFragment(t *testing.T) {
	webURL, err := buildWebPairingURL("http://127.0.0.1:9876", strings.Repeat("ab", 32), auth.PairingToken{
		Value:     strings.Repeat("cd", 32),
		ExpiresAt: time.Now().Add(time.Minute),
	})
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := url.Parse(webURL)
	if err != nil {
		t.Fatal(err)
	}
	if parsed.Scheme != "http" || parsed.Host != "127.0.0.1:9876" || parsed.Path != "/" || parsed.RawQuery != "" {
		t.Fatalf("web URL = %q", webURL)
	}
	fragment, err := url.ParseQuery(parsed.Fragment)
	if err != nil {
		t.Fatal(err)
	}
	if link := fragment.Get("pair"); !strings.HasPrefix(link, "mewla://settings?p=") {
		t.Fatalf("pair link = %q", link)
	}
}

func TestPrintPairing(t *testing.T) {
	var output bytes.Buffer
	printPairingDetails(&output, "Pair a new phone or browser.", pairingLinks{
		expiresAt:    time.Now().Add(time.Minute),
		phoneAddress: "https://mewla.example.com",
		phoneLink:    "mewla://settings?p=compact-payload",
		localBrowser: "http://127.0.0.1:9876/#pair=x",
		httpsBrowser: []string{"https://mewla.example.com/#pair=x"},
	})

	rendered := output.String()
	for _, want := range []string{
		"Phone — in Mewla, tap the cat, then Pair a computer, and scan:",
		"or paste:  mewla://settings?p=compact-payload",
		"Address:   https://mewla.example.com",
		"Browser on this computer:  http://127.0.0.1:9876/#pair=x",
		"Browser anywhere:          https://mewla.example.com/#pair=x",
		"mewla devices revoke -id DEVICE_ID",
	} {
		if !strings.Contains(rendered, want) {
			t.Fatalf("pairing output missing %q: %q", want, rendered)
		}
	}
}

func TestPairConfigUsesOnePositionalEndpoint(t *testing.T) {
	cfg, err := parsePairConfig([]string{
		"-state-dir", "/tmp/mewla-state",
		"https://mewla.example.com",
	}, io.Discard)
	if err != nil {
		t.Fatalf("parsePairConfig returned error: %v", err)
	}
	if cfg.endpoint != "https://mewla.example.com" {
		t.Fatalf("endpoint = %q", cfg.endpoint)
	}
	if cfg.stateDir != "/tmp/mewla-state" {
		t.Fatalf("stateDir = %q", cfg.stateDir)
	}
}

func TestPairConfigAllowsNoEndpointOnlyForConfiguredLinkPath(t *testing.T) {
	cfg, err := parsePairConfig([]string{
		"-state-dir", "/tmp/mewla-state",
		"-link-config", "/tmp/relay-config.json",
	}, io.Discard)
	if err != nil {
		t.Fatalf("parsePairConfig returned error: %v", err)
	}
	if cfg.endpoint != "" || cfg.linkConfigPath != "/tmp/relay-config.json" {
		t.Fatalf("unexpected no-endpoint config: %#v", cfg)
	}
}

func TestPairCommandWithoutAnyAddressFailsHonestly(t *testing.T) {
	stateDir := t.TempDir()
	var output bytes.Buffer
	err := runPairCommand([]string{"-state-dir", stateDir}, &output)
	if err == nil || !strings.Contains(err.Error(), "this computer has no address yet") {
		t.Fatalf("unexpected no-address pair error: %v", err)
	}
	if strings.Contains(output.String(), "mewla://") {
		t.Fatalf("no-address command printed an unusable pairing link: %q", output.String())
	}
}

func TestUnknownCommandIsNotStartedAsTheDaemon(t *testing.T) {
	for _, removed := range []string{"frobnicate", "open", "webui"} {
		err := run([]string{removed}, io.Discard)
		if err == nil || !strings.Contains(err.Error(), "unknown command") || !strings.Contains(err.Error(), "mewla --help") {
			t.Fatalf("run(%s) = %v", removed, err)
		}
	}
}

func TestRemovedWebOriginFlagIsRejected(t *testing.T) {
	if _, err := parseDaemonConfig([]string{"-web-origin", "https://mewla.example.com"}, io.Discard); err == nil {
		t.Fatal("daemon accepted removed -web-origin flag")
	}
}

func TestOptionalLinkConfigIsInertUntilExplicitlyConfigured(t *testing.T) {
	stateDir := t.TempDir()
	config, path, enabled, err := loadOptionalLinkConfig(stateDir, "")
	if err != nil {
		t.Fatalf("absent default Link config returned error: %v", err)
	}
	if enabled || path != filepath.Join(stateDir, link.DefaultConfigFilename) {
		t.Fatalf(
			"absent default Link config = enabled %t path %q config %#v",
			enabled,
			path,
			config,
		)
	}
	if _, err := os.Stat(filepath.Join(stateDir, "link-identity.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("default config check created Link identity state: %v", err)
	}

	explicitPath := filepath.Join(stateDir, "operator-link.json")
	if _, _, _, err := loadOptionalLinkConfig(stateDir, explicitPath); err == nil {
		t.Fatal("explicit missing Link config was silently ignored")
	}
}

func TestRemovedAdvertiseURLFlagsAreRejected(t *testing.T) {
	if _, err := parseDaemonConfig([]string{"-advertise-url", "https://mewla.example.com"}, io.Discard); err == nil {
		t.Fatal("daemon accepted removed -advertise-url flag")
	}
	if _, err := parsePairConfig([]string{"-url", "https://mewla.example.com"}, io.Discard); err == nil {
		t.Fatal("pair accepted removed -url flag")
	}
}

func TestDaemonConfigLANModeAndAddrConflict(t *testing.T) {
	cfg, err := parseDaemonConfig([]string{"--lan"}, io.Discard)
	if err != nil {
		t.Fatalf("parseDaemonConfig(--lan): %v", err)
	}
	if cfg.addr != "0.0.0.0:9876" || !cfg.lan {
		t.Fatalf("LAN config = %#v", cfg)
	}

	defaultCfg, err := parseDaemonConfig(nil, io.Discard)
	if err != nil {
		t.Fatalf("parseDaemonConfig(default): %v", err)
	}
	if defaultCfg.addr != "127.0.0.1:9876" || defaultCfg.lan {
		t.Fatalf("default config = %#v", defaultCfg)
	}

	if _, err := parseDaemonConfig([]string{"--lan", "-addr", "192.168.1.42:9876"}, io.Discard); err == nil || !strings.Contains(err.Error(), "cannot be used together") {
		t.Fatalf("expected explicit --lan/-addr conflict, got %v", err)
	}
	if _, err := parseDaemonConfig([]string{"-addr", "192.168.1.42:9876", "--lan"}, io.Discard); err == nil || !strings.Contains(err.Error(), "cannot be used together") {
		t.Fatalf("expected order-independent --lan/-addr conflict, got %v", err)
	}
}

// A loopback daemon also listens on this computer's private addresses (Wi-Fi,
// LAN, Tailscale) over TLS; -loopback-only keeps it on this computer, and is
// refused where it cannot be true.
func TestLoopbackOnlyOpensNoPrivateListener(t *testing.T) {
	for _, tc := range []struct {
		args     []string
		port     int
		listens  bool
		rejected string
	}{
		{args: nil, port: 9876, listens: true},
		{args: []string{"-addr", "127.0.0.1:9961"}, port: 9961, listens: true},
		{args: []string{"-addr", "127.0.0.1:9961", "-loopback-only"}},
		{args: []string{"-loopback-only", "-addr", "localhost:9961"}},
		{args: []string{"--lan"}},
		{args: []string{"-addr", "192.168.1.42:9876"}},
		{args: []string{"--lan", "-loopback-only"}, rejected: "cannot be used together"},
		{args: []string{"-addr", "192.168.1.42:9876", "-loopback-only"}, rejected: "needs a loopback -addr"},
	} {
		cfg, err := parseDaemonConfig(tc.args, io.Discard)
		if tc.rejected != "" {
			if err == nil || !strings.Contains(err.Error(), tc.rejected) {
				t.Fatalf("%q: err = %v, want %q", tc.args, err, tc.rejected)
			}
			continue
		}
		if err != nil {
			t.Fatalf("%q: %v", tc.args, err)
		}
		if port, listens := privateListenerPort(cfg); listens != tc.listens || port != tc.port {
			t.Fatalf("%q: private listeners on %d = %v, want %d = %v", tc.args, port, listens, tc.port, tc.listens)
		}
	}
}

func TestStartupPairingAddressesNeverReturnsWildcard(t *testing.T) {
	detected := []privateNetworkAddress{{label: "Same Wi-Fi/LAN", ip: net.ParseIP("10.0.0.7")}}
	got := startupPairingAddresses("0.0.0.0", detected)
	if len(got) != 1 || !got[0].ip.Equal(net.ParseIP("10.0.0.7")) {
		t.Fatalf("startupPairingAddresses = %#v", got)
	}
	if got := startupPairingAddresses("192.168.2.9", nil); len(got) != 1 || got[0].ip.String() != "192.168.2.9" {
		t.Fatalf("specific private address = %#v", got)
	}
}

func TestPrivateNetworkAddressDetectionSkipsContainerInterfaces(t *testing.T) {
	for _, name := range []string{"docker0", "br-deadbeef", "veth123", "virbr0", "cni0", "podman0", "kube-bridge"} {
		if !shouldSkipPrivateNetworkInterface(name) {
			t.Fatalf("expected %q to be skipped", name)
		}
	}
	for _, name := range []string{"en0", "eth0", "wlan0", "tailscale0"} {
		if shouldSkipPrivateNetworkInterface(name) {
			t.Fatalf("expected %q to remain eligible", name)
		}
	}
}

func TestTopLevelHelpIncludesWorkerAndBrainCommands(t *testing.T) {
	var output bytes.Buffer
	_, err := parseDaemonConfig([]string{"--help"}, &output)
	if !errors.Is(err, flag.ErrHelp) {
		t.Fatalf("parseDaemonConfig error = %v, want ErrHelp", err)
	}
	rendered := output.String()
	for _, want := range []string{
		"worker       List, spawn, inspect, message, progress, and close Mewla Workers",
		"brain        Inspect Brain workspace and host executor configuration",
		"pair      Show a one-time QR code and links to pair a new phone or browser",
		"address   List, add or remove the addresses phones and browsers use",
		"-addr host:port       listen on host:port",
	} {
		if !strings.Contains(rendered, want) {
			t.Fatalf("top-level help missing %q:\n%s", want, rendered)
		}
	}
}

func TestWorkerAndBrainHelpAreDiscoverable(t *testing.T) {
	var workerOutput bytes.Buffer
	if err := runWorkerCommand([]string{"--help"}, &workerOutput); !errors.Is(err, flag.ErrHelp) {
		t.Fatalf("runWorkerCommand error = %v, want ErrHelp", err)
	}
	workerHelp := workerOutput.String()
	for _, want := range []string{
		"Usage: mewla worker <list|spawn|send|answer|approvals|approve|capture|status|receipt|progress|release|close> [flags]",
		"mewla worker spawn -new-thing \"Docs ready for v2\" -name \"Review docs\" -executor codex -reasoning high",
		"mewla worker capture -id",
		"mewla worker status -id",
		"mewla worker progress --status running",
		"mewla worker close -id",
	} {
		if !strings.Contains(workerHelp, want) {
			t.Fatalf("agent help missing %q:\n%s", want, workerHelp)
		}
	}

	var progressOutput bytes.Buffer
	if err := runWorkerCommand([]string{"progress", "--help"}, &progressOutput); !errors.Is(err, flag.ErrHelp) {
		t.Fatalf("runWorkerCommand progress help error = %v, want ErrHelp", err)
	}
	progressHelp := progressOutput.String()
	for _, want := range []string{
		"Usage: mewla worker progress --status running --phase working --attention none",
		"-id",
		"-lease",
		"-status",
		"-task-class",
		"-event-kind",
		"-details-json",
	} {
		if !strings.Contains(progressHelp, want) {
			t.Fatalf("progress help missing %q:\n%s", want, progressHelp)
		}
	}

	var brainOutput bytes.Buffer
	if err := runBrainCommand([]string{"--help"}, &brainOutput); !errors.Is(err, flag.ErrHelp) {
		t.Fatalf("runBrainCommand error = %v, want ErrHelp", err)
	}
	brainHelp := brainOutput.String()
	for _, want := range []string{
		"Usage: mewla brain <workspace|context|playbooks|gc|work|thing|executors|use|live-text> [flags]",
		"mewla brain thing list",
		"Reconcile product-owned Brain workspace blocks while preserving user content",
		"mewla brain workspace --json",
		"mewla brain context --json",
		"mewla brain playbooks --json",
		"mewla brain gc --json",
		"mewla brain executors --json",
	} {
		if !strings.Contains(brainHelp, want) {
			t.Fatalf("brain help missing %q:\n%s", want, brainHelp)
		}
	}
}

type captureCLIControlHandler struct {
	requests chan control.Request
}

func (h *captureCLIControlHandler) HandleControlRequest(req control.Request) control.Response {
	h.requests <- req
	response := control.Response{OK: true}
	if req.Type == "device_revoke" {
		durable := true
		response.PersistenceOutcome = control.PersistenceApplied
		response.PersistenceDurable = &durable
	}
	return response
}

func TestWorkerProgressCommandUsesWorkerIDFallback(t *testing.T) {
	req := runProgressCLIAndCaptureRequest(t,
		"mewla-worker-env:@1",
		[]string{
			"--turn-id", "turn:cli-current",
			"--status", "running",
			"--phase", "working",
			"--attention", "none",
			"--summary", "Reading files",
			"--task-class", "exploration",
			"--event-kind", "progress",
			"--details-json", `{"files":3}`,
			"--lease", "300",
			"--json=false",
		},
	)

	if req.Type != "worker_progress" || req.WorkerID != "mewla-worker-env:@1" || req.TurnID != "turn:cli-current" {
		t.Fatalf("request identity = %#v", req)
	}
	if req.Status != "running" || req.Phase != "working" || req.Attention != "none" {
		t.Fatalf("request progress = %#v", req)
	}
	if req.Summary != "Reading files" || req.LeaseSeconds != 300 {
		t.Fatalf("request progress metadata = %#v", req)
	}
	if req.TaskClass != "exploration" || req.EventKind != "progress" || req.DetailsJSON != `{"files":3}` {
		t.Fatalf("semantic request metadata = %#v", req)
	}
}

func TestWorkerProgressCommandExplicitIDOverridesEnv(t *testing.T) {
	req := runProgressCLIAndCaptureRequest(t,
		"mewla-worker-env:@1",
		[]string{
			"-id", "mewla-worker-explicit:@2",
			"--turn-id", "turn:explicit",
			"--status", "done",
			"--phase", "reporting",
			"--attention", "done",
			"--summary", "Finished",
			"--json=false",
		},
	)

	if req.WorkerID != "mewla-worker-explicit:@2" || req.TurnID != "turn:explicit" {
		t.Fatalf("request identity = %#v", req)
	}
	if req.Status != "done" || req.Phase != "reporting" || req.Attention != "done" {
		t.Fatalf("request progress = %#v", req)
	}
}

func TestBrainResolveCLI(t *testing.T) {
	stateDir := shortControlStateDir(t)
	handler, done, cancel := startCLIControlServer(t, stateDir)
	defer cancel()
	var stderr bytes.Buffer
	if err := runBrainCommand([]string{
		"work", "resolve", "--state-dir", stateDir, "--json=false",
		"--work-id", "work-1", "--handling-id", "handling-1",
		"--provider-turn-id", "provider-turn-1", "--revision", "7",
		"--disposition", "continue",
	}, &stderr); err != nil {
		t.Fatalf("runBrainCommand returned error: %v stderr=%s", err, stderr.String())
	}

	select {
	case req := <-handler.requests:
		got := req.BrainWorkDisposition
		if req.Type != "brain_work_resolve" || got == nil || got.WorkID != "work-1" ||
			got.HandlingID != "handling-1" || got.ProviderTurnID != "provider-turn-1" ||
			got.ExpectedWorkRevision != 7 || got.Disposition != brain.WorkDispositionContinue {
			t.Fatalf("resolve request = %#v", req)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for Brain resolve control request")
	}

	cancel()
	waitForCLIControlServerShutdown(t, done)
}

func TestBrainResolveCLIDueRetry(t *testing.T) {
	stateDir := shortControlStateDir(t)
	handler, done, cancel := startCLIControlServer(t, stateDir)
	defer cancel()
	const due = "2026-08-23T03:04:05Z"
	var stderr bytes.Buffer
	if err := runBrainCommand([]string{
		"work", "resolve", "--state-dir", stateDir, "--json=false",
		"--work-id", "work-due", "--handling-id", "handling-due",
		"--provider-turn-id", "provider-turn-due", "--revision", "9",
		"--disposition", "wait", "--wake-kind", "due_retry",
		"--wake-ref", "external-run:49dc23f4", "--next-attempt-at", due,
	}, &stderr); err != nil {
		t.Fatalf("runBrainCommand returned error: %v stderr=%s", err, stderr.String())
	}

	select {
	case req := <-handler.requests:
		got := req.BrainWorkDisposition
		wantDue, _ := time.Parse(time.RFC3339, due)
		if req.Type != "brain_work_resolve" || got == nil || got.Wake == nil ||
			got.Wake.Kind != brain.WorkWakeDueRetry || got.Wake.Ref != "external-run:49dc23f4" ||
			got.Wake.NextAttemptAt == nil || !got.Wake.NextAttemptAt.Equal(wantDue) {
			t.Fatalf("due retry request = %#v", req)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for due retry resolve request")
	}

	cancel()
	waitForCLIControlServerShutdown(t, done)
}

func TestBrainWorkCloseCLI(t *testing.T) {
	stateDir := shortControlStateDir(t)
	handler, done, cancel := startCLIControlServer(t, stateDir)
	defer cancel()
	var stderr bytes.Buffer
	if err := runBrainCommand([]string{
		"work", "close", "--state-dir", stateDir, "--json=false",
		"--id", "work-1", "--revision", "19", "--status", "cancelled",
		"--actor", "brain", "--reason", "verified obsolete execution stage",
	}, &stderr); err != nil {
		t.Fatalf("runBrainCommand returned error: %v stderr=%s", err, stderr.String())
	}

	select {
	case req := <-handler.requests:
		if req.Type != "brain_work_close" || req.WorkID != "work-1" || req.Revision != 19 ||
			req.Status != "cancelled" || req.Actor != "brain" ||
			req.Reason != "verified obsolete execution stage" {
			t.Fatalf("close request = %#v", req)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for Brain close control request")
	}

	cancel()
	waitForCLIControlServerShutdown(t, done)
}

func TestRevokeDeviceUsesRunningDaemonControlOwner(t *testing.T) {
	stateDir := shortControlStateDir(t)
	handler, done, cancel := startCLIControlServer(t, stateDir)
	defer cancel()

	if _, err := revokeDevice(stateDir, "phone-one"); err != nil {
		t.Fatalf("revokeDevice returned error: %v", err)
	}
	select {
	case request := <-handler.requests:
		if request.Type != "device_revoke" || request.ID != "phone-one" {
			t.Fatalf("revoke request=%#v", request)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for device revoke request")
	}

	cancel()
	waitForCLIControlServerShutdown(t, done)
}

func TestWorkerProgressCommandRequiresIDOrEnv(t *testing.T) {
	var stderr bytes.Buffer
	t.Setenv("MEWLA_WORKER_ID", "")
	err := runWorkerProgress([]string{
		"--status", "running",
		"--phase", "working",
		"--attention", "none",
		"--json=false",
	}, &stderr)
	if err == nil || !strings.Contains(err.Error(), "Worker id is required") {
		t.Fatalf("runWorkerProgress error = %v", err)
	}
}

func runProgressCLIAndCaptureRequest(t *testing.T, envWorkerID string, args []string) control.Request {
	t.Helper()
	stateDir := shortControlStateDir(t)
	handler, done, cancel := startCLIControlServer(t, stateDir)
	defer cancel()

	t.Setenv("MEWLA_WORKER_ID", envWorkerID)
	commandArgs := append([]string{"--state-dir", stateDir}, args...)
	var stderr bytes.Buffer
	if err := runWorkerProgress(commandArgs, &stderr); err != nil {
		t.Fatalf("runWorkerProgress returned error: %v stderr=%s", err, stderr.String())
	}

	var req control.Request
	select {
	case req = <-handler.requests:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for control request")
	}

	cancel()
	waitForCLIControlServerShutdown(t, done)
	return req
}

func startCLIControlServer(t *testing.T, stateDir string) (*captureCLIControlHandler, chan error, context.CancelFunc) {
	t.Helper()
	socketPath, err := control.DefaultSocketPath(stateDir)
	if err != nil {
		t.Fatalf("DefaultSocketPath returned error: %v", err)
	}
	handler := &captureCLIControlHandler{requests: make(chan control.Request, 1)}
	server := &control.Server{Path: socketPath, Handler: handler}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- server.Run(ctx)
	}()
	waitForCLISocketAccepting(t, socketPath)
	return handler, done, func() {
		// A test that failed gets the state of the socket while the server is
		// still up, which is what says why a CLI call found no daemon.
		if t.Failed() {
			t.Logf("control server at failure: %s", describeCLIControlSocket(socketPath, done))
		}
		cancel()
	}
}

// describeCLIControlSocket reports what a client would meet at the control
// socket right now: the file, the result of a connect, and whether the server
// has already stopped (and why). It reads done without waiting.
func describeCLIControlSocket(path string, done <-chan error) string {
	var parts []string
	if info, err := os.Lstat(path); err != nil {
		parts = append(parts, "lstat: "+err.Error())
	} else {
		parts = append(parts, "lstat mode: "+info.Mode().String())
	}
	if conn, err := net.DialTimeout("unix", path, time.Second); err != nil {
		parts = append(parts, "connect: "+err.Error())
	} else {
		_ = conn.Close()
		parts = append(parts, "connect: ok")
	}
	select {
	case err := <-done:
		parts = append(parts, "server already stopped, err="+fmt.Sprint(err))
	default:
		parts = append(parts, "server still running")
	}
	return strings.Join(parts, "; ")
}

func waitForCLIControlServerShutdown(t *testing.T, done chan error) {
	t.Helper()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("server exited with error: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for control server shutdown")
	}
}

// waitForCLISocketAccepting waits until the control socket takes a
// connection. The socket file alone is not enough: net.Listen binds the path
// before it listens, and a client that connects in between is refused
// (ECONNREFUSED), which the CLI reports as "Mewla isn't running here" and
// which sends a device revoke down its offline path without ever reaching the
// server. Loaded machines make that gap long enough to hit.
func waitForCLISocketAccepting(t *testing.T, path string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	var last error
	for time.Now().Before(deadline) {
		if info, err := os.Lstat(path); err != nil {
			last = err
		} else if info.Mode()&os.ModeSocket == 0 {
			last = fmt.Errorf("%s is not a socket", path)
		} else if conn, err := net.DialTimeout("unix", path, time.Second); err == nil {
			_ = conn.Close()
			return
		} else {
			last = err
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for control socket at %s to accept: %v", path, last)
}

// A path that is bound but not yet listening shows as a socket file and
// refuses connections: the state the old readiness check took for ready.
func TestBoundButNotListeningSocketIsNotReady(t *testing.T) {
	path := filepath.Join(shortControlStateDir(t), "bound.sock")
	fd, err := syscall.Socket(syscall.AF_UNIX, syscall.SOCK_STREAM, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer syscall.Close(fd)
	if err := syscall.Bind(fd, &syscall.SockaddrUnix{Name: path}); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Lstat(path); err != nil || info.Mode()&os.ModeSocket == 0 {
		t.Fatalf("bound path is not a socket file: %v %v", info, err)
	}
	_, err = control.Call(path, control.Request{Type: "device_revoke", ID: "x"})
	if !errors.Is(err, control.ErrNotRunning) {
		t.Fatalf("call to a bound-only socket = %v, want ErrNotRunning", err)
	}
	if _, err := net.DialTimeout("unix", path, time.Second); err == nil {
		t.Fatal("a socket that is not listening accepted a connection")
	}
	if err := syscall.Listen(fd, 1); err != nil {
		t.Fatal(err)
	}
	conn, err := net.DialTimeout("unix", path, time.Second)
	if err != nil {
		t.Fatalf("connect after listen: %v", err)
	}
	_ = conn.Close()
}

func TestFirstDeviceStartupPrintsQRAndLink(t *testing.T) {
	manager, err := auth.NewManager(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	book, err := addressbook.New(manager.StorageDir())
	if err != nil {
		t.Fatal(err)
	}
	_, _ = book.Add("http://127.0.0.1:9876", addressbook.SourceDiscovered)
	_, _ = book.Add("https://mewla.example", addressbook.SourceManual)
	var output bytes.Buffer
	printed, err := printFirstDevicePairing(&output, manager, book, "", true)
	if err != nil || !printed {
		t.Fatalf("printed = %v, err = %v", printed, err)
	}
	text := output.String()
	for _, want := range []string{
		"■ Mewla is running",
		"○ Remote access    off · turn on: mewla login",
		"○ Paired devices   none yet",
		"Pair your phone",
		"█",
		"Mewla already running? Scan its code",
		"tap the cat, then Pair a computer",
		"Phone connects to mewla.example.",
		"Browser on this computer\n  http://127.0.0.1:9876/p/",
		"mewla pair --details",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("fresh startup missing %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "\x1b[") || strings.Contains(text, "#pair=") {
		t.Fatalf("plain output carries escapes or the long browser link:\n%s", text)
	}
}

func TestBrainThingCommands(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want control.Request
	}{
		{args: nil, want: control.Request{Type: "brain_thing_list"}},
		{args: []string{"move", "-work", "w1", "-to", "t-1"}, want: control.Request{Type: "brain_thing_move", WorkID: "w1", Thing: brain.ThingRef{ID: "t-1"}}},
		{args: []string{"move", "-work", "w1", "-new", "Trip to Kyoto"}, want: control.Request{Type: "brain_thing_move", WorkID: "w1", Thing: brain.ThingRef{Name: "Trip to Kyoto"}}},
		{args: []string{"rename", "-id", "t-1", "-name", "Kyoto"}, want: control.Request{Type: "brain_thing_rename", Thing: brain.ThingRef{ID: "t-1", Name: "Kyoto"}}},
		{args: []string{"close", "-id", "t-1"}, want: control.Request{Type: "brain_thing_close", Thing: brain.ThingRef{ID: "t-1"}}},
	} {
		stateDir := shortControlStateDir(t)
		handler, done, cancel := startCLIControlServer(t, stateDir)
		args := []string{"--state-dir", stateDir, "--json=false"}
		if len(tc.args) > 0 {
			args = append([]string{tc.args[0]}, append(args, tc.args[1:]...)...)
		}
		var stderr bytes.Buffer
		if err := runBrainThing(args, &stderr); err != nil {
			t.Fatalf("runBrainThing(%v) error = %v stderr=%s", tc.args, err, stderr.String())
		}
		var req control.Request
		select {
		case req = <-handler.requests:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for control request")
		}
		cancel()
		waitForCLIControlServerShutdown(t, done)
		if req.Type != tc.want.Type || req.WorkID != tc.want.WorkID || req.Thing != tc.want.Thing {
			t.Fatalf("%v sent %q %q %+v, want %+v", tc.args, req.Type, req.WorkID, req.Thing, tc.want)
		}
	}
	var stderr bytes.Buffer
	if err := runBrainThing([]string{"merge"}, &stderr); err == nil {
		t.Fatal("an unknown action was accepted")
	}
}

func TestTailscaleOnlyListenIsOfferedToPhones(t *testing.T) {
	book, err := addressbook.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	detected := []privateNetworkAddress{
		{label: "Same Wi-Fi/LAN", ip: net.ParseIP("192.168.1.42").To4()},
		{label: "Tailscale", ip: net.ParseIP("100.92.174.90").To4()},
	}
	for _, listen := range []string{"100.92.174.90:9876", "0.0.0.0:9876"} {
		if err := book.ReplaceDiscovered(startupAddresses(listen, detected)); err != nil {
			t.Fatal(err)
		}
		entries, err := book.List()
		if err != nil {
			t.Fatal(err)
		}
		ranked := rankedPhoneAddresses(entries)
		if len(ranked) == 0 || ranked[0].URL != "http://100.92.174.90:9876" {
			t.Fatalf("listen %s: phone addresses = %v", listen, ranked)
		}
	}
}

// An https loopback address is this computer's, never a phone's: ranking it
// as HTTPS once put https://127.0.0.1:<port> in the phone QR.
func TestHTTPSLoopbackIsNeverAPhoneAddress(t *testing.T) {
	entries := []addressbook.Entry{
		{URL: "https://127.0.0.1:42091", Source: addressbook.SourceManual},
		{URL: "https://localhost:7443", Source: addressbook.SourceManual},
		{URL: "http://192.168.1.42:9876", Source: addressbook.SourceDiscovered},
	}
	if kind := classifyAddress("https://127.0.0.1:42091"); kind != kindThisComputer {
		t.Fatalf("classifyAddress(https loopback) = %s", kind)
	}
	ranked := rankedPhoneAddresses(entries)
	if len(ranked) != 1 || ranked[0].URL != "http://192.168.1.42:9876" {
		t.Fatalf("phone addresses = %v", ranked)
	}
}

// A service log is not a person: the first-device screen there must name the
// command, never a pairing link or QR that would stay readable in the file.
func TestFirstDevicePairingKeepsCredentialsOutOfServiceLogs(t *testing.T) {
	manager, err := auth.NewManager(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	book, err := addressbook.New(manager.StorageDir())
	if err != nil {
		t.Fatal(err)
	}
	_, _ = book.Add("http://127.0.0.1:9876", addressbook.SourceDiscovered)
	var output bytes.Buffer
	printed, err := printFirstDevicePairing(&output, manager, book, "", false)
	if err != nil || printed {
		t.Fatalf("printed = %v, err = %v", printed, err)
	}
	text := output.String()
	if !strings.Contains(text, "mewla pair") {
		t.Fatalf("service log line = %q, want the pair command", text)
	}
	for _, secret := range []string{"mewla://", "/p/", "#pair=", "█"} {
		if strings.Contains(text, secret) {
			t.Fatalf("service log contains %q:\n%s", secret, text)
		}
	}
}

func TestPrivateLogFileTightensAnExistingLog(t *testing.T) {
	path := filepath.Join(t.TempDir(), "launchd.log")
	if err := os.WriteFile(path, []byte("old\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := privateLogFile(path); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %v, want 0600", info.Mode().Perm())
	}
}

// With remote access on, the QR built from the address book would be the hosted
// address as a direct pairing; mewla pair makes the Link one once the route is
// registered, so the daemon's own startup prints no phone QR.
func TestFirstDeviceStartupLeavesTheQRToPairWhenRemoteAccessIsOn(t *testing.T) {
	manager, err := auth.NewManager(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	book, err := addressbook.New(manager.StorageDir())
	if err != nil {
		t.Fatal(err)
	}
	_, _ = book.Add("https://studio-3f9a2c.mewla.test", addressbook.SourceManual)
	if err := remote.SaveConfig(manager.StorageDir(), remote.Config{
		ServiceURL:   "https://svc.test",
		RemoteAccess: true,
		Machine: remote.Machine{
			MachineID: "mach_1", AccountLogin: "octo", Hostname: "studio-3f9a2c.mewla.test",
			Label: "studio-3f9a2c", RouteID: strings.Repeat("ab", 16), Grant: "g",
			GrantExpiresAtMS: time.Now().Add(time.Hour).UnixMilli(),
			Relays:           []remote.Relay{{Name: "r1", ControlAddress: "127.0.0.1:1", ControlServerName: "relay.test", ClientDomain: "mewla.test", ClientPort: 19443}},
		},
	}); err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	printed, err := printFirstDevicePairing(&output, manager, book, "", true)
	if err != nil || printed || output.Len() != 0 {
		t.Fatalf("printed = %v, err = %v, output:\n%s", printed, err, output.String())
	}
	// ...and asks for it itself, so a Mewla in the foreground (no systemd, boot
	// declined) still shows the person a QR without a second terminal.
	if !remoteFirstPairingWanted(manager, true) {
		t.Fatal("a person's terminal with remote access on and nothing paired gets no relay QR")
	}
	if remoteFirstPairingWanted(manager, false) {
		t.Fatal("a supervised start (no terminal) asks for a QR")
	}
}

// The relay QR at startup is mewla pair's; when it cannot make one, the person
// is told how to show one instead of seeing nothing.
func TestRemoteFirstPairingSaysHowWhenThePairCannotBeShown(t *testing.T) {
	var shown bytes.Buffer
	showRemoteFirstPairing(&shown, "", func() error { return nil })
	if shown.Len() != 0 {
		t.Fatalf("a shown pairing adds text:\n%s", shown.String())
	}
	var failed bytes.Buffer
	showRemoteFirstPairing(&failed, "/state", func() error { return errors.New("remote access is not connected yet\nsecond line") })
	if got := failed.String(); !strings.Contains(got, "remote access is not connected yet") || strings.Contains(got, "second line") || !strings.Contains(got, "mewla pair -state-dir /state") {
		t.Fatalf("failure text = %q", got)
	}
}

func TestRemoteFirstPairingIsNotWantedOnceAPhoneIsPaired(t *testing.T) {
	manager, err := auth.NewManager(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if remoteFirstPairingWanted(manager, true) {
		t.Fatal("remote access off: the startup QR is printFirstDevicePairing's, not mewla pair's")
	}
	if err := remote.SaveConfig(manager.StorageDir(), remote.Config{
		ServiceURL:   "https://svc.test",
		RemoteAccess: true,
		Machine: remote.Machine{
			MachineID: "mach_1", AccountLogin: "octo", Hostname: "studio-3f9a2c.mewla.test",
			Label: "studio-3f9a2c", RouteID: strings.Repeat("ab", 16), Grant: "g",
			GrantExpiresAtMS: time.Now().Add(time.Hour).UnixMilli(),
			Relays:           []remote.Relay{{Name: "r1", ControlAddress: "127.0.0.1:1", ControlServerName: "relay.test", ClientDomain: "mewla.test", ClientPort: 19443}},
		},
	}); err != nil {
		t.Fatal(err)
	}
	token, err := manager.IssuePairingToken(time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	public, _, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := manager.EnrollDevice(token.Value, "", "", "phone", "Phone", hex.EncodeToString(public)); err != nil {
		t.Fatal(err)
	}
	if remoteFirstPairingWanted(manager, true) {
		t.Fatal("a computer with a paired phone shows a new QR at every start")
	}
}

func TestRelayConfigFlagAndItsEarlierNameMeanTheSame(t *testing.T) {
	for _, name := range []string{"-relay-config", "-link-config"} {
		daemon, err := parseDaemonConfig([]string{name, "/tmp/relay.json"}, io.Discard)
		if err != nil || daemon.linkConfigPath != "/tmp/relay.json" {
			t.Fatalf("serve %s = %q, %v", name, daemon.linkConfigPath, err)
		}
		pair, err := parsePairConfig([]string{name, "/tmp/relay.json"}, io.Discard)
		if err != nil || pair.linkConfigPath != "/tmp/relay.json" {
			t.Fatalf("pair %s = %q, %v", name, pair.linkConfigPath, err)
		}
	}
}

func TestEarlierRelayConfigFlagStaysOutOfHelp(t *testing.T) {
	var help bytes.Buffer
	_, _ = parsePairConfig([]string{"-h"}, &help)
	if !strings.Contains(help.String(), "-relay-config") || strings.Contains(help.String(), "link-config") {
		t.Fatalf("pair help:\n%s", help.String())
	}
	var top bytes.Buffer
	printTopLevelUsage(&top)
	if !strings.Contains(top.String(), "-relay-config") || strings.Contains(top.String(), "link-config") {
		t.Fatalf("top-level help:\n%s", top.String())
	}
}

func TestNormalizeEndpoint(t *testing.T) {
	value, err := normalizeEndpoint("https://mewla.example.com")
	if err != nil {
		t.Fatalf("normalizeEndpoint returned error: %v", err)
	}
	if value != "wss://mewla.example.com/ws" {
		t.Fatalf("unexpected normalized URL: %s", value)
	}
}

func TestNormalizeEndpointRejectsMissingScheme(t *testing.T) {
	if _, err := normalizeEndpoint("mewla.example.com"); err == nil {
		t.Fatal("expected error for missing scheme")
	}
}
