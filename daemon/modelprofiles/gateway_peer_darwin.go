//go:build darwin

package modelprofiles

import (
	"context"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"time"

	"golang.org/x/sys/unix"

	"github.com/daoleno/mewla/daemon/workerproc"
)

// lookupGatewayPeers asks lsof which processes hold a TCP socket with the
// client's address at one end; the daemon's own (server) end is skipped.
// The process's owner, start and name come from kern.proc.pid.
func lookupGatewayPeers(client, server *net.TCPAddr) ([]gatewayPeer, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	spec := "-iTCP@" + client.IP.String() + ":" + strconv.Itoa(client.Port)
	if client.IP.To4() == nil {
		spec = "-iTCP@[" + client.IP.String() + "]:" + strconv.Itoa(client.Port)
	}
	out, err := exec.CommandContext(ctx, "/usr/sbin/lsof", "-nP", "+c", "0", "-a", spec, "-sTCP:ESTABLISHED", "-Fpcn").Output()
	if err != nil && len(out) == 0 {
		return nil, errPeerUnknown
	}
	return parseLsofGatewayPeers(string(out), client, server, os.Getpid(), darwinPeer), nil
}

func darwinPeer(pid int, command string) gatewayPeer {
	peer := gatewayPeer{PID: pid, Names: []string{command}}
	if info, err := unix.SysctlKinfoProc("kern.proc.pid", pid); err == nil && info != nil && int(info.Proc.P_pid) == pid {
		peer.SameUser = int(info.Eproc.Ucred.Uid) == os.Getuid()
		peer.Names = append(peer.Names, unix.ByteSliceToString(info.Proc.P_comm[:]))
	}
	if args := workerproc.Args(pid); len(args) > 0 {
		peer.Names = append(peer.Names, filepath.Base(args[0]))
	}
	peer.Started, _ = workerproc.StartTime(pid)
	return peer
}
