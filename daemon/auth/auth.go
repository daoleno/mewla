package auth

import (
	"github.com/daoleno/mewla/daemon/deviceaudit"

	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/daoleno/mewla/daemon/actor"
	"github.com/daoleno/mewla/daemon/applog"
	"github.com/daoleno/mewla/daemon/atomicfile"
	"github.com/daoleno/mewla/daemon/platform"
	"github.com/daoleno/mewla/daemon/statedir"
)

const (
	AuthorizationHeaderPrefix = "Device "
	DefaultPairingTTL         = 15 * time.Minute
	DeviceListPurpose         = "mewla-device-admin:list:GET:/devices"

	// ComputerPurpose is the only signed purpose a computer-kind device may
	// use, and only computer-kind devices may use it: another Mewla computer
	// talks to this one through /computer and nothing else.
	ComputerPurpose = "mewla-computer"
	// DeviceKindComputer marks a device enrolled by another Mewla daemon.
	// The kind comes from the pairing token this daemon issued, never from
	// the enrolling client.
	DeviceKindComputer = "computer"

	computerInviteSignatureDomain = "mewla-computer-invite-v1\x00"
	// computerBindingDomain separates a computer's binding of its device key
	// to its daemon identity from every other signed payload.
	computerBindingDomain = "mewla-computer-binding-v1\x00"
)

var (
	ErrUnauthorized        = errors.New("unauthorized")
	ErrUnknownDevice       = errors.New("unknown device")
	ErrReplayDetected      = errors.New("replayed auth nonce")
	ErrWrongDaemon         = errors.New("wrong daemon identity")
	ErrInvalidPairingToken = errors.New("invalid pairing token")
	// ErrDeviceKeyMismatch: the device id is already paired with another key.
	ErrDeviceKeyMismatch   = errors.New("device id already paired with a different key")
	ErrExpiredPairingToken = errors.New("expired pairing token")
	// ErrComputerIdentity refuses a computer whose binding does not prove the
	// identity its device id names.
	ErrComputerIdentity = errors.New("the computer did not prove its identity for this device")
)

type TrustedDevice struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	PublicKeyHex string `json:"public_key_hex"`
	Kind         string `json:"kind,omitempty"`
	// DaemonID and DaemonPublicKeyHex pin the identity of the Mewla computer
	// behind a computer-kind device, proven by its binding (ComputerBinding)
	// when it paired or, for a pairing older than that, the first time it
	// connected since. Nothing else names that computer.
	DaemonID           string    `json:"daemon_id,omitempty"`
	DaemonPublicKeyHex string    `json:"daemon_public_key,omitempty"`
	AddedAt            time.Time `json:"added_at"`
	LastSeenAt         time.Time `json:"last_seen_at"`
	// PairedBy is the Session that paired this device (it minted the pairing
	// link, or approved the device); zero when the person did.
	PairedBy actor.Actor `json:"paired_by,omitzero"`
	// PairedFrom is where the device asked from when it paired (a browser let
	// in by its code, or one that opened a pairing link).
	PairedFrom *PairedFrom `json:"paired_from,omitempty"`
	// Renamed is set when the person named the device themselves: a later
	// pairing of the same device id keeps that name instead of the app's own.
	Renamed bool `json:"renamed,omitempty"`
	ClientApp
}

// PairedFrom is where a device paired from: the client address (through the
// relay, the one it reported), how it reached this computer ("remote
// access", "local network", "Tailscale", "this computer") and its
// User-Agent. The browser's own word, for the person to recognise it by.
type PairedFrom struct {
	IP        string `json:"ip,omitempty"`
	Via       string `json:"via,omitempty"`
	UserAgent string `json:"user_agent,omitempty"`
	// Browser names it from its User-Agent ("Chrome on macOS"). Never stored:
	// the device list fills it in as it answers.
	Browser string `json:"browser,omitempty"`
}

// RemovedDevice is a device a Session removed, kept (the last removedKeep) so
// the app can still say who removed it and when. The person's own removals
// are not kept.
type RemovedDevice struct {
	ID        string      `json:"id"`
	Name      string      `json:"name"`
	Kind      string      `json:"kind,omitempty"`
	RemovedAt time.Time   `json:"removed_at"`
	RemovedBy actor.Actor `json:"removed_by"`
}

const removedKeep = 20

// UndoRevokeWindow is how long a device the person just revoked can be
// restored (the app's Undo). The device is held in memory only, so a restart
// ends it.
const UndoRevokeWindow = 2 * time.Minute

// MaxDeviceNameRunes is the longest name the person can give a device.
const MaxDeviceNameRunes = 48

// ErrInvalidDeviceName: the name is empty once cleaned of control characters.
var ErrInvalidDeviceName = errors.New("invalid device name")

// ErrRestoreExpired: the device was not revoked just now (or by the person).
var ErrRestoreExpired = errors.New("the device can no longer be restored")

type revokedDevice struct {
	device TrustedDevice
	at     time.Time
	// by is the device that revoked it: only that one can restore it, so a
	// second device of someone who got in cannot undo the person's revoke.
	by string
}

// ClientApp is what a device's app said about itself the last time it opened
// the app connection (mewla-connect). Empty for a device that has not
// connected since the daemon began keeping it.
type ClientApp struct {
	// AppVersion is the version the app reported ("0.4.6"); empty when it
	// reported none.
	AppVersion string `json:"app_version,omitempty"`
	// AppPlatform is "android", "ios", "web" or "desktop".
	AppPlatform string `json:"app_platform,omitempty"`
	// AppChannel is where the build came from: "github", "play", "app-store"
	// or "testflight"; empty for an app that did not say.
	AppChannel string `json:"app_channel,omitempty"`
	// AppPhoneData is the kinds of phone data the build has, joined by dots
	// ("contacts.sms"), or "none"; empty for an app that did not say.
	AppPhoneData string `json:"app_phone_data,omitempty"`
	// AppLegacy is set when the app signed in the Expo app's way, with an
	// Authorization header instead of the mewla.auth. subprotocol every app
	// since 0.4.0 uses: an app before 0.4.
	AppLegacy bool `json:"app_legacy,omitempty"`
}

type DeviceInfo struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Kind string `json:"kind,omitempty"`
	// DaemonID is the pinned identity of a computer-kind device.
	DaemonID   string      `json:"daemon_id,omitempty"`
	AddedAt    time.Time   `json:"added_at"`
	LastSeenAt time.Time   `json:"last_seen_at"`
	PairedBy   actor.Actor `json:"paired_by,omitzero"`
	PairedFrom *PairedFrom `json:"paired_from,omitempty"`
	ClientApp
}

type PairingToken struct {
	Value     string
	ExpiresAt time.Time
	Kind      string `json:",omitempty"`
	// By is the Session that asked for it (zero: the person).
	By actor.Actor `json:",omitzero"`
}

// PersistenceResult reports whether an atomic replacement crossed its rename
// commit point and whether the containing directory confirmed that replacement.
type PersistenceResult struct {
	Applied bool
	Durable bool
}

type ServerAssertion struct {
	Timestamp    string
	NonceHex     string
	SignatureHex string
}

type atomicFileWriter func(
	path string,
	data []byte,
	perm os.FileMode,
) (PersistenceResult, error)

type Manager struct {
	mu         sync.Mutex
	storageDir string
	daemonID   string
	publicKey  ed25519.PublicKey
	privateKey ed25519.PrivateKey
	devices    map[string]*TrustedDevice
	removed    []RemovedDevice
	// revoked holds, for UndoRevokeWindow, the devices the person revoked.
	revoked map[string]revokedDevice
	// forgetting names removed records being cleared right now: the save merges
	// what is on disk, and must not bring them back.
	forgetting   map[string]bool
	pairings     map[string]PairingToken
	spent        map[string]spentPairing
	usedNonces   map[string]usedNonce
	identityPath string
	devicesPath  string
	pairingsPath string
	writeFile    atomicFileWriter

	revocationMu        sync.Mutex
	nextRevocationID    uint64
	revocationListeners map[uint64]func(deviceID string)
}

// spentPairing remembers which device key consumed a pairing token until the
// token would have expired, so the same phone retrying a pairing whose
// response it never received gets the same answer instead of a failure.
type spentPairing struct {
	deviceID     string
	publicKeyHex string
	expiresAt    time.Time
}

// usedNonce is one accepted device request (AUTH-REPLAY in spec/INVARIANTS.md).
// It is kept, on disk too, until its header's timestamp leaves the accepted
// window (timestamp + maxAge), after which the clock check refuses the header
// anyway. A restart reloads it, so a captured header is never accepted twice.
type usedNonce struct {
	firstUsed time.Time
	expiresAt time.Time
}

type persistedNonce struct {
	Key       string    `json:"key"`
	FirstUsed time.Time `json:"first_used"`
	ExpiresAt time.Time `json:"expires_at"`
}

type persistedSpent struct {
	Token        string    `json:"token"`
	DeviceID     string    `json:"device_id"`
	PublicKeyHex string    `json:"public_key_hex"`
	ExpiresAt    time.Time `json:"expires_at"`
}

type persistedIdentity struct {
	PrivateKeyHex string `json:"private_key_hex"`
}

type persistedDevices struct {
	Devices []*TrustedDevice `json:"devices"`
	// Removed is what Sessions removed, newest last.
	Removed []RemovedDevice `json:"removed,omitempty"`
	// UsedNonces ride the same atomic write that records a request's
	// LastSeenAt, so the durable replay record costs no extra sync.
	UsedNonces []persistedNonce `json:"used_nonces,omitempty"`
}

type persistedPairings struct {
	Pairings []PairingToken `json:"pairings"`
	// Spent keeps a consumed token's answer for the device key that used it
	// until the token would have expired, across restarts (AUTH-PAIR-RETRY).
	Spent []persistedSpent `json:"spent,omitempty"`
}

func DefaultStorageDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("locate home dir: %w", err)
	}
	return statedir.Default(home), nil
}

func ResolveStorageDir(storageDir string) (string, error) {
	dir := strings.TrimSpace(storageDir)
	if dir == "" {
		var err error
		dir, err = DefaultStorageDir()
		if err != nil {
			return "", err
		}
	}
	return dir, nil
}

func NewManager(storageDir string) (*Manager, error) {
	dir, err := ResolveStorageDir(storageDir)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("create auth storage dir: %w", err)
	}
	m := &Manager{
		storageDir:   dir,
		devices:      make(map[string]*TrustedDevice),
		pairings:     make(map[string]PairingToken),
		spent:        make(map[string]spentPairing),
		usedNonces:   make(map[string]usedNonce),
		identityPath: filepath.Join(dir, "identity.json"),
		devicesPath:  filepath.Join(dir, "trusted-devices.json"),
		pairingsPath: filepath.Join(dir, "pairing-tokens.json"),
		writeFile:    writeFileAtomic,
	}

	if err := m.loadOrCreateIdentity(); err != nil {
		return nil, err
	}
	if err := m.loadDevices(); err != nil {
		return nil, err
	}
	if err := m.loadPairings(); err != nil {
		return nil, err
	}
	return m, nil
}

func (m *Manager) DaemonID() string {
	return m.daemonID
}

func (m *Manager) StorageDir() string {
	return m.storageDir
}

func (m *Manager) PublicKeyHex() string {
	return hex.EncodeToString(m.publicKey)
}

func (m *Manager) ListDevices() []DeviceInfo {
	m.mu.Lock()
	defer m.mu.Unlock()
	devices := make([]DeviceInfo, 0, len(m.devices))
	for _, device := range m.devices {
		if device != nil {
			devices = append(devices, DeviceInfo{
				ID:         device.ID,
				Name:       device.Name,
				Kind:       device.Kind,
				DaemonID:   device.DaemonID,
				AddedAt:    device.AddedAt,
				LastSeenAt: device.LastSeenAt,
				PairedBy:   device.PairedBy,
				PairedFrom: device.PairedFrom,
				ClientApp:  device.ClientApp,
			})
		}
	}
	sort.Slice(devices, func(left, right int) bool {
		return devices[left].ID < devices[right].ID
	})
	return devices
}

// RemovedDevices is what Sessions removed, newest first.
func (m *Manager) RemovedDevices() []RemovedDevice {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]RemovedDevice, len(m.removed))
	for i, removed := range m.removed {
		out[len(m.removed)-1-i] = removed
	}
	return out
}

// RecordClientApp keeps what a paired device's app said about itself as it
// connected, replacing what it said before. A device that is no longer paired
// is left alone.
func (m *Manager) RecordClientApp(deviceID string, app ClientApp) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	device, ok := m.devices[deviceID]
	if !ok || device == nil || device.ClientApp == app {
		return nil
	}
	device.ClientApp = app
	return m.saveDevicesLocked()
}

// SubscribeRevocations registers a synchronous runtime owner for successful
// persistent revocations. RevokeDevice does not return until every current
// listener has observed the revoked device ID.
func (m *Manager) SubscribeRevocations(
	listener func(deviceID string),
) func() {
	if listener == nil {
		return func() {}
	}
	m.revocationMu.Lock()
	if m.revocationListeners == nil {
		m.revocationListeners = make(map[uint64]func(deviceID string))
	}
	m.nextRevocationID++
	id := m.nextRevocationID
	m.revocationListeners[id] = listener
	m.revocationMu.Unlock()

	var once sync.Once
	return func() {
		once.Do(func() {
			m.revocationMu.Lock()
			delete(m.revocationListeners, id)
			m.revocationMu.Unlock()
		})
	}
}

func (m *Manager) IsDeviceTrusted(deviceID string) bool {
	normalizedID := strings.TrimSpace(deviceID)
	if normalizedID == "" {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	_, exists := m.devices[normalizedID]
	return exists
}

// RevokeDevice removes a device the person removed (the app, their shell).
func (m *Manager) RevokeDevice(deviceID string) (PersistenceResult, error) {
	return m.RevokeDeviceBy(deviceID, actor.Actor{})
}

// RevokeDeviceFrom removes a device the person removed from the paired device
// `from` (its app): that device alone can undo it for UndoRevokeWindow.
func (m *Manager) RevokeDeviceFrom(deviceID, from string) (PersistenceResult, error) {
	return m.revokeDevice(deviceID, actor.Actor{}, strings.TrimSpace(from))
}

// RevokeDeviceBy removes a device; a Session's removal is kept with who and when.
func (m *Manager) RevokeDeviceBy(
	deviceID string,
	by actor.Actor,
) (PersistenceResult, error) {
	return m.revokeDevice(deviceID, by, "")
}

func (m *Manager) revokeDevice(
	deviceID string,
	by actor.Actor,
	from string,
) (PersistenceResult, error) {
	normalizedID := strings.TrimSpace(deviceID)
	if normalizedID == "" {
		return PersistenceResult{}, ErrUnknownDevice
	}
	m.mu.Lock()
	if _, exists := m.devices[normalizedID]; !exists {
		m.mu.Unlock()
		return PersistenceResult{}, ErrUnknownDevice
	}
	nextDevices := make(map[string]*TrustedDevice, len(m.devices)-1)
	for id, device := range m.devices {
		if id == normalizedID || device == nil {
			continue
		}
		copyDevice := *device
		nextDevices[id] = &copyDevice
	}
	previousRemoved := m.removed
	if gone := m.devices[normalizedID]; !by.IsZero() && gone != nil {
		m.removed = append(append([]RemovedDevice(nil), m.removed...), RemovedDevice{ID: gone.ID, Name: gone.Name, Kind: gone.Kind, RemovedAt: time.Now().UTC(), RemovedBy: by})
		if len(m.removed) > removedKeep {
			m.removed = m.removed[len(m.removed)-removedKeep:]
		}
	}
	persistence, err := m.saveDevicesSnapshotLocked(nextDevices)
	if !persistence.Applied {
		m.removed = previousRemoved
		m.mu.Unlock()
		if err == nil {
			err = errors.New("trusted-device persistence did not apply")
		}
		return persistence, err
	}
	gone := m.devices[normalizedID]
	m.devices = nextDevices
	// Whatever was held for an earlier revoke of this id is stale now.
	delete(m.revoked, normalizedID)
	if gone != nil && by.IsZero() && from != "" && gone.Kind != DeviceKindComputer {
		m.holdRevokedLocked(*gone, from)
	}
	m.mu.Unlock()
	m.publishRevocation(normalizedID)
	entry := deviceaudit.Entry{Event: deviceaudit.Revoked, DeviceID: normalizedID, By: by.Label()}
	if gone != nil {
		entry.Name = gone.Name
	}
	_ = deviceaudit.Append(m.storageDir, entry)
	return persistence, err
}

// holdRevokedLocked keeps a device the person just revoked, for UndoRevokeWindow.
func (m *Manager) holdRevokedLocked(device TrustedDevice, from string) {
	now := time.Now()
	for id, held := range m.revoked {
		if now.Sub(held.at) > UndoRevokeWindow {
			delete(m.revoked, id)
		}
	}
	if m.revoked == nil {
		m.revoked = make(map[string]revokedDevice)
	}
	m.revoked[device.ID] = revokedDevice{device: device, at: now, by: from}
}

// RestoreDevice trusts again a device the person revoked within the last
// UndoRevokeWindow, with the key and history it had. A device that is trusted
// already is left as it is.
func (m *Manager) RestoreDevice(deviceID, from string) (PersistenceResult, error) {
	id := strings.TrimSpace(deviceID)
	m.mu.Lock()
	if _, trusted := m.devices[id]; trusted {
		m.mu.Unlock()
		return PersistenceResult{Applied: true, Durable: true}, nil
	}
	held, ok := m.revoked[id]
	if !ok || time.Since(held.at) > UndoRevokeWindow || held.by == "" || held.by != strings.TrimSpace(from) {
		if ok && time.Since(held.at) > UndoRevokeWindow {
			delete(m.revoked, id)
		}
		m.mu.Unlock()
		return PersistenceResult{}, ErrRestoreExpired
	}
	device := held.device
	nextDevices := make(map[string]*TrustedDevice, len(m.devices)+1)
	for other, existing := range m.devices {
		nextDevices[other] = existing
	}
	nextDevices[id] = &device
	persistence, err := m.saveDevicesSnapshotLocked(nextDevices)
	if !persistence.Applied {
		m.mu.Unlock()
		if err == nil {
			err = errors.New("trusted-device persistence did not apply")
		}
		return persistence, err
	}
	m.devices = nextDevices
	delete(m.revoked, id)
	m.mu.Unlock()
	_ = deviceaudit.Append(m.storageDir, deviceaudit.Entry{Event: deviceaudit.Restored, DeviceID: id, Name: device.Name})
	return persistence, err
}

// cleanDeviceName makes what the person typed one short line: format and
// control characters out, spaces collapsed, at most MaxDeviceNameRunes.
func cleanDeviceName(name string) string {
	var line strings.Builder
	for _, r := range name {
		switch {
		case unicode.Is(unicode.Cf, r):
		case unicode.IsControl(r) || unicode.IsSpace(r):
			line.WriteRune(' ')
		default:
			line.WriteRune(r)
		}
	}
	clean := strings.Join(strings.Fields(line.String()), " ")
	if runes := []rune(clean); len(runes) > MaxDeviceNameRunes {
		clean = strings.TrimSpace(string(runes[:MaxDeviceNameRunes]))
	}
	return clean
}

// RenameDevice names a paired phone, browser or app as the person wants it
// called. Its later pairings of the same id keep the name. Another computer
// is not renamed here: it names itself.
func (m *Manager) RenameDevice(deviceID, name string) (DeviceInfo, error) {
	clean := cleanDeviceName(name)
	if clean == "" {
		return DeviceInfo{}, ErrInvalidDeviceName
	}
	id := strings.TrimSpace(deviceID)
	m.mu.Lock()
	device, ok := m.devices[id]
	if !ok || device == nil || device.Kind == DeviceKindComputer {
		m.mu.Unlock()
		return DeviceInfo{}, ErrUnknownDevice
	}
	if device.Name == clean {
		info := infoOf(device)
		m.mu.Unlock()
		return info, nil
	}
	before := device.Name
	device.Name, device.Renamed = clean, true
	if err := m.saveDevicesLocked(); err != nil {
		device.Name, device.Renamed = before, false
		m.mu.Unlock()
		return DeviceInfo{}, err
	}
	info := infoOf(device)
	m.mu.Unlock()
	_ = deviceaudit.Append(m.storageDir, deviceaudit.Entry{Event: deviceaudit.Renamed, DeviceID: id, Name: clean, Detail: "was " + before})
	return info, nil
}

// ForgetRemoved clears a device's record from the removed list (what the app
// shows as "removed by …"). It touches nothing else: the device audit log keeps
// every line. Reports whether there was a record.
func (m *Manager) ForgetRemoved(deviceID string) (bool, error) {
	id := strings.TrimSpace(deviceID)
	m.mu.Lock()
	defer m.mu.Unlock()
	before := len(m.removed)
	keep := slices.DeleteFunc(append([]RemovedDevice(nil), m.removed...), func(removed RemovedDevice) bool { return removed.ID == id })
	// Another process (a CLI revoke) may have recorded it since this one read.
	onDisk := false
	if value, err := os.ReadFile(m.devicesPath); err == nil {
		var persisted persistedDevices
		if json.Unmarshal(value, &persisted) == nil {
			onDisk = slices.ContainsFunc(persisted.Removed, func(removed RemovedDevice) bool { return removed.ID == id })
		}
	}
	if len(keep) == before && !onDisk {
		return false, nil
	}
	previous := m.removed
	m.removed = keep
	if m.forgetting == nil {
		m.forgetting = make(map[string]bool)
	}
	m.forgetting[id] = true
	defer delete(m.forgetting, id)
	if persistence, err := m.saveDevicesSnapshotLocked(m.devices); !persistence.Applied {
		m.removed = previous
		if err == nil {
			err = errors.New("trusted-device persistence did not apply")
		}
		return false, err
	}
	return true, nil
}

func infoOf(device *TrustedDevice) DeviceInfo {
	return DeviceInfo{ID: device.ID, Name: device.Name, Kind: device.Kind, DaemonID: device.DaemonID, AddedAt: device.AddedAt, LastSeenAt: device.LastSeenAt, PairedBy: device.PairedBy, PairedFrom: device.PairedFrom, ClientApp: device.ClientApp}
}

// SetPairedFrom keeps where a just-paired device asked from.
func (m *Manager) SetPairedFrom(deviceID string, from PairedFrom) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	device, ok := m.devices[strings.TrimSpace(deviceID)]
	if !ok || device == nil {
		return ErrUnknownDevice
	}
	device.PairedFrom = &from
	return m.saveDevicesLocked()
}

func (m *Manager) publishRevocation(deviceID string) {
	m.revocationMu.Lock()
	listeners := make([]func(string), 0, len(m.revocationListeners))
	for _, listener := range m.revocationListeners {
		listeners = append(listeners, listener)
	}
	m.revocationMu.Unlock()
	for _, listener := range listeners {
		listener(deviceID)
	}
}

func (m *Manager) IssuePairingToken(ttl time.Duration) (PairingToken, error) {
	return m.issuePairingToken(ttl, "", actor.Actor{})
}

// IssuePairingTokenBy issues a token a Session asked for: the device that
// enrolls with it is kept as paired by that Session.
func (m *Manager) IssuePairingTokenBy(ttl time.Duration, by actor.Actor) (PairingToken, error) {
	return m.issuePairingToken(ttl, "", by)
}

// IssuePairingTokenForKind issues a one-time token whose enrolled device gets
// kind, and is kept as paired by the Session (by) that asked for it. An empty
// kind is a phone or browser.
func (m *Manager) IssuePairingTokenForKind(ttl time.Duration, kind string, by actor.Actor) (PairingToken, error) {
	return m.issuePairingToken(ttl, kind, by)
}

func (m *Manager) issuePairingToken(ttl time.Duration, kind string, by actor.Actor) (PairingToken, error) {
	if ttl <= 0 {
		ttl = DefaultPairingTTL
	}
	token, err := randomHex(32)
	if err != nil {
		return PairingToken{}, err
	}

	pairing := PairingToken{
		Value:     token,
		ExpiresAt: time.Now().Add(ttl).UTC(),
		Kind:      strings.TrimSpace(kind),
		By:        by,
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	m.pairings[token] = pairing
	m.pruneExpiredLocked()
	if err := m.savePairingsLocked(); err != nil {
		return PairingToken{}, err
	}
	return pairing, nil
}

func (m *Manager) EnrollDevice(token, expectedDaemonID, expectedPublicKeyHex, deviceID, deviceName, devicePublicKeyHex string) (*TrustedDevice, error) {
	return m.enroll(token, expectedDaemonID, expectedPublicKeyHex, deviceID, deviceName, devicePublicKeyHex, nil)
}

// ComputerIdentity is a Mewla computer's proof, at pairing, that its device
// key is its own: its daemon public key and its binding of the device key.
type ComputerIdentity struct {
	DaemonPublicKeyHex string
	BindingHex         string
}

// EnrollComputer pairs another Mewla computer. Its device id must be the one
// its identity names ("computer-" + the first 16 of its daemon id) and its
// binding must sign this daemon, that device id and that device key, so a
// fresh invite in anyone's hands can pair a new computer but never take the
// place of one already paired.
func (m *Manager) EnrollComputer(token, expectedDaemonID, expectedPublicKeyHex, deviceID, deviceName, devicePublicKeyHex string, identity ComputerIdentity) (*TrustedDevice, error) {
	return m.enroll(token, expectedDaemonID, expectedPublicKeyHex, deviceID, deviceName, devicePublicKeyHex, &identity)
}

func (m *Manager) enroll(token, expectedDaemonID, expectedPublicKeyHex, deviceID, deviceName, devicePublicKeyHex string, identity *ComputerIdentity) (*TrustedDevice, error) {
	token = strings.TrimSpace(token)
	deviceID = strings.TrimSpace(deviceID)
	deviceName = strings.TrimSpace(deviceName)
	devicePublicKeyHex = normalizeHex(devicePublicKeyHex)
	expectedDaemonID = normalizeHex(expectedDaemonID)
	expectedPublicKeyHex = normalizeHex(expectedPublicKeyHex)

	if token == "" || deviceID == "" || devicePublicKeyHex == "" {
		return nil, ErrInvalidPairingToken
	}
	if _, err := decodeFixedHex(devicePublicKeyHex, ed25519.PublicKeySize); err != nil {
		return nil, fmt.Errorf("invalid device public key: %w", err)
	}
	if expectedDaemonID != "" && expectedDaemonID != m.daemonID {
		return nil, ErrWrongDaemon
	}
	if expectedPublicKeyHex != "" && expectedPublicKeyHex != m.PublicKeyHex() {
		return nil, ErrWrongDaemon
	}
	var provenDaemonID, provenDaemonKey string
	if identity != nil {
		id, ok := VerifyComputerBinding(identity.DaemonPublicKeyHex, m.daemonID, deviceID, devicePublicKeyHex, identity.BindingHex)
		if !ok {
			return nil, ErrComputerIdentity
		}
		provenDaemonID, provenDaemonKey = id, normalizeHex(identity.DaemonPublicKeyHex)
	}

	// A computer that pairs again with a fresh invite replaces the key it had
	// here: its old key is revoked once the new one is saved (after the lock).
	replaced := false
	defer func() {
		if replaced {
			m.publishRevocation(deviceID)
		}
	}()
	m.mu.Lock()
	defer m.mu.Unlock()
	pairing, ok := m.pairings[token]
	if !ok {
		if device := m.repeatedEnrollmentLocked(token, deviceID, devicePublicKeyHex); device != nil {
			return device, nil
		}
		return nil, ErrInvalidPairingToken
	}
	if time.Now().After(pairing.ExpiresAt) {
		delete(m.pairings, token)
		if err := m.savePairingsLocked(); err != nil {
			return nil, err
		}
		return nil, ErrExpiredPairingToken
	}
	delete(m.pairings, token)
	if err := m.savePairingsLocked(); err != nil {
		return nil, err
	}

	now := time.Now().UTC()
	if deviceName == "" {
		deviceName = deviceID
	}
	if pairing.Kind == DeviceKindComputer && provenDaemonID == "" {
		// A computer pairs only with its identity (EnrollComputer).
		return nil, ErrComputerIdentity
	}
	existing, ok := m.devices[deviceID]
	if ok && existing.PublicKeyHex != devicePublicKeyHex {
		// The same Mewla computer, which forgot this one (its key is gone),
		// joins again with a fresh one-time invite and a new device key. Its
		// binding proves it is that computer; anyone else is refused.
		if existing.Kind != DeviceKindComputer || pairing.Kind != DeviceKindComputer {
			return nil, ErrDeviceKeyMismatch
		}
		if existing.DaemonPublicKeyHex != "" && existing.DaemonPublicKeyHex != provenDaemonKey {
			return nil, ErrDeviceKeyMismatch
		}
		replaced = true
	}

	if ok && existing.Kind != pairing.Kind {
		return nil, fmt.Errorf("device id already paired as a different kind")
	}
	device := &TrustedDevice{
		ID:                 deviceID,
		Name:               deviceName,
		PublicKeyHex:       devicePublicKeyHex,
		Kind:               pairing.Kind,
		AddedAt:            now,
		LastSeenAt:         now,
		DaemonID:           provenDaemonID,
		DaemonPublicKeyHex: provenDaemonKey,
		PairedBy:           pairing.By,
	}
	if existing != nil {
		device.AddedAt = existing.AddedAt
		if existing.Renamed {
			device.Name, device.Renamed = existing.Name, true
		}
	}
	// Paired again, whatever was held for undoing an earlier revoke of it is stale.
	delete(m.revoked, deviceID)
	// Paired again, it is no longer a removed device.
	m.removed = slices.DeleteFunc(m.removed, func(removed RemovedDevice) bool { return removed.ID == deviceID })
	nextDevices := make(map[string]*TrustedDevice, len(m.devices)+1)
	for id, existingDevice := range m.devices {
		nextDevices[id] = existingDevice
	}
	nextDevices[deviceID] = device
	persistence, err := m.saveDevicesSnapshotLocked(nextDevices)
	if persistence.Applied {
		m.devices = nextDevices
	}
	if err != nil {
		return nil, err
	}
	if !persistence.Applied {
		return nil, errors.New("trusted-device persistence did not apply")
	}
	m.spent[token] = spentPairing{
		deviceID:     deviceID,
		publicKeyHex: devicePublicKeyHex,
		expiresAt:    pairing.ExpiresAt,
	}
	// The device is trusted already; a failed write only costs a restart's
	// retry its answer, so it does not fail the pairing.
	if err := m.savePairingsLocked(); err != nil {
		logger.Warn("cannot keep the spent pairing token for retries", applog.Err(err))
	}

	_ = deviceaudit.Append(m.storageDir, deviceaudit.Entry{Event: deviceaudit.Paired, DeviceID: deviceID, Name: deviceName, By: pairing.By.Label(), Detail: device.Kind})

	copyDevice := *device
	return &copyDevice, nil
}

// repeatedEnrollmentLocked answers a retry of a token this same device key
// already consumed. Any other key, an expired token, or a device revoked
// since gets nothing, so /pair never reports trust it did not just grant.
func (m *Manager) repeatedEnrollmentLocked(token, deviceID, devicePublicKeyHex string) *TrustedDevice {
	spent, ok := m.spent[token]
	if !ok {
		return nil
	}
	if time.Now().After(spent.expiresAt) {
		delete(m.spent, token)
		return nil
	}
	if spent.deviceID != deviceID || spent.publicKeyHex != devicePublicKeyHex {
		return nil
	}
	current, ok := m.devices[deviceID]
	if !ok || current.PublicKeyHex != devicePublicKeyHex {
		return nil
	}
	copyDevice := *current
	return &copyDevice
}

// refusal is an authorization error that also says why the request was
// refused. It reads and matches (errors.Is) as the error it wraps, so the
// response a client sees does not change; RefusalReason is for the daemon's log.
type refusal struct {
	error
	reason string
	detail string
}

func (r refusal) Unwrap() error { return r.error }

func refuse(err error, reason, detail string) error {
	return refusal{error: err, reason: reason, detail: detail}
}

// RefusalReason names why VerifyAuthorization refused a request, from a fixed
// set: malformed-header, wrong-daemon, clock-skew, malformed-nonce,
// malformed-signature, replay, unknown-device, wrong-purpose, bad-device-key,
// bad-signature. The detail is safe to log (no header, nonce or signature).
func RefusalReason(err error) (reason, detail string) {
	var r refusal
	if errors.As(err, &r) {
		return r.reason, r.detail
	}
	return "", ""
}

// ClaimedDeviceID is the device a request says it is from, read without
// checking anything: for a log line about a refused request, never for trust.
func ClaimedDeviceID(headerValue string) string {
	deviceID, _, _, _, _, err := parseAuthorizationHeader(headerValue)
	if err != nil {
		return ""
	}
	return deviceID
}

// BindingCheck says whether a v2 header's binding names the way the request
// reached this daemon (the server's request host and TLS). Nil accepts no v2
// header: a signature that is not a request's (a Screen answer) is v1.
type BindingCheck func(binding string) bool

// VerifyAuthorization checks a device authorization. A v1 header (older apps)
// binds no host; a v2 header is accepted only where bound says its binding is
// this request's, so a host in the middle cannot hand it on to this daemon.
func (m *Manager) VerifyAuthorization(headerValue, purpose string, maxAge time.Duration, bound BindingCheck) (*TrustedDevice, error) {
	header, err := parseDeviceHeader(headerValue)
	if err != nil {
		return nil, refuse(ErrUnauthorized, "malformed-header", "")
	}
	deviceID, daemonID, timestamp, nonceHex, signatureHex := header.deviceID, header.daemonID, header.timestamp, header.nonceHex, header.signatureHex
	if header.bound && (bound == nil || !bound(header.binding)) {
		return nil, refuse(ErrUnauthorized, "wrong-host", header.binding)
	}
	if daemonID != m.daemonID {
		return nil, refuse(ErrWrongDaemon, "wrong-daemon", "")
	}

	timestampMillis, err := strconv.ParseInt(timestamp, 10, 64)
	if err != nil {
		return nil, refuse(ErrUnauthorized, "malformed-header", "timestamp")
	}
	timestampValue := time.UnixMilli(timestampMillis)
	now := time.Now()
	if maxAge <= 0 {
		maxAge = 5 * time.Minute
	}
	if timestampValue.Before(now.Add(-maxAge)) || timestampValue.After(now.Add(maxAge)) {
		// The device's clock against this computer's, to the second.
		return nil, refuse(ErrUnauthorized, "clock-skew", fmt.Sprintf("device clock %+ds from this computer's", int64(timestampValue.Sub(now).Seconds())))
	}
	if _, err := decodeFixedHex(nonceHex, 16); err != nil {
		return nil, refuse(ErrUnauthorized, "malformed-nonce", "")
	}
	signature, err := decodeFixedHex(signatureHex, ed25519.SignatureSize)
	if err != nil {
		return nil, refuse(ErrUnauthorized, "malformed-signature", "")
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	m.pruneExpiredLocked()
	if err := m.loadDevicesLocked(); err != nil {
		return nil, err
	}
	nonceKey := deviceID + ":" + nonceHex
	if used, seen := m.usedNonces[nonceKey]; seen {
		// How long ago the same request was first accepted tells a client
		// that resent it after a lost response (moments) from an attacker
		// replaying a capture (much later).
		return nil, refuse(ErrReplayDetected, "replay", "first accepted "+now.Sub(used.firstUsed).Round(time.Millisecond).String()+" ago")
	}

	device, ok := m.devices[deviceID]
	if !ok {
		return nil, refuse(ErrUnknownDevice, "unknown-device", "")
	}
	if (device.Kind == DeviceKindComputer) != (strings.TrimSpace(purpose) == ComputerPurpose) {
		return nil, refuse(ErrUnauthorized, "wrong-purpose", "")
	}
	publicKeyBytes, err := decodeFixedHex(device.PublicKeyHex, ed25519.PublicKeySize)
	if err != nil {
		return nil, refuse(ErrUnauthorized, "bad-device-key", "")
	}

	payload := BuildSignaturePayload(purpose, daemonID, deviceID, timestamp, nonceHex)
	if header.bound {
		payload = BuildBoundSignaturePayload(purpose, daemonID, deviceID, timestamp, nonceHex, header.binding)
	}
	if !ed25519.Verify(ed25519.PublicKey(publicKeyBytes), payload, signature) {
		return nil, refuse(ErrUnauthorized, "bad-signature", "")
	}

	// The nonce is durable before the request is accepted: it is written in
	// the same atomic replacement as LastSeenAt, and a failed write refuses.
	m.usedNonces[nonceKey] = usedNonce{firstUsed: now.UTC(), expiresAt: timestampValue.Add(maxAge).UTC()}
	device.LastSeenAt = now.UTC()
	if err := m.saveDevicesLocked(); err != nil {
		return nil, err
	}

	copyDevice := *device
	return &copyDevice, nil
}

func BuildSignaturePayload(purpose, daemonID, deviceID, timestamp, nonceHex string) []byte {
	return []byte(strings.Join([]string{
		strings.TrimSpace(purpose),
		normalizeHex(daemonID),
		strings.TrimSpace(deviceID),
		strings.TrimSpace(timestamp),
		normalizeHex(nonceHex),
	}, "\n"))
}

// ScreenDTLSPurpose is what a Screen viewer and its computer sign to bind the
// video's DTLS certificates to themselves: the sha256 of the fingerprints
// (screencast.Fingerprints), one a line.
func ScreenDTLSPurpose(fingerprints []string) string {
	sum := sha256.Sum256([]byte(strings.Join(fingerprints, "\n")))
	return "mewla-screen-dtls:sha256=" + hex.EncodeToString(sum[:])
}

func DeviceRevokePurpose(deviceID string) string {
	target := sha256.Sum256([]byte(strings.TrimSpace(deviceID)))
	return "mewla-device-admin:revoke:DELETE:/devices:sha256=" +
		hex.EncodeToString(target[:])
}

// DeviceRenamePurpose binds a rename to the exact device and name, since the
// signature covers the purpose and not the request body.
func DeviceRenamePurpose(deviceID, name string) string {
	target := sha256.Sum256([]byte(strings.TrimSpace(deviceID) + "\x00" + name))
	return "mewla-device-admin:rename:PUT:/devices:sha256=" +
		hex.EncodeToString(target[:])
}

// DeviceForgetPurpose is the signed purpose of clearing a removed device's
// record from the list. It cannot revoke a device that is paired.
func DeviceForgetPurpose(deviceID string) string {
	target := sha256.Sum256([]byte(strings.TrimSpace(deviceID)))
	return "mewla-device-admin:forget:DELETE:/devices:sha256=" +
		hex.EncodeToString(target[:])
}

// DeviceRestorePurpose is the signed purpose of the Undo of a revoke.
func DeviceRestorePurpose(deviceID string) string {
	target := sha256.Sum256([]byte(strings.TrimSpace(deviceID)))
	return "mewla-device-admin:restore:POST:/devices:sha256=" +
		hex.EncodeToString(target[:])
}

func BuildServerAssertionPayload(purpose, daemonID, timestamp, nonceHex string) []byte {
	return []byte(strings.Join([]string{
		strings.TrimSpace(purpose),
		normalizeHex(daemonID),
		strings.TrimSpace(timestamp),
		normalizeHex(nonceHex),
	}, "\n"))
}

func (m *Manager) CreateServerAssertion(purpose string) (ServerAssertion, error) {
	timestamp := time.Now().UTC().Format(time.RFC3339)
	nonceHex, err := randomHex(16)
	if err != nil {
		return ServerAssertion{}, err
	}

	signature := ed25519.Sign(
		m.privateKey,
		BuildServerAssertionPayload(purpose, m.daemonID, timestamp, nonceHex),
	)

	return ServerAssertion{
		Timestamp:    timestamp,
		NonceHex:     nonceHex,
		SignatureHex: hex.EncodeToString(signature),
	}, nil
}

// ChallengePurpose is one of the fixed purposes the daemon signs a
// caller-chosen challenge under. A caller picks only the 16-byte challenge,
// which takes the nonce slot, never the purpose: so a challenge answered for
// one (the unauthenticated /health) never passes as another (/pair), and a
// recorded answer is useless against a fresh challenge.
type ChallengePurpose string

const (
	// HealthChallengePurpose answers /health?challenge=, for anyone.
	HealthChallengePurpose ChallengePurpose = "mewla-health-challenge"
	// PairChallengePurpose answers a /pair that sent a challenge: only a
	// request with a good one-time code gets it.
	PairChallengePurpose ChallengePurpose = "mewla-pair-challenge"
	// ProbeChallengePurpose answers a paired device's /auth-check; the
	// challenge is the nonce of the device's own signed request.
	ProbeChallengePurpose ChallengePurpose = "mewla-probe-challenge"
	// ConnectProofPurpose is the first frame on a paired device's socket; the
	// challenge is the nonce of the device's own signed connect.
	ConnectProofPurpose ChallengePurpose = "mewla-connect-proof"
	// ComputerHelloPurpose answers the hello of another Mewla computer that
	// dialled this one; the challenge is the nonce it chose.
	ComputerHelloPurpose ChallengePurpose = "mewla-computer-hello-challenge"
	// ComputerDirectPurpose signs where a computer listens on its local network
	// and its transport key, for one other computer (computers/direct.go).
	ComputerDirectPurpose ChallengePurpose = "mewla-computer-direct"
	// ComputerLanePurpose signs either end's part in opening a direct lane.
	ComputerLanePurpose ChallengePurpose = "mewla-computer-lane"
)

// CreateChallengeAssertion proves this daemon is alive and holds its identity
// key right now, for the caller that chose challengeHex (/health).
func (m *Manager) CreateChallengeAssertion(challengeHex string) (ServerAssertion, error) {
	return m.CreateChallengeAssertionFor(HealthChallengePurpose, challengeHex)
}

// CreateChallengeAssertionFor signs challengeHex under one fixed purpose.
func (m *Manager) CreateChallengeAssertionFor(purpose ChallengePurpose, challengeHex string) (ServerAssertion, error) {
	challengeHex = normalizeHex(challengeHex)
	if _, err := decodeFixedHex(challengeHex, 16); err != nil {
		return ServerAssertion{}, fmt.Errorf("challenge must be 16 bytes of hex")
	}
	timestamp := time.Now().UTC().Format(time.RFC3339)
	signature := ed25519.Sign(
		m.privateKey,
		BuildServerAssertionPayload(string(purpose), m.daemonID, timestamp, challengeHex),
	)
	return ServerAssertion{
		Timestamp:    timestamp,
		NonceHex:     challengeHex,
		SignatureHex: hex.EncodeToString(signature),
	}, nil
}

// VerifyChallengeAssertion accepts a /health response only if it answers
// challengeHex and is signed by the pinned daemon key.
func VerifyChallengeAssertion(publicKeyHex, challengeHex string, assertion ServerAssertion) bool {
	return VerifyChallengeAssertionFor(publicKeyHex, HealthChallengePurpose, challengeHex, assertion)
}

// VerifyChallengeAssertionFor accepts an answer to challengeHex under purpose,
// signed by the pinned daemon key.
func VerifyChallengeAssertionFor(publicKeyHex string, purpose ChallengePurpose, challengeHex string, assertion ServerAssertion) bool {
	challengeHex = normalizeHex(challengeHex)
	if _, err := decodeFixedHex(challengeHex, 16); err != nil {
		return false
	}
	if normalizeHex(assertion.NonceHex) != challengeHex {
		return false
	}
	return VerifyServerAssertion(publicKeyHex, string(purpose), assertion)
}

// AuthorizationNonce is the nonce of a device authorization header, the
// device's own challenge for the daemon's proof. Read it only from a header
// VerifyAuthorization accepted.
func AuthorizationNonce(headerValue string) string {
	_, _, _, nonceHex, _, err := parseAuthorizationHeader(headerValue)
	if err != nil {
		return ""
	}
	return nonceHex
}

// CreateComputerInviteSignature signs a domain-separated computer invite with
// the daemon identity, so an invite cannot be confused with any other signed
// daemon payload.
func (m *Manager) CreateComputerInviteSignature(payload []byte) string {
	message := append([]byte(computerInviteSignatureDomain), payload...)
	return hex.EncodeToString(ed25519.Sign(m.privateKey, message))
}

// VerifyComputerInviteSignature checks an invite signed by the daemon whose
// Ed25519 public key is publicKeyHex.
func VerifyComputerInviteSignature(publicKeyHex string, payload []byte, signatureHex string) bool {
	publicKey, err := decodeFixedHex(normalizeHex(publicKeyHex), ed25519.PublicKeySize)
	if err != nil {
		return false
	}
	signature, err := decodeFixedHex(normalizeHex(signatureHex), ed25519.SignatureSize)
	if err != nil {
		return false
	}
	message := append([]byte(computerInviteSignatureDomain), payload...)
	return ed25519.Verify(ed25519.PublicKey(publicKey), message, signature)
}

// VerifyServerAssertion checks a daemon response assertion against the
// daemon public key the caller pinned.
func VerifyServerAssertion(publicKeyHex, purpose string, assertion ServerAssertion) bool {
	publicKey, err := decodeFixedHex(normalizeHex(publicKeyHex), ed25519.PublicKeySize)
	if err != nil {
		return false
	}
	signature, err := decodeFixedHex(normalizeHex(assertion.SignatureHex), ed25519.SignatureSize)
	if err != nil {
		return false
	}
	sum := sha256.Sum256(publicKey)
	daemonID := hex.EncodeToString(sum[:])
	payload := BuildServerAssertionPayload(purpose, daemonID, assertion.Timestamp, assertion.NonceHex)
	return ed25519.Verify(ed25519.PublicKey(publicKey), payload, signature)
}

// CreateLinkSignature signs a domain-separated Mewla Relay control-plane
// payload with the daemon identity. The Link transport key is separate; this
// signature binds route and transport metadata back to the existing daemon
// trust anchor.
func (m *Manager) CreateLinkSignature(payload []byte) string {
	signature := ed25519.Sign(m.privateKey, linkSignaturePayload(payload))
	return hex.EncodeToString(signature)
}

func VerifyLinkSignature(publicKeyHex string, payload []byte, signatureHex string) bool {
	publicKey, err := decodeFixedHex(publicKeyHex, ed25519.PublicKeySize)
	if err != nil {
		return false
	}
	signature, err := decodeFixedHex(signatureHex, ed25519.SignatureSize)
	if err != nil {
		return false
	}
	return ed25519.Verify(
		ed25519.PublicKey(publicKey),
		linkSignaturePayload(payload),
		signature,
	)
}

func (m *Manager) CreateLinkPairingSignature(payload []byte) string {
	signature := ed25519.Sign(m.privateKey, linkPairingSignaturePayload(payload))
	return hex.EncodeToString(signature)
}

func VerifyLinkPairingSignature(publicKeyHex string, payload []byte, signatureHex string) bool {
	publicKey, err := decodeFixedHex(publicKeyHex, ed25519.PublicKeySize)
	if err != nil {
		return false
	}
	signature, err := decodeFixedHex(signatureHex, ed25519.SignatureSize)
	if err != nil {
		return false
	}
	return ed25519.Verify(
		ed25519.PublicKey(publicKey),
		linkPairingSignaturePayload(payload),
		signature,
	)
}

// CreateSessionFileCapabilitySignature signs a narrowly scoped, short-lived
// Session file read capability with the existing daemon trust anchor.
func (m *Manager) CreateSessionFileCapabilitySignature(payload []byte) string {
	signature := ed25519.Sign(
		m.privateKey,
		sessionFileCapabilitySignaturePayload(payload),
	)
	return hex.EncodeToString(signature)
}

// VerifySessionFileCapabilitySignature verifies both the daemon signature and
// that the device to which the capability was issued remains enrolled.
func (m *Manager) VerifySessionFileCapabilitySignature(
	deviceID string,
	payload []byte,
	signatureHex string,
) error {
	signature, err := decodeFixedHex(signatureHex, ed25519.SignatureSize)
	if err != nil {
		return ErrUnauthorized
	}

	normalizedDeviceID := strings.TrimSpace(deviceID)
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.loadDevicesLocked(); err != nil {
		return err
	}
	if _, exists := m.devices[normalizedDeviceID]; !exists {
		return ErrUnknownDevice
	}
	if !ed25519.Verify(
		m.publicKey,
		sessionFileCapabilitySignaturePayload(payload),
		signature,
	) {
		return ErrUnauthorized
	}
	return nil
}

func linkSignaturePayload(payload []byte) []byte {
	const domain = "mewla-link-control-v1\x00"
	signed := make([]byte, 0, len(domain)+len(payload))
	signed = append(signed, domain...)
	signed = append(signed, payload...)
	return signed
}

// CreateLinkRouteSignature signs this computer's Mewla Relay route for a paired
// app (link.RouteBindingPayload) with the daemon identity the app pinned.
func (m *Manager) CreateLinkRouteSignature(payload []byte) string {
	return hex.EncodeToString(ed25519.Sign(m.privateKey, linkRouteSignaturePayload(payload)))
}

func VerifyLinkRouteSignature(publicKeyHex string, payload []byte, signatureHex string) bool {
	publicKey, err := decodeFixedHex(publicKeyHex, ed25519.PublicKeySize)
	if err != nil {
		return false
	}
	signature, err := decodeFixedHex(signatureHex, ed25519.SignatureSize)
	if err != nil {
		return false
	}
	return ed25519.Verify(ed25519.PublicKey(publicKey), linkRouteSignaturePayload(payload), signature)
}

// CreateTransportKeySignature signs this computer's transport key for a paired
// app (link.TransportKeyBindingPayload) with the daemon identity the app pinned.
func (m *Manager) CreateTransportKeySignature(payload []byte) string {
	return hex.EncodeToString(ed25519.Sign(m.privateKey, transportKeySignaturePayload(payload)))
}

func VerifyTransportKeySignature(publicKeyHex string, payload []byte, signatureHex string) bool {
	publicKey, err := decodeFixedHex(publicKeyHex, ed25519.PublicKeySize)
	if err != nil {
		return false
	}
	signature, err := decodeFixedHex(signatureHex, ed25519.SignatureSize)
	if err != nil {
		return false
	}
	return ed25519.Verify(ed25519.PublicKey(publicKey), transportKeySignaturePayload(payload), signature)
}

func transportKeySignaturePayload(payload []byte) []byte {
	return append([]byte("mewla-transport-key-v1\x00"), payload...)
}

func linkRouteSignaturePayload(payload []byte) []byte {
	const domain = "mewla-link-route-v1\x00"
	signed := make([]byte, 0, len(domain)+len(payload))
	signed = append(signed, domain...)
	signed = append(signed, payload...)
	return signed
}

func linkPairingSignaturePayload(payload []byte) []byte {
	const domain = "mewla-link-pairing-v2\x00"
	signed := make([]byte, 0, len(domain)+len(payload))
	signed = append(signed, domain...)
	signed = append(signed, payload...)
	return signed
}

// CreateSessionPageSignature signs a Session page grant (server/session_page.go): a page's
// URL names its folder, device and expiry under this daemon's key, so it needs no state here.
func (m *Manager) CreateSessionPageSignature(payload []byte) string {
	return hex.EncodeToString(ed25519.Sign(m.privateKey, sessionPageSignaturePayload(payload)))
}

// VerifySessionPageSignature verifies the daemon's signature of a page grant and that the
// device it was issued to is still paired.
func (m *Manager) VerifySessionPageSignature(deviceID string, payload []byte, signatureHex string) error {
	signature, err := decodeFixedHex(signatureHex, ed25519.SignatureSize)
	if err != nil {
		return ErrUnauthorized
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.loadDevicesLocked(); err != nil {
		return err
	}
	if _, exists := m.devices[strings.TrimSpace(deviceID)]; !exists {
		return ErrUnknownDevice
	}
	if !ed25519.Verify(m.publicKey, sessionPageSignaturePayload(payload), signature) {
		return ErrUnauthorized
	}
	return nil
}

func sessionPageSignaturePayload(payload []byte) []byte {
	const domain = "mewla-session-page-grant-v1\x00"
	signed := make([]byte, 0, len(domain)+len(payload))
	signed = append(signed, domain...)
	signed = append(signed, payload...)
	return signed
}

func sessionFileCapabilitySignaturePayload(payload []byte) []byte {
	const domain = "mewla-session-file-capability-v1\x00"
	signed := make([]byte, 0, len(domain)+len(payload))
	signed = append(signed, domain...)
	signed = append(signed, payload...)
	return signed
}

func (m *Manager) loadOrCreateIdentity() error {
	value, err := os.ReadFile(m.identityPath)
	if err == nil {
		var persisted persistedIdentity
		if err := json.Unmarshal(value, &persisted); err != nil {
			return fmt.Errorf("decode daemon identity: %w", err)
		}
		privateKeyBytes, err := decodeFixedHex(persisted.PrivateKeyHex, ed25519.PrivateKeySize)
		if err != nil {
			return fmt.Errorf("parse daemon identity: %w", err)
		}
		m.privateKey = ed25519.PrivateKey(privateKeyBytes)
		m.publicKey = m.privateKey.Public().(ed25519.PublicKey)
		m.daemonID = fingerprintHex(m.publicKey)
		return nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("read daemon identity: %w", err)
	}

	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return fmt.Errorf("generate daemon identity: %w", err)
	}
	m.privateKey = privateKey
	m.publicKey = publicKey
	m.daemonID = fingerprintHex(publicKey)

	payload, err := json.MarshalIndent(persistedIdentity{
		PrivateKeyHex: hex.EncodeToString(privateKey),
	}, "", "  ")
	if err != nil {
		return fmt.Errorf("encode daemon identity: %w", err)
	}
	_, err = m.writeFile(m.identityPath, payload, 0o600)
	return err
}

func (m *Manager) loadDevices() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.loadDevicesLocked()
}

func (m *Manager) loadDevicesLocked() error {
	value, err := os.ReadFile(m.devicesPath)
	if err == nil {
		var persisted persistedDevices
		if err := json.Unmarshal(value, &persisted); err != nil {
			return fmt.Errorf("decode trusted devices: %w", err)
		}
		m.devices = make(map[string]*TrustedDevice)
		for _, device := range persisted.Devices {
			if device == nil || strings.TrimSpace(device.ID) == "" {
				continue
			}
			copyDevice := *device
			copyDevice.PublicKeyHex = normalizeHex(copyDevice.PublicKeyHex)
			m.devices[copyDevice.ID] = &copyDevice
		}
		m.mergeUsedNoncesLocked(persisted.UsedNonces)
		m.removed = persisted.Removed
		return nil
	}
	if errors.Is(err, os.ErrNotExist) {
		m.devices = make(map[string]*TrustedDevice)
		return nil
	}
	return fmt.Errorf("read trusted devices: %w", err)
}

func (m *Manager) saveDevicesLocked() error {
	_, err := m.saveDevicesSnapshotLocked(m.devices)
	return err
}

func (m *Manager) saveDevicesSnapshotLocked(
	snapshot map[string]*TrustedDevice,
) (PersistenceResult, error) {
	devices := make([]*TrustedDevice, 0, len(snapshot))
	for _, device := range snapshot {
		copyDevice := *device
		devices = append(devices, &copyDevice)
	}
	sort.Slice(devices, func(left, right int) bool {
		return devices[left].ID < devices[right].ID
	})
	// Another process (a CLI revoke) may have written since this one read:
	// keep every nonce either side accepted.
	if value, err := os.ReadFile(m.devicesPath); err == nil {
		var onDisk persistedDevices
		if json.Unmarshal(value, &onDisk) == nil {
			m.mergeUsedNoncesLocked(onDisk.UsedNonces)
			m.mergeRemovedLocked(onDisk.Removed, snapshot)
		}
	}
	now := time.Now().UTC()
	nonces := make([]persistedNonce, 0, len(m.usedNonces))
	for key, used := range m.usedNonces {
		if now.After(used.expiresAt) {
			delete(m.usedNonces, key)
			continue
		}
		nonces = append(nonces, persistedNonce{Key: key, FirstUsed: used.firstUsed, ExpiresAt: used.expiresAt})
	}
	sort.Slice(nonces, func(left, right int) bool { return nonces[left].Key < nonces[right].Key })
	payload, err := json.MarshalIndent(persistedDevices{Devices: devices, Removed: m.removed, UsedNonces: nonces}, "", "  ")
	if err != nil {
		return PersistenceResult{}, fmt.Errorf("encode trusted devices: %w", err)
	}
	return m.writeFile(m.devicesPath, payload, 0o600)
}

// mergeRemovedLocked adds what another process (a CLI revoke) recorded, unless
// that device is trusted again or the record is already here, and keeps the
// newest removedKeep.
func (m *Manager) mergeRemovedLocked(persisted []RemovedDevice, trustedNow map[string]*TrustedDevice) {
	for _, removed := range persisted {
		if _, trusted := trustedNow[removed.ID]; trusted || m.forgetting[removed.ID] {
			continue
		}
		known := slices.ContainsFunc(m.removed, func(have RemovedDevice) bool {
			return have.ID == removed.ID && have.RemovedAt.Equal(removed.RemovedAt)
		})
		if !known {
			m.removed = append(m.removed, removed)
		}
	}
	sort.SliceStable(m.removed, func(i, j int) bool { return m.removed[i].RemovedAt.Before(m.removed[j].RemovedAt) })
	if len(m.removed) > removedKeep {
		m.removed = append([]RemovedDevice(nil), m.removed[len(m.removed)-removedKeep:]...)
	}
}

// mergeUsedNoncesLocked adds persisted, unexpired nonces to the in-memory
// replay record; a nonce already known keeps its first use.
func (m *Manager) mergeUsedNoncesLocked(persisted []persistedNonce) {
	now := time.Now().UTC()
	for _, nonce := range persisted {
		if nonce.Key == "" || now.After(nonce.ExpiresAt) {
			continue
		}
		if _, known := m.usedNonces[nonce.Key]; !known {
			m.usedNonces[nonce.Key] = usedNonce{firstUsed: nonce.FirstUsed.UTC(), expiresAt: nonce.ExpiresAt.UTC()}
		}
	}
}

func (m *Manager) loadPairings() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.loadPairingsLocked()
}

func (m *Manager) loadPairingsLocked() error {
	value, err := os.ReadFile(m.pairingsPath)
	if err == nil {
		var persisted persistedPairings
		if err := json.Unmarshal(value, &persisted); err != nil {
			return fmt.Errorf("decode pairing tokens: %w", err)
		}

		m.pairings = make(map[string]PairingToken)
		for _, pairing := range persisted.Pairings {
			pairing.Value = strings.TrimSpace(pairing.Value)
			if pairing.Value == "" {
				continue
			}
			pairing.ExpiresAt = pairing.ExpiresAt.UTC()
			m.pairings[pairing.Value] = pairing
		}
		m.spent = make(map[string]spentPairing)
		for _, spent := range persisted.Spent {
			if spent.Token == "" || time.Now().After(spent.ExpiresAt) {
				continue
			}
			m.spent[spent.Token] = spentPairing{deviceID: spent.DeviceID, publicKeyHex: spent.PublicKeyHex, expiresAt: spent.ExpiresAt.UTC()}
		}
		return nil
	}
	if errors.Is(err, os.ErrNotExist) {
		m.pairings = make(map[string]PairingToken)
		return nil
	}
	return fmt.Errorf("read pairing tokens: %w", err)
}

func (m *Manager) savePairingsLocked() error {
	pairings := make([]PairingToken, 0, len(m.pairings))
	for _, pairing := range m.pairings {
		copyPairing := pairing
		copyPairing.Value = strings.TrimSpace(copyPairing.Value)
		copyPairing.ExpiresAt = copyPairing.ExpiresAt.UTC()
		if copyPairing.Value == "" {
			continue
		}
		pairings = append(pairings, copyPairing)
	}
	sort.Slice(pairings, func(left, right int) bool {
		return pairings[left].Value < pairings[right].Value
	})

	spent := make([]persistedSpent, 0, len(m.spent))
	for token, record := range m.spent {
		spent = append(spent, persistedSpent{Token: token, DeviceID: record.deviceID, PublicKeyHex: record.publicKeyHex, ExpiresAt: record.expiresAt.UTC()})
	}
	sort.Slice(spent, func(left, right int) bool { return spent[left].Token < spent[right].Token })
	payload, err := json.MarshalIndent(persistedPairings{Pairings: pairings, Spent: spent}, "", "  ")
	if err != nil {
		return fmt.Errorf("encode pairing tokens: %w", err)
	}
	_, err = m.writeFile(m.pairingsPath, payload, 0o600)
	return err
}

func (m *Manager) pruneExpiredLocked() {
	now := time.Now().UTC()
	for token, pairing := range m.pairings {
		if now.After(pairing.ExpiresAt) {
			delete(m.pairings, token)
		}
	}
	for token, spent := range m.spent {
		if now.After(spent.expiresAt) {
			delete(m.spent, token)
		}
	}
	for nonceKey, used := range m.usedNonces {
		if now.After(used.expiresAt) {
			delete(m.usedNonces, nonceKey)
		}
	}
}

func parseAuthorizationHeader(value string) (deviceID, daemonID, timestamp, nonceHex, signatureHex string, err error) {
	header, err := parseDeviceHeader(value)
	return header.deviceID, header.daemonID, header.timestamp, header.nonceHex, header.signatureHex, err
}

// deviceHeader is a parsed device authorization: v1 signs purpose, daemon,
// device, time and nonce; v2 signs the same and the binding, the host (or the
// pinned transport key) the app made it for (BuildBoundSignaturePayload).
type deviceHeader struct {
	deviceID, daemonID, timestamp, nonceHex, signatureHex string
	binding                                               string
	bound                                                 bool
}

func parseDeviceHeader(value string) (deviceHeader, error) {
	token := strings.TrimSpace(value)
	if !strings.HasPrefix(token, AuthorizationHeaderPrefix) {
		return deviceHeader{}, ErrUnauthorized
	}
	parts := strings.Split(strings.TrimSpace(strings.TrimPrefix(token, AuthorizationHeaderPrefix)), ":")
	switch {
	case len(parts) == 6 && parts[0] == "v1":
		return deviceHeader{deviceID: strings.TrimSpace(parts[1]), daemonID: normalizeHex(parts[2]), timestamp: strings.TrimSpace(parts[3]), nonceHex: normalizeHex(parts[4]), signatureHex: normalizeHex(parts[5])}, nil
	case len(parts) == 7 && parts[0] == "v2":
		decoded, err := base64.RawURLEncoding.DecodeString(parts[5])
		if err != nil || !ValidBinding(string(decoded)) {
			return deviceHeader{}, ErrUnauthorized
		}
		return deviceHeader{deviceID: strings.TrimSpace(parts[1]), daemonID: normalizeHex(parts[2]), timestamp: strings.TrimSpace(parts[3]), nonceHex: normalizeHex(parts[4]), signatureHex: normalizeHex(parts[6]), binding: string(decoded), bound: true}, nil
	}
	return deviceHeader{}, ErrUnauthorized
}

// ValidBinding is the binding grammar both sides keep to (client/core
// deviceAuthContract.ts deviceBinding): "pin:" and the 64-hex transport pin,
// or "host:" and a lowercase hostname or IP (no port, no brackets). Nothing
// else, so no control character or separator can reshape the signed lines.
func ValidBinding(binding string) bool {
	if pin, ok := strings.CutPrefix(binding, "pin:"); ok {
		if len(pin) != 64 {
			return false
		}
		for _, char := range pin {
			if !(char >= 'a' && char <= 'f' || char >= '0' && char <= '9') {
				return false
			}
		}
		return true
	}
	host, ok := strings.CutPrefix(binding, "host:")
	if !ok || host == "" || len(host) > 253 {
		return false
	}
	for _, char := range host {
		if !(char >= 'a' && char <= 'z' || char >= '0' && char <= '9' || char == '.' || char == '-' || char == ':') {
			return false
		}
	}
	// A colon only in an IPv6 address: never a port.
	if strings.Contains(host, ":") {
		ip := net.ParseIP(host)
		return ip != nil && ip.To4() == nil
	}
	return true
}

// BuildBoundSignaturePayload is what a v2 device header signs. Its first line
// is no purpose, so a v1 signature never reads as a v2 one or back.
func BuildBoundSignaturePayload(purpose, daemonID, deviceID, timestamp, nonceHex, binding string) []byte {
	return []byte(strings.Join([]string{
		"mewla-device-v2",
		strings.TrimSpace(purpose),
		normalizeHex(daemonID),
		strings.TrimSpace(deviceID),
		strings.TrimSpace(timestamp),
		normalizeHex(nonceHex),
		binding,
	}, "\n"))
}

func fingerprintHex(value []byte) string {
	sum := sha256.Sum256(value)
	return hex.EncodeToString(sum[:])
}

func normalizeHex(value string) string {
	return strings.ToLower(strings.TrimSpace(value))
}

func randomHex(size int) (string, error) {
	buf := make([]byte, size)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("read random bytes: %w", err)
	}
	return hex.EncodeToString(buf), nil
}

func decodeFixedHex(value string, wantBytes int) ([]byte, error) {
	decoded, err := hex.DecodeString(normalizeHex(value))
	if err != nil {
		return nil, err
	}
	if len(decoded) != wantBytes {
		return nil, fmt.Errorf("expected %d bytes, got %d", wantBytes, len(decoded))
	}
	return decoded, nil
}

func writeFileAtomic(
	path string,
	data []byte,
	perm os.FileMode,
) (PersistenceResult, error) {
	return writeFileAtomicWithParentSync(
		path,
		data,
		perm,
		platform.SyncOpenDir,
	)
}

func writeFileAtomicWithParentSync(
	path string,
	data []byte,
	perm os.FileMode,
	syncParent func(parent *os.File) error,
) (PersistenceResult, error) {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return PersistenceResult{}, fmt.Errorf("create parent dir: %w", err)
	}
	parent, err := os.Open(dir)
	if err != nil {
		return PersistenceResult{}, fmt.Errorf("open parent directory: %w", err)
	}
	defer parent.Close()
	if err := syncParent(parent); err != nil {
		return PersistenceResult{}, fmt.Errorf(
			"preflight parent directory sync: %w",
			err,
		)
	}
	err = atomicfile.WriteOptions(path, data, perm, atomicfile.Options{
		SyncDir: func(string) error { return syncParent(parent) },
	})
	if errors.Is(err, atomicfile.ErrDirSync) {
		return PersistenceResult{Applied: true}, fmt.Errorf(
			"sync parent directory after replacement: %w",
			err,
		)
	}
	if err != nil {
		return PersistenceResult{}, fmt.Errorf("replace persisted file: %w", err)
	}
	return PersistenceResult{Applied: true, Durable: true}, nil
}

// CreateComputerBinding signs, with this daemon's identity, that deviceID with
// devicePublicKeyHex is this computer's key on the computer serverDaemonID.
// It is static: only the holder of the device key can use the channel it
// binds, so a copy of it proves nothing to anyone else.
func (m *Manager) CreateComputerBinding(serverDaemonID, deviceID, devicePublicKeyHex string) string {
	return hex.EncodeToString(ed25519.Sign(m.privateKey, computerBindingPayload(serverDaemonID, deviceID, devicePublicKeyHex)))
}

// VerifyComputerBinding checks a binding and answers the daemon id it proves:
// the device id must be "computer-" + the first 16 of that id.
func VerifyComputerBinding(daemonPublicKeyHex, serverDaemonID, deviceID, devicePublicKeyHex, bindingHex string) (string, bool) {
	publicKey, err := decodeFixedHex(normalizeHex(daemonPublicKeyHex), ed25519.PublicKeySize)
	if err != nil {
		return "", false
	}
	signature, err := decodeFixedHex(normalizeHex(bindingHex), ed25519.SignatureSize)
	if err != nil {
		return "", false
	}
	sum := sha256.Sum256(publicKey)
	daemonID := hex.EncodeToString(sum[:])
	if strings.TrimSpace(deviceID) != "computer-"+daemonID[:16] {
		return "", false
	}
	if !ed25519.Verify(ed25519.PublicKey(publicKey), computerBindingPayload(serverDaemonID, deviceID, devicePublicKeyHex), signature) {
		return "", false
	}
	return daemonID, true
}

func computerBindingPayload(serverDaemonID, deviceID, devicePublicKeyHex string) []byte {
	return []byte(computerBindingDomain + normalizeHex(serverDaemonID) + "\x00" + strings.TrimSpace(deviceID) + "\x00" + normalizeHex(devicePublicKeyHex))
}

// PinComputerIdentity records the proven identity of a computer-kind device
// paired before bindings existed, the first time it proves one; a device
// already pinned keeps its identity and a different one is refused.
func (m *Manager) PinComputerIdentity(deviceID, daemonID, daemonPublicKeyHex string) error {
	daemonPublicKeyHex = normalizeHex(daemonPublicKeyHex)
	m.mu.Lock()
	defer m.mu.Unlock()
	device, ok := m.devices[deviceID]
	if !ok || device.Kind != DeviceKindComputer {
		return ErrComputerIdentity
	}
	if device.DaemonPublicKeyHex != "" {
		if device.DaemonPublicKeyHex != daemonPublicKeyHex {
			return ErrComputerIdentity
		}
		return nil
	}
	next := make(map[string]*TrustedDevice, len(m.devices))
	for id, d := range m.devices {
		next[id] = d
	}
	pinned := *device
	pinned.DaemonID, pinned.DaemonPublicKeyHex = daemonID, daemonPublicKeyHex
	next[deviceID] = &pinned
	persistence, err := m.saveDevicesSnapshotLocked(next)
	if persistence.Applied {
		m.devices = next
	}
	return err
}

// Device is the trusted device deviceID, or false.
func (m *Manager) Device(deviceID string) (TrustedDevice, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	device, ok := m.devices[deviceID]
	if !ok || device == nil {
		return TrustedDevice{}, false
	}
	return *device, true
}
