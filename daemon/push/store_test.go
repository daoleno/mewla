package push

import (
	"os"
	"path/filepath"
	"testing"
)

// 12-03: every daemon restart (the dev daemon reloads dozens of times a day)
// forgot every phone's push token until its app next connected, so a closed
// app's live notification and widgets froze and its notifications stopped.
// What a phone registered survives a restart.
func TestRegistrationsSurviveARestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "push-registrations.json")
	trusted := func(string) bool { return true }
	first := New()
	if err := first.Persist(path, trusted); err != nil {
		t.Fatal(err)
	}
	first.SetRegistration("phone", "ExponentPushToken[a]", "srv-1")
	first.SetDevice("phone", "android", "zh-CN", "Asia/Shanghai", false)
	first.SetLiveCapable("phone", true)
	first.SetRegistration("tablet", "ExponentPushToken[b]", "srv-1")

	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("push tokens are the owner's alone: mode %v", info.Mode().Perm())
	}

	again := New()
	if err := again.Persist(path, trusted); err != nil {
		t.Fatal(err)
	}
	if !again.HasToken() || !again.LiveCapable() {
		t.Fatalf("after a restart the phone still takes pushes and live state")
	}
	got := map[string]registration{}
	for _, r := range again.snapshot() {
		got[r.deviceID] = r
	}
	if r := got["phone"]; r.token != "ExponentPushToken[a]" || r.serverRef != "srv-1" || r.platform != "android" || r.locale != "zh-CN" || r.zone != "Asia/Shanghai" || !r.quiet {
		t.Fatalf("phone = %+v", r)
	}
	if len(again.liveTargets()) != 1 {
		t.Fatalf("only the phone asked for live state: %+v", again.liveTargets())
	}

	// A forgotten device, and a token Expo calls dead, stay gone.
	again.ForgetDevice("tablet")
	again.dropToken("ExponentPushToken[a]")
	third := New()
	if err := third.Persist(path, trusted); err != nil {
		t.Fatal(err)
	}
	if third.HasToken() || third.LiveCapable() {
		t.Fatalf("forgotten and dead registrations came back: %+v", third.snapshot())
	}
}

// A device revoked while the daemon was down is not pushed to after it starts.
func TestRegistrationsOfRevokedDevicesAreDroppedOnLoad(t *testing.T) {
	path := filepath.Join(t.TempDir(), "push-registrations.json")
	first := New()
	if err := first.Persist(path, func(string) bool { return true }); err != nil {
		t.Fatal(err)
	}
	first.SetRegistration("kept", "ExponentPushToken[k]", "")
	first.SetRegistration("revoked", "ExponentPushToken[r]", "")
	first.SetLiveCapable("revoked", true)

	again := New()
	if err := again.Persist(path, func(id string) bool { return id == "kept" }); err != nil {
		t.Fatal(err)
	}
	regs := again.snapshot()
	if len(regs) != 1 || regs[0].deviceID != "kept" || again.LiveCapable() {
		t.Fatalf("registrations = %+v", regs)
	}
}

// An unreadable file is not fatal: the phones register again when they connect.
func TestAnUnreadableRegistrationFileStartsEmpty(t *testing.T) {
	path := filepath.Join(t.TempDir(), "push-registrations.json")
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	client := New()
	if err := client.Persist(path, func(string) bool { return true }); err == nil {
		t.Fatalf("a broken file is reported")
	}
	client.SetRegistration("phone", "ExponentPushToken[a]", "")
	again := New()
	if err := again.Persist(path, func(string) bool { return true }); err != nil || !again.HasToken() {
		t.Fatalf("the next registration rewrites it: %v", err)
	}
}
