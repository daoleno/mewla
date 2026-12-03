package auth

import (
	"crypto/ed25519"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"testing"
	"time"

	"pgregory.net/rapid"
)

// TestPairingAndDeviceTrustInvariants drives the real Manager on a real
// storage directory with random sequences of pairing-token issues,
// enrollments (right and wrong daemon, fresh, retried and foreign device
// keys, live and expired tokens), revocations, signed requests (fresh and
// replayed headers) and restarts, and checks after every step the AUTH-* rows
// of spec/INVARIANTS.md. A shadow model holds what should be trusted.
//
// A deep run:
//
//	go test ./auth -run TestPairingAndDeviceTrustInvariants -rapid.checks=3000 -rapid.steps=80
func TestPairingAndDeviceTrustInvariants(t *testing.T) {
	keys := make([]ed25519.PrivateKey, 3)
	for i := range keys {
		_, private, err := ed25519.GenerateKey(nil)
		if err != nil {
			t.Fatal(err)
		}
		keys[i] = private
	}
	rapid.Check(t, func(rt *rapid.T) {
		m := &pairingModel{rt: rt, dir: t.TempDir(), keys: keys,
			trusted: map[string]int{}, enrolledBy: map[string][2]string{}}
		m.open()
		rt.Repeat(m.actions())
	})
}

var pmDevices = []string{"phone-1", "phone-2"}

type pmToken struct {
	value   string
	expired bool // issued with a TTL that has already passed
}

type pmHeader struct {
	header, device string
	key            int
	accepted       bool
}

type pairingModel struct {
	rt   *rapid.T
	dir  string
	mgr  *Manager
	keys []ed25519.PrivateKey

	tokens     []pmToken
	trusted    map[string]int       // device -> key index it is trusted with
	enrolledBy map[string][2]string // token -> the (device, key) it enrolled
	headers    []pmHeader
}

func (m *pairingModel) open() {
	mgr, err := NewManager(m.dir)
	if err != nil {
		m.rt.Fatalf("restart: %v", err)
	}
	m.mgr = mgr
}

func (m *pairingModel) keyHex(i int) string {
	return hex.EncodeToString(m.keys[i].Public().(ed25519.PublicKey))
}

func (m *pairingModel) actions() map[string]func(*rapid.T) {
	return map[string]func(*rapid.T){
		"": m.check,
		"issue": func(rt *rapid.T) {
			expired := rapid.IntRange(0, 4).Draw(rt, "expired") == 0
			ttl := time.Minute
			if expired {
				ttl = time.Millisecond
			}
			token, err := m.mgr.IssuePairingToken(ttl)
			if err != nil {
				rt.Fatalf("issue: %v", err)
			}
			if expired {
				time.Sleep(2 * time.Millisecond)
			}
			m.tokens = append(m.tokens, pmToken{value: token.Value, expired: expired})
		},
		"enroll": func(rt *rapid.T) {
			if len(m.tokens) == 0 {
				rt.Skip("no token")
			}
			token := rapid.SampledFrom(m.tokens).Draw(rt, "token")
			device := rapid.SampledFrom(pmDevices).Draw(rt, "device")
			key := rapid.IntRange(0, len(m.keys)-1).Draw(rt, "key")
			wrongDaemon := rapid.IntRange(0, 5).Draw(rt, "wrongDaemon") == 0
			daemonID := m.mgr.DaemonID()
			if wrongDaemon {
				flip := "1"
				if daemonID[0] == '1' {
					flip = "2"
				}
				daemonID = flip + daemonID[1:]
			}
			_, err := m.mgr.EnrollDevice(token.value, daemonID, "", device, device, m.keyHex(key))
			label := fmt.Sprintf("enroll %s with key %d via token %.8s (expired=%v wrongDaemon=%v)", device, key, token.value, token.expired, wrongDaemon)
			prior, used := m.enrolledBy[token.value]
			current, isTrusted := m.trusted[device]
			if err != nil {
				// Refusals are fine; the shadow does not move. A refusal of
				// the one retry the code promises to answer is checked below.
				if used && prior == [2]string{device, m.keyHex(key)} && !wrongDaemon && isTrusted && current == key {
					rt.Fatalf("AUTH-PAIR-RETRY: %s: the device key that consumed the token was refused on retry: %v", label, err)
				}
				return
			}
			// AUTH-PAIR-DAEMON: a pairing names this daemon or nothing.
			if wrongDaemon {
				rt.Fatalf("AUTH-PAIR-DAEMON: %s succeeded for another daemon", label)
			}
			// AUTH-PAIR-EXPIRY: an expired token pairs nothing.
			if token.expired {
				rt.Fatalf("AUTH-PAIR-EXPIRY: %s succeeded", label)
			}
			// AUTH-PAIR-ONCE: a token pairs exactly one device key; a second
			// success can only be that same key retrying.
			if used && prior != [2]string{device, m.keyHex(key)} {
				rt.Fatalf("AUTH-PAIR-ONCE: %s succeeded after the token paired %s with another key", label, prior[0])
			}
			// AUTH-PAIR-KEY: a paired phone's id is never taken by another key.
			if isTrusted && current != key {
				rt.Fatalf("AUTH-PAIR-KEY: %s replaced the key %d %s was paired with", label, current, device)
			}
			m.enrolledBy[token.value] = [2]string{device, m.keyHex(key)}
			m.trusted[device] = key
		},
		"revoke": func(rt *rapid.T) {
			device := rapid.SampledFrom(pmDevices).Draw(rt, "device")
			_, err := m.mgr.RevokeDevice(device)
			_, isTrusted := m.trusted[device]
			if isTrusted && err != nil {
				rt.Fatalf("revoke %s: %v", device, err)
			}
			if !isTrusted && !errors.Is(err, ErrUnknownDevice) {
				rt.Fatalf("revoke of unpaired %s = %v", device, err)
			}
			delete(m.trusted, device)
		},
		"request": func(rt *rapid.T) {
			device := rapid.SampledFrom(pmDevices).Draw(rt, "device")
			key := rapid.IntRange(0, len(m.keys)-1).Draw(rt, "key")
			header := m.sign(device, key)
			_, err := m.mgr.VerifyAuthorization(header, "mewla", time.Minute, nil)
			want, isTrusted := m.trusted[device]
			label := fmt.Sprintf("request by %s signed with key %d", device, key)
			// AUTH-TRUST: a request is accepted exactly when it is signed by
			// the key its device is currently paired with.
			if (err == nil) != (isTrusted && want == key) {
				rt.Fatalf("AUTH-TRUST: %s: err=%v, trusted=%v with key %d", label, err, isTrusted, want)
			}
			m.headers = append(m.headers, pmHeader{header: header, device: device, key: key, accepted: err == nil})
		},
		"replay": func(rt *rapid.T) {
			if len(m.headers) == 0 {
				rt.Skip("nothing sent")
			}
			h := rapid.SampledFrom(m.headers).Draw(rt, "header")
			_, err := m.mgr.VerifyAuthorization(h.header, "mewla", time.Minute, nil)
			// AUTH-REPLAY: a signed request is accepted at most once.
			if h.accepted && err == nil {
				rt.Fatalf("AUTH-REPLAY: a header %s's key %d signed was accepted twice", h.device, h.key)
			}
			// A refused header stays refused unless it became valid: the
			// device was paired with its key since.
			if !h.accepted && err == nil {
				for i := range m.headers {
					if m.headers[i].header == h.header {
						m.headers[i].accepted = true
					}
				}
			}
		},
		"restart": func(rt *rapid.T) {
			m.open()
		},
	}
}

func (m *pairingModel) sign(device string, key int) string {
	nonce, err := randomHex(16)
	if err != nil {
		m.rt.Fatal(err)
	}
	daemonID := m.mgr.DaemonID()
	timestamp := strconv.FormatInt(time.Now().UTC().UnixMilli(), 10)
	signature := ed25519.Sign(m.keys[key], BuildSignaturePayload("mewla", daemonID, device, timestamp, nonce))
	return AuthorizationHeaderPrefix + "v1:" + device + ":" + daemonID + ":" + timestamp + ":" + nonce + ":" + hex.EncodeToString(signature)
}

func (m *pairingModel) check(rt *rapid.T) {
	// AUTH-PERSIST: the trusted set, including across restarts, is exactly
	// what pairing granted and revocation did not take back.
	listed := map[string]string{}
	for _, device := range m.mgr.ListDevices() {
		m.mgr.mu.Lock()
		if trusted := m.mgr.devices[device.ID]; trusted != nil {
			listed[device.ID] = trusted.PublicKeyHex
		}
		m.mgr.mu.Unlock()
	}
	if len(listed) != len(m.trusted) {
		rt.Fatalf("AUTH-PERSIST: trusted devices %v, want %v", listed, m.trusted)
	}
	for device, key := range m.trusted {
		if listed[device] != m.keyHex(key) || !m.mgr.IsDeviceTrusted(device) {
			rt.Fatalf("AUTH-PERSIST: %s trusted as %q, want key %d", device, listed[device], key)
		}
	}
}
