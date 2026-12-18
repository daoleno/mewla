//go:build linux

package modelprofiles

import (
	"encoding/hex"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"github.com/daoleno/mewla/daemon/workerproc"
)

// lookupGatewayPeers finds the client socket in /proc/net/tcp{,6} (local =
// client, remote = server, established) and the processes holding it among
// those whose fd directory this user may read.
func lookupGatewayPeers(client, server *net.TCPAddr) ([]gatewayPeer, error) {
	return procGatewayPeers("/proc", client, server)
}

func procGatewayPeers(root string, client, server *net.TCPAddr) ([]gatewayPeer, error) {
	inode := ""
	for _, table := range []string{"tcp", "tcp6"} {
		data, err := os.ReadFile(filepath.Join(root, "net", table))
		if err != nil {
			continue
		}
		if found := procNetTCPInode(string(data), client, server); found != "" {
			inode = found
			break
		}
	}
	if inode == "" {
		return nil, errPeerUnknown
	}
	target := "socket:[" + inode + "]"
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, err
	}
	self := os.Getpid()
	uid := os.Getuid()
	var peers []gatewayPeer
	for _, entry := range entries {
		pid, err := strconv.Atoi(entry.Name())
		if err != nil || pid <= 0 || pid == self {
			continue
		}
		dir := filepath.Join(root, entry.Name())
		fds, err := os.ReadDir(filepath.Join(dir, "fd"))
		if err != nil {
			continue
		}
		holds := false
		for _, fd := range fds {
			if link, err := os.Readlink(filepath.Join(dir, "fd", fd.Name())); err == nil && link == target {
				holds = true
				break
			}
		}
		if !holds {
			continue
		}
		peer := gatewayPeer{PID: pid}
		if info, err := os.Stat(dir); err == nil {
			if st, ok := info.Sys().(*syscall.Stat_t); ok {
				peer.SameUser = int(st.Uid) == uid
			}
		}
		if comm, err := os.ReadFile(filepath.Join(dir, "comm")); err == nil {
			peer.Names = append(peer.Names, strings.TrimSpace(string(comm)))
		}
		if exe, err := os.Readlink(filepath.Join(dir, "exe")); err == nil {
			peer.Names = append(peer.Names, filepath.Base(strings.TrimSuffix(exe, " (deleted)")))
		}
		if argv, err := os.ReadFile(filepath.Join(dir, "cmdline")); err == nil {
			if first, _, _ := strings.Cut(string(argv), "\x00"); first != "" {
				peer.Names = append(peer.Names, filepath.Base(first))
			}
		}
		if root == "/proc" {
			peer.Started, _ = workerproc.StartTime(pid)
		}
		peers = append(peers, peer)
	}
	if len(peers) == 0 {
		return nil, errPeerUnknown
	}
	return peers, nil
}

// procNetTCPInode returns the inode of the established socket whose local
// end is client and remote end is server.
func procNetTCPInode(table string, client, server *net.TCPAddr) string {
	for _, line := range strings.Split(table, "\n")[1:] {
		fields := strings.Fields(line)
		if len(fields) < 10 || fields[3] != "01" {
			continue
		}
		local, ok := parseProcNetAddr(fields[1])
		if !ok || !sameTCPAddr(local, client) {
			continue
		}
		remote, ok := parseProcNetAddr(fields[2])
		if !ok || !sameTCPAddr(remote, server) {
			continue
		}
		return fields[9]
	}
	return ""
}

// parseProcNetAddr reads "0100007F:D431" (IPv4) or the 32-hex-digit IPv6
// form: the address is in host-order 32-bit words, the port big-endian hex.
func parseProcNetAddr(field string) (*net.TCPAddr, bool) {
	hexIP, hexPort, ok := strings.Cut(field, ":")
	if !ok {
		return nil, false
	}
	raw, err := hex.DecodeString(hexIP)
	if err != nil || (len(raw) != 4 && len(raw) != 16) {
		return nil, false
	}
	port, err := strconv.ParseUint(hexPort, 16, 16)
	if err != nil {
		return nil, false
	}
	ip := make(net.IP, len(raw))
	for word := 0; word < len(raw); word += 4 {
		ip[word], ip[word+1], ip[word+2], ip[word+3] = raw[word+3], raw[word+2], raw[word+1], raw[word]
	}
	return &net.TCPAddr{IP: ip, Port: int(port)}, true
}

func sameTCPAddr(a, b *net.TCPAddr) bool {
	return a != nil && b != nil && a.Port == b.Port && a.IP.Equal(b.IP)
}
