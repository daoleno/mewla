//go:build linux

package sessionhost

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"pgregory.net/rapid"
)

// Bug 9d8d304ad: the session host's environment (the daemon's API keys) went
// to systemd-run as --setenv=NAME=VALUE, on a command line every user of the
// machine can read. Property: for any host environment, no value of it is on
// systemd-run's command line except the two user-manager paths; each variable
// is named there and its entry travels in systemd-run's own environment.
func TestPropHostUnitCommandKeepsEnvironmentValuesOffTheCommandLine(t *testing.T) {
	if _, err := os.Stat(filepath.Join("/run/user", strconv.Itoa(os.Getuid()), "bus")); err != nil {
		if _, err := os.Stat(filepath.Join("/run/user", strconv.Itoa(os.Getuid()), "systemd", "private")); err != nil {
			t.Skip("no systemd user manager paths to reach")
		}
	}
	// A systemd-run that is never run: the command is only built.
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "systemd-run"), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	// Answer systemdUserUnits for this test only: a later test asks the real
	// user manager again.
	consumed := false
	userUnits.once.Do(func() { userUnits.ok, consumed = true, true })
	if consumed {
		t.Cleanup(func() { userUnits.once, userUnits.ok = sync.Once{}, false })
	}
	if !userUnits.ok {
		t.Skip("user units were found unusable earlier in this run")
	}
	rapid.Check(t, func(t *rapid.T) {
		names := rapid.SliceOfNDistinct(rapid.StringMatching(`MEWLA_P_[A-Z0-9_]{0,6}`), 0, 6, rapid.ID[string]).Draw(t, "names")
		var env []string
		for i, name := range names {
			value := "secret-" + rapid.StringN(1, 12, -1).Draw(t, "value "+strconv.Itoa(i))
			env = append(env, name+"="+value)
		}
		cmd, ok := hostUnitCommand(StartOptions{SocketPath: "/tmp/host.sock", Executable: "/usr/bin/mewla", Env: env}, []string{"host"}, nil)
		if !ok {
			t.Fatal("no unit command")
		}
		for _, entry := range env {
			name, value, _ := strings.Cut(entry, "=")
			for _, arg := range cmd.Args {
				if strings.Contains(arg, value) {
					t.Fatalf("%s's value is on the command line: %q", name, arg)
				}
			}
			if !slices.Contains(cmd.Args, "--setenv="+name) {
				t.Fatalf("%s is not passed to the unit: %q", name, cmd.Args)
			}
			if !slices.Contains(cmd.Env, entry) {
				t.Fatalf("%s's value is not in systemd-run's environment", name)
			}
		}
	})
}
