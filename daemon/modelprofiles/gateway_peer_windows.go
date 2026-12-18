//go:build windows

package modelprofiles

import (
	"net"
	"path/filepath"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	iphlpapi                = windows.NewLazySystemDLL("iphlpapi.dll")
	procGetExtendedTCPTable = iphlpapi.NewProc("GetExtendedTcpTable")
)

const tcpTableOwnerPIDAll = 5

// lookupGatewayPeers finds the client socket's owning process in the IPv4
// TCP table (the gateway listens on 127.0.0.1), then reads its owner, start
// and image name.
func lookupGatewayPeers(client, server *net.TCPAddr) ([]gatewayPeer, error) {
	if client.IP.To4() == nil || server.IP.To4() == nil {
		return nil, errPeerUnknown
	}
	var size uint32
	_, _, _ = procGetExtendedTCPTable.Call(0, uintptr(unsafe.Pointer(&size)), 0, windows.AF_INET, tcpTableOwnerPIDAll, 0)
	if size == 0 {
		return nil, errPeerUnknown
	}
	buf := make([]byte, size+4096)
	size = uint32(len(buf))
	ret, _, _ := procGetExtendedTCPTable.Call(uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)), 0, windows.AF_INET, tcpTableOwnerPIDAll, 0)
	if ret != 0 {
		return nil, errPeerUnknown
	}
	pid := tcpTableOwner(buf[:size], client, server)
	if pid == 0 {
		return nil, errPeerUnknown
	}
	return []gatewayPeer{windowsPeer(pid)}, nil
}

func windowsPeer(pid uint32) gatewayPeer {
	peer := gatewayPeer{PID: int(pid)}
	handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return peer
	}
	defer windows.CloseHandle(handle)
	var creation, exit, kernel, user windows.Filetime
	if windows.GetProcessTimes(handle, &creation, &exit, &kernel, &user) == nil {
		peer.Started = time.Unix(0, creation.Nanoseconds()).UTC()
	}
	name := make([]uint16, windows.MAX_PATH)
	n := uint32(len(name))
	if windows.QueryFullProcessImageName(handle, 0, &name[0], &n) == nil {
		peer.Names = append(peer.Names, filepath.Base(windows.UTF16ToString(name[:n])))
	}
	var token windows.Token
	if windows.OpenProcessToken(handle, windows.TOKEN_QUERY, &token) == nil {
		defer token.Close()
		theirs, err := token.GetTokenUser()
		mine, mineErr := windows.GetCurrentProcessToken().GetTokenUser()
		peer.SameUser = err == nil && mineErr == nil && theirs.User.Sid.Equals(mine.User.Sid)
	}
	return peer
}
