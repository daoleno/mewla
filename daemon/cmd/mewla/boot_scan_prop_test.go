package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"pgregory.net/rapid"
)

// Bug c3242110c: one process whose descriptors could not be read (a sandboxed
// Worker, one that changed credentials, one exiting) failed the whole scan for
// the state lock's holder ("scan process N file descriptors: permission
// denied"), so an update or boot install ended in that error. Property: for
// any set of processes, some holding the state's flock, some only opening the
// lock file, some unreadable, in any order and with or without the unit's
// cgroup, the scan names the holder when one is readable, never an unreadable
// process, and never fails for an unreadable one.
func TestPropBootLockScanPassesOverUnreadableProcesses(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads every process")
	}
	base := t.TempDir()
	stateDir := filepath.Join(base, "state")
	lockPath, err := bootLifecycleLockPath(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(lockPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(lockPath, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	previous := bootProcRoot
	t.Cleanup(func() { bootProcRoot = previous })
	const group = "/user.slice/mewla.service"
	uid := os.Getuid()
	rapid.Check(t, func(t *rapid.T) {
		root, err := os.MkdirTemp(base, "proc")
		if err != nil {
			t.Fatal(err)
		}
		var unreadable []string
		defer func() {
			for _, dir := range unreadable {
				_ = os.Chmod(dir, 0o755)
			}
		}()
		write := func(path, content string) {
			if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		n := rapid.IntRange(1, 6).Draw(t, "processes")
		pids := rapid.SliceOfNDistinct(rapid.IntRange(2, 99999), n, n, rapid.ID[int]).Draw(t, "pids")
		holder := 0
		holderAt := rapid.IntRange(-1, n-1).Draw(t, "holder")
		kinds := map[int]string{}
		for i, pid := range pids {
			kind := rapid.SampledFrom([]string{"other", "opener", "unreadable"}).Draw(t, fmt.Sprintf("kind%d", i))
			if i == holderAt {
				kind, holder = "holder", pid
			}
			kinds[pid] = kind
			dir := filepath.Join(root, strconv.Itoa(pid))
			if err := os.MkdirAll(filepath.Join(dir, "fdinfo"), 0o755); err != nil {
				t.Fatal(err)
			}
			write(filepath.Join(dir, "cgroup"), "0::"+group+"\n")
			write(filepath.Join(dir, "stat"), strconv.Itoa(pid)+" (mewla) S 1 1 1 0\n")
			write(filepath.Join(dir, "status"), fmt.Sprintf("Name:\tmewla\nUid:\t%d\t%d\t%d\t%d\n", uid, uid, uid, uid))
			fd := filepath.Join(dir, "fd")
			if err := os.Mkdir(fd, 0o755); err != nil {
				t.Fatal(err)
			}
			switch kind {
			case "holder", "opener":
				if err := os.Symlink(lockPath, filepath.Join(fd, "7")); err != nil {
					t.Fatal(err)
				}
				info := "pos:\t0\nflags:\t02000002\n"
				if kind == "holder" {
					info += fmt.Sprintf("lock:\t1: FLOCK  ADVISORY  WRITE %d 00:2b:1234 0 EOF\n", pid)
				}
				write(filepath.Join(dir, "fdinfo", "7"), info)
			case "other":
				if err := os.Symlink("/dev/null", filepath.Join(fd, "0")); err != nil {
					t.Fatal(err)
				}
				write(filepath.Join(dir, "fdinfo", "0"), "pos:\t0\n")
			case "unreadable":
				if err := os.Chmod(fd, 0o000); err != nil {
					t.Fatal(err)
				}
				unreadable = append(unreadable, fd)
			}
		}
		bootProcRoot = root
		controlGroup := ""
		if rapid.Bool().Draw(t, "inUnit") {
			controlGroup = group
		}
		pid, err := bootStateLockPID(stateDir, controlGroup)
		if err != nil {
			t.Fatalf("scan of %v failed: %v", kinds, err)
		}
		if pid != holder {
			t.Fatalf("scan of %v named %d, want %d", kinds, pid, holder)
		}
	})
}
