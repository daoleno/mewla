//go:build linux

package modelprofiles

import (
	"net"
	"testing"
)

func TestProcNetTCPInode(t *testing.T) {
	table := "  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode\n" +
		"   0: 0100007F:0D65 00000000:0000 0A 00000000:00000000 00:00000000 00000000  1000        0 111 1 0 100 0 0 10 0\n" +
		"   1: 0100007F:D431 0100007F:0D65 01 00000000:00000000 00:00000000 00000000  1000        0 222 1 0 20 4 30 10 -1\n" +
		"   2: 0100007F:0D65 0100007F:D431 01 00000000:00000000 00:00000000 00000000  1000        0 333 1 0 20 4 30 10 -1\n"
	client := &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0xD431}
	server := &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 3429}
	if got := procNetTCPInode(table, client, server); got != "222" {
		t.Fatalf("inode = %q, want 222 (the client end, not the server's)", got)
	}
}
