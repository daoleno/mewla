//go:build !windows

package control

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"pgregory.net/rapid"
)

// Bug 7f26cbb38: every control server in a process staged its socket under
// the same name (".c<pid>") and removed that name before binding, so servers
// starting at once in one directory unlinked or published each other's
// socket. Property: any number of servers published at once in one directory
// all succeed, each path is a private socket, and a client that dials a path
// reaches the server published there.
func TestPropControlListenPublishedServersDoNotCross(t *testing.T) {
	// Short: a unix socket path is limited to about 100 bytes.
	base, err := os.MkdirTemp("", "cl")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(base) })
	run := 0
	rapid.Check(t, func(t *rapid.T) {
		run++
		dir := filepath.Join(base, fmt.Sprint(run))
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		n := rapid.IntRange(2, 6).Draw(t, "servers")
		listeners := make([]net.Listener, n)
		errs := make([]error, n)
		var start, done sync.WaitGroup
		start.Add(1)
		for i := range n {
			done.Add(1)
			go func() {
				defer done.Done()
				start.Wait()
				listeners[i], errs[i] = listenPublished(filepath.Join(dir, fmt.Sprintf("s%d", i)))
			}()
		}
		start.Done()
		done.Wait()
		defer func() {
			for _, listener := range listeners {
				if listener != nil {
					listener.Close()
				}
			}
		}()
		for i := range n {
			if errs[i] != nil {
				t.Fatalf("server %d of %d: %v", i, n, errs[i])
			}
		}
		for i := range n {
			path := filepath.Join(dir, fmt.Sprintf("s%d", i))
			info, err := os.Stat(path)
			if err != nil || info.Mode()&os.ModeSocket == 0 || info.Mode().Perm() != 0o600 {
				t.Fatalf("server %d: %v %v", i, info, err)
			}
			client, err := net.Dial("unix", path)
			if err != nil {
				t.Fatalf("dial server %d: %v", i, err)
			}
			listeners[i].(*net.UnixListener).SetDeadline(time.Now().Add(500 * time.Millisecond))
			accepted, err := listeners[i].Accept()
			client.Close()
			if err != nil {
				t.Fatalf("server %d did not get the client that dialed its path: %v", i, err)
			}
			accepted.Close()
		}
	})
}
