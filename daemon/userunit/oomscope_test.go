package userunit

import "testing"

func TestUserManagerUnit(t *testing.T) {
	for _, c := range []struct{ cgroup, want string }{
		// The live dev daemon on 12-01: a tmux pane's scope of the user manager.
		{"0::/user.slice/user-1000.slice/user@1000.service/tmux-spawn-970af569-eb2f-4fda-ae87-fa5bb25955b1.scope\n", "tmux-spawn-970af569-eb2f-4fda-ae87-fa5bb25955b1.scope"},
		{"0::/user.slice/user-1000.slice/user@1000.service/app.slice/mewla.service\n", "mewla.service"},
		{"0::/user.slice/user-1000.slice/user@1000.service/mewla.slice/mewla-worker.slice/mewla-worker-claude.slice/mewla-worker-claude-0123456789abcdef0123456789abcdef.slice/mewla-worker-claude-0123456789abcdef0123456789abcdef-p0a1b2c3d.scope\n", "mewla-worker-claude-0123456789abcdef0123456789abcdef-p0a1b2c3d.scope"},
		// The user manager's own processes, a login session of the system
		// manager, another user's manager, a container's root.
		{"0::/user.slice/user-1000.slice/user@1000.service/init.scope\n", "init.scope"},
		{"0::/user.slice/user-1000.slice/user@1000.service\n", ""},
		{"0::/user.slice/user-1000.slice/session-3.scope\n", ""},
		{"0::/user.slice/user-1001.slice/user@1001.service/app.slice/x.service\n", ""},
		{"0::/\n", ""},
		{"", ""},
	} {
		if got := userManagerUnit(c.cgroup, 1000); got != c.want {
			t.Errorf("userManagerUnit(%q) = %q, want %q", c.cgroup, got, c.want)
		}
	}
}

func TestOOMPlacementString(t *testing.T) {
	moved := OOMPlacement{From: "tmux-spawn-1.scope", Policy: "stop", To: "mewla-daemon-ab.scope"}.String()
	if moved != "moved out of tmux-spawn-1.scope (OOMPolicy=stop) into mewla-daemon-ab.scope (OOMPolicy=continue): an OOM kill of one child no longer stops this process" {
		t.Fatal(moved)
	}
	if got := (OOMPlacement{}).String(); got != "not in a unit of the user manager" {
		t.Fatal(got)
	}
}
