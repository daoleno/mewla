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

// InMewlaUnit reports whether pid runs in a unit that ends with a Session or
// with the session host.
func InMewlaUnit(pid int) bool {
	raw, err := os.ReadFile(fmt.Sprintf("/proc/%d/cgroup", pid))
	return err == nil && inMewlaUnit(string(raw))
}

func inMewlaUnit(cgroup string) bool {
	return strings.Contains(cgroup, "/"+unitPrefix) || strings.Contains(cgroup, "/mewla-session-host-")
}

// PlaceApart moves running processes, untouched, into a scope of their own
// beside every Session, so that ending a Session or the session host leaves
// them alone. It returns once the first one is there.
func PlaceApart(pids []int, name, description string) (string, error) {
	if len(pids) == 0 {
		return "", nil
	}
	list := make([]uint32, 0, len(pids))
	for _, pid := range pids {
		if pid <= 1 {
			return "", fmt.Errorf("place pid %d apart", pid)
		}
		list = append(list, uint32(pid))
	}
	ctx, cancel := context.WithTimeout(context.Background(), callWait)
	defer cancel()
	conn, err := connect(ctx)
	if err != nil {
		return "", err
	}
	defer conn.Close()
	var suffix [4]byte
	_, _ = rand.Read(suffix[:])
	scope := name + "-" + hex.EncodeToString(suffix[:]) + scopeSuffix
	type property struct {
		Name  string
		Value dbus.Variant
	}
	props := []property{
		{"Description", dbus.MakeVariant(description)},
		{"PIDs", dbus.MakeVariant(list)},
		{"OOMPolicy", dbus.MakeVariant("continue")},
		{"CollectMode", dbus.MakeVariant("inactive-or-failed")},
	}
	aux := []struct {
		Name  string
		Props []property
	}{}
	var job dbus.ObjectPath
	if err := conn.Object(systemdDest, systemdPath).CallWithContext(ctx, manager+".StartTransientUnit", 0, scope, "fail", props, aux).Store(&job); err != nil {
		return "", fmt.Errorf("start %s: %w", scope, err)
	}
	for deadline := time.Now().Add(placeWait); ; {
		raw, err := os.ReadFile(fmt.Sprintf("/proc/%d/cgroup", pids[0]))
		if err != nil {
			return "", fmt.Errorf("place pid %d in %s: %w", pids[0], scope, err)
		}
		if strings.HasSuffix(strings.TrimSpace(string(raw)), "/"+scope) {
			return scope, nil
		}
		if time.Now().After(deadline) {
			return "", fmt.Errorf("pid %d is not in %s after %s", pids[0], scope, placeWait)
		}
		time.Sleep(2 * time.Millisecond)
	}
}
