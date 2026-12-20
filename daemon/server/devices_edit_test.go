package server

import (
	"crypto/ed25519"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/daoleno/mewla/daemon/actor"
	"github.com/daoleno/mewla/daemon/auth"
	"github.com/daoleno/mewla/daemon/deviceaudit"
)

func listBody(t *testing.T, manager *auth.Manager, handler http.Handler, key ed25519.PrivateKey) (devices []map[string]any, removed []map[string]any) {
	t.Helper()
	response := deviceRequest(t, handler, http.MethodGet, "", deviceAdminAuthorization(t, key, manager.DaemonID(), "device-admin", auth.DeviceListPurpose))
	if response.Code != http.StatusOK {
		t.Fatalf("list status=%d body=%q", response.Code, response.Body.String())
	}
	var body struct {
		Devices []map[string]any `json:"devices"`
		Removed []map[string]any `json:"removed"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	return body.Devices, body.Removed
}

// A rename is signed for the exact device and name: another name, or another
// device, cannot ride on it. The name is kept clean, and a pairing of the same
// device id later does not take it back.
func TestDeviceRenameIsBoundToItsNameAndKept(t *testing.T) {
	manager, handler, key := deviceAdminFixture(t)
	sign := func(purpose string) string {
		return deviceAdminAuthorization(t, key, manager.DaemonID(), "device-admin", purpose)
	}
	swapped := deviceRequest(t, handler, http.MethodPut, `{"device_id":"device-b","name":"Mallory"}`, sign(auth.DeviceRenamePurpose("device-b", "Kitchen iPad")))
	if swapped.Code != http.StatusUnauthorized {
		t.Fatalf("a rename signed for another name: status=%d", swapped.Code)
	}
	otherDevice := deviceRequest(t, handler, http.MethodPut, `{"device_id":"device-c","name":"Kitchen iPad"}`, sign(auth.DeviceRenamePurpose("device-b", "Kitchen iPad")))
	if otherDevice.Code != http.StatusUnauthorized {
		t.Fatalf("a rename signed for another device: status=%d", otherDevice.Code)
	}
	empty := deviceRequest(t, handler, http.MethodPut, `{"device_id":"device-b","name":" \u200b\n "}`, sign(auth.DeviceRenamePurpose("device-b", " \u200b\n ")))
	assertDeviceAPIError(t, empty, http.StatusBadRequest, "invalid_name")
	missing := deviceRequest(t, handler, http.MethodPut, `{"device_id":"nobody","name":"X"}`, sign(auth.DeviceRenamePurpose("nobody", "X")))
	assertDeviceAPIError(t, missing, http.StatusNotFound, "device_not_found")

	name := "  Kitchen \u200b iPad\n"
	ok := deviceRequest(t, handler, http.MethodPut, mustJSON(t, map[string]string{"device_id": "device-b", "name": name}), sign(auth.DeviceRenamePurpose("device-b", name)))
	if ok.Code != http.StatusOK {
		t.Fatalf("rename status=%d body=%q", ok.Code, ok.Body.String())
	}
	names := func() map[string]string {
		devices, _ := listBody(t, manager, handler, key)
		out := map[string]string{}
		for _, device := range devices {
			out[device["id"].(string)] = device["name"].(string)
		}
		return out
	}
	if got := names(); got["device-b"] != "Kitchen iPad" || got["device-c"] != "device-c" {
		t.Fatalf("names after rename = %v", got)
	}
	reloaded, err := auth.NewManager(manager.StorageDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, device := range reloaded.ListDevices() {
		if device.ID == "device-b" && device.Name != "Kitchen iPad" {
			t.Fatalf("the name did not survive a restart: %q", device.Name)
		}
	}
	entries, err := deviceaudit.Read(manager.StorageDir(), "device-b")
	if err != nil {
		t.Fatal(err)
	}
	renamed := 0
	for _, entry := range entries {
		if entry.Event == deviceaudit.Renamed && entry.Name == "Kitchen iPad" && entry.Detail == "was device-b" {
			renamed++
		}
	}
	if renamed != 1 {
		t.Fatalf("audit has %d rename lines: %+v", renamed, entries)
	}
}

// The person's revoke can be undone for a moment: the device comes back with
// its key. A Session's removal, an unknown device and a device never revoked
// cannot be brought back this way.
func TestRevokeCanBeUndoneByThePersonOnly(t *testing.T) {
	manager, handler, key := deviceAdminFixture(t)
	sign := func(purpose string) string {
		return deviceAdminAuthorization(t, key, manager.DaemonID(), "device-admin", purpose)
	}
	revoke := deviceRequest(t, handler, http.MethodDelete, `{"device_id":"device-b"}`, sign(auth.DeviceRevokePurpose("device-b")))
	if revoke.Code != http.StatusOK || manager.IsDeviceTrusted("device-b") {
		t.Fatalf("revoke status=%d trusted=%v", revoke.Code, manager.IsDeviceTrusted("device-b"))
	}
	wrong := deviceRequest(t, handler, http.MethodPost, `{"device_id":"device-b"}`, sign(auth.DeviceRevokePurpose("device-b")))
	if wrong.Code != http.StatusUnauthorized {
		t.Fatalf("a revoke signature restored a device: status=%d", wrong.Code)
	}
	undo := deviceRequest(t, handler, http.MethodPost, `{"device_id":"device-b"}`, sign(auth.DeviceRestorePurpose("device-b")))
	if undo.Code != http.StatusOK || !manager.IsDeviceTrusted("device-b") {
		t.Fatalf("undo status=%d body=%q trusted=%v", undo.Code, undo.Body.String(), manager.IsDeviceTrusted("device-b"))
	}
	reloaded, err := auth.NewManager(manager.StorageDir())
	if err != nil || !reloaded.IsDeviceTrusted("device-b") {
		t.Fatalf("the restored device is not on disk: %v", err)
	}
	// Undone once; revoking it again and undoing again works too.
	again := deviceRequest(t, handler, http.MethodPost, `{"device_id":"device-b"}`, sign(auth.DeviceRestorePurpose("device-b")))
	if again.Code != http.StatusOK {
		t.Fatalf("undo of a trusted device status=%d", again.Code)
	}

	if _, err := manager.RevokeDeviceBy("device-c", actor.Actor{Session: "mh-1", Name: "claude"}); err != nil {
		t.Fatal(err)
	}
	session := deviceRequest(t, handler, http.MethodPost, `{"device_id":"device-c"}`, sign(auth.DeviceRestorePurpose("device-c")))
	assertDeviceAPIError(t, session, http.StatusGone, "restore_expired")
	unknown := deviceRequest(t, handler, http.MethodPost, `{"device_id":"nobody"}`, sign(auth.DeviceRestorePurpose("nobody")))
	assertDeviceAPIError(t, unknown, http.StatusGone, "restore_expired")
	if manager.IsDeviceTrusted("device-c") || manager.IsDeviceTrusted("nobody") {
		t.Fatal("a device that was not undoable came back")
	}
}

// Clearing a "removed by …" row takes the row off the list, past a restart, and
// leaves every line of the device audit as it was.
func TestClearingARemovedRowKeepsTheAudit(t *testing.T) {
	manager, handler, key := deviceAdminFixture(t)
	sign := func(purpose string) string {
		return deviceAdminAuthorization(t, key, manager.DaemonID(), "device-admin", purpose)
	}
	by := actor.Actor{Session: "mh-1", Name: "claude"}
	for _, id := range []string{"device-b", "device-c"} {
		if _, err := manager.RevokeDeviceBy(id, by); err != nil {
			t.Fatal(err)
		}
	}
	if _, removed := listBody(t, manager, handler, key); len(removed) != 2 {
		t.Fatalf("removed = %v", removed)
	}
	auditPath := filepath.Join(manager.StorageDir(), deviceaudit.FileName)
	before, err := os.ReadFile(auditPath)
	if err != nil || len(before) == 0 {
		t.Fatalf("no audit to keep: %v", err)
	}

	// Revoke's signature, or a revoke sent as a clear, cannot clear a record; and clearing never revokes.
	asRevoke := deviceRequest(t, handler, http.MethodDelete, `{"device_id":"device-b","removed":true}`, sign(auth.DeviceRevokePurpose("device-b")))
	if asRevoke.Code != http.StatusUnauthorized {
		t.Fatalf("a revoke signature cleared a record: %d", asRevoke.Code)
	}
	clear := deviceRequest(t, handler, http.MethodDelete, `{"device_id":"device-b","removed":true}`, sign(auth.DeviceForgetPurpose("device-b")))
	if clear.Code != http.StatusOK {
		t.Fatalf("clear status=%d body=%q", clear.Code, clear.Body.String())
	}
	if _, removed := listBody(t, manager, handler, key); len(removed) != 1 || removed[0]["id"] != "device-c" {
		t.Fatalf("removed after clearing B = %v", removed)
	}
	// Clearing it again: nothing there.
	gone := deviceRequest(t, handler, http.MethodDelete, `{"device_id":"device-b","removed":true}`, sign(auth.DeviceForgetPurpose("device-b")))
	assertDeviceAPIError(t, gone, http.StatusNotFound, "device_not_found")
	// A device that is paired is not cleared: only its removal record is.
	live := deviceRequest(t, handler, http.MethodDelete, `{"device_id":"device-admin","removed":true}`, sign(auth.DeviceForgetPurpose("device-admin")))
	assertDeviceAPIError(t, live, http.StatusNotFound, "device_not_found")
	if !manager.IsDeviceTrusted("device-admin") {
		t.Fatal("clearing a record revoked a paired device")
	}
	// A later save (the next device seen) does not bring the cleared row back.
	if err := manager.RecordClientApp("device-admin", auth.ClientApp{AppVersion: "0.4.97", AppPlatform: "android"}); err != nil {
		t.Fatal(err)
	}
	reloaded, err := auth.NewManager(manager.StorageDir())
	if err != nil {
		t.Fatal(err)
	}
	if removed := reloaded.RemovedDevices(); len(removed) != 1 || removed[0].ID != "device-c" {
		t.Fatalf("removed after a restart = %+v", removed)
	}
	after, err := os.ReadFile(auditPath)
	if err != nil {
		t.Fatal(err)
	}
	// Reading the list and clearing rows wrote nothing to the audit but the signed-request lines the daemon keeps of every request.
	if len(after) < len(before) || string(after[:len(before)]) != string(before) {
		t.Fatalf("the audit lost lines:\nbefore: %s\nafter: %s", before, after)
	}
	entries, err := deviceaudit.Read(manager.StorageDir(), "device-b")
	if err != nil {
		t.Fatal(err)
	}
	revoked := 0
	for _, entry := range entries {
		if entry.Event == deviceaudit.Revoked && entry.By == by.Label() {
			revoked++
		}
	}
	if revoked != 1 {
		t.Fatalf("the audit of the cleared device has %d revoked lines", revoked)
	}
}

// The list says which browser a device paired from, from its User-Agent.
func TestDeviceListNamesThePairingBrowser(t *testing.T) {
	manager, handler, key := deviceAdminFixture(t)
	if err := manager.SetPairedFrom("device-b", auth.PairedFrom{IP: "203.0.113.9", Via: "remote access", UserAgent: "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"}); err != nil {
		t.Fatal(err)
	}
	devices, _ := listBody(t, manager, handler, key)
	for _, device := range devices {
		if device["id"] == "device-b" {
			from := device["paired_from"].(map[string]any)
			if from["browser"] != "Chrome on macOS" || from["ip"] != "203.0.113.9" {
				t.Fatalf("paired_from = %v", from)
			}
			return
		}
	}
	t.Fatal("device-b not listed")
}

func mustJSON(t *testing.T, value any) string {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}
