//go:build linux

package userunit

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/godbus/dbus/v5"
)

// KeepThroughOOM keeps this process alive through an OOM kill of anything
// that shares its systemd unit. systemd's default OOMPolicy=stop stops a
// whole unit when the kernel's OOM killer kills one process in it: a shell's
// scope (a tmux pane, a terminal) holding the daemon and everything it
// starts loses the daemon to the kill of one Chrome. When this process runs
// in such a scope of the user manager, it moves itself into a new scope
// (prefix-<random>.scope) in the same slice with OOMPolicy=continue, so the
// kernel's victim dies alone. Children started afterwards go with it;
// processes started before stay where they were.
//
// A service is never left (systemd tracks its main process by it): a unit
// file sets its OOMPolicy. A scope someone bounded (MemoryMax, MemoryHigh,
// MemorySwapMax) keeps this process, which stays under that bound. Without a
// user bus it does nothing.
func KeepThroughOOM(prefix, description string) (OOMPlacement, error) {
	raw, err := os.ReadFile("/proc/self/cgroup")
	if err != nil {
		return OOMPlacement{}, err
	}
	unit := userManagerUnit(string(raw), os.Getuid())
	if unit == "" || !Available() {
		return OOMPlacement{}, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), callWait+placeWait)
	defer cancel()
	conn, err := connect(ctx)
	if err != nil {
		return OOMPlacement{}, err
	}
	defer conn.Close()
	var unitPath dbus.ObjectPath
	if err := conn.Object(systemdDest, systemdPath).CallWithContext(ctx, manager+".GetUnit", 0, unit).Store(&unitPath); err != nil {
		return OOMPlacement{}, fmt.Errorf("find %s: %w", unit, err)
	}
	iface := "org.freedesktop.systemd1.Scope"
	if strings.HasSuffix(unit, ".service") {
		iface = "org.freedesktop.systemd1.Service"
	}
	object := conn.Object(systemdDest, unitPath)
	property := func(name string) (dbus.Variant, error) {
		return object.GetProperty(iface + "." + name)
	}
	placement := OOMPlacement{From: unit}
	policy, err := property("OOMPolicy")
	if err != nil {
		return placement, fmt.Errorf("read OOMPolicy of %s: %w", unit, err)
	}
	placement.Policy, _ = policy.Value().(string)
	if placement.Policy == "continue" {
		return placement, nil
	}
	if iface != "org.freedesktop.systemd1.Scope" {
		placement.Kept = "a service keeps its main process; its unit file sets OOMPolicy"
		return placement, nil
	}
	for _, name := range []string{"MemoryMax", "MemoryHigh", "MemorySwapMax"} {
		if value, err := property(name); err == nil {
			if bytes, ok := value.Value().(uint64); ok && !unlimited(bytes) {
				placement.Kept = "its " + name + " bounds it, and a scope of its own would not be"
				return placement, nil
			}
		}
	}
	// The same slice, or the move would leave the bounds and the Session
	// stop the slice carries (a nested Mewla in a Session's slice).
	slice := ""
	if value, err := property("Slice"); err == nil {
		slice, _ = value.Value().(string)
	}
	if slice == "" {
		placement.Kept = "its slice could not be read"
		return placement, nil
	}
	var suffix [4]byte
	_, _ = rand.Read(suffix[:])
	scope := prefix + "-" + hex.EncodeToString(suffix[:]) + scopeSuffix
	props := []struct {
		Name  string
		Value dbus.Variant
	}{
		{"Description", dbus.MakeVariant(description)},
		{"PIDs", dbus.MakeVariant([]uint32{uint32(os.Getpid())})},
		{"Slice", dbus.MakeVariant(slice)},
		{"OOMPolicy", dbus.MakeVariant("continue")},
		{"CollectMode", dbus.MakeVariant("inactive-or-failed")},
	}
	aux := []struct {
		Name  string
		Props []struct {
			Name  string
			Value dbus.Variant
		}
	}{}
	var job dbus.ObjectPath
	if err := conn.Object(systemdDest, systemdPath).CallWithContext(ctx, manager+".StartTransientUnit", 0, scope, "fail", props, aux).Store(&job); err != nil {
		return placement, fmt.Errorf("start %s: %w", scope, err)
	}
	for deadline := time.Now().Add(placeWait); ; {
		raw, err := os.ReadFile("/proc/self/cgroup")
		if err != nil {
			return placement, err
		}
		if userManagerUnit(string(raw), os.Getuid()) == scope {
			placement.To = scope
			return placement, nil
		}
		if time.Now().After(deadline) {
			return placement, fmt.Errorf("not in %s after %s", scope, placeWait)
		}
		time.Sleep(2 * time.Millisecond)
	}
}
