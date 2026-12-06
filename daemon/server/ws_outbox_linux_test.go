package server

import (
	"net"
	"syscall"
	"testing"
	"time"
)

// The daemon's listener hands net/http a peeked (and maybe TLS) connection;
// TCP_NOTSENT_LOWAT must still reach the TCP socket under it.
func TestKeepBacklogInOutboxReachesTheSocketUnderThePeek(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	go func() {
		c, err := net.Dial("tcp", listener.Addr().String())
		if err == nil {
			_, _ = c.Write([]byte("G"))
			time.Sleep(time.Second)
			c.Close()
		}
	}()
	accepted, err := (&tlsHTTPListener{Listener: listener}).Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer accepted.Close()
	keepBacklogInOutbox(accepted)
	raw, err := accepted.(peekedConn).Conn.(*net.TCPConn).SyscallConn()
	if err != nil {
		t.Fatal(err)
	}
	var got int
	_ = raw.Control(func(fd uintptr) {
		got, err = syscall.GetsockoptInt(int(fd), syscall.IPPROTO_TCP, 0x19) // TCP_NOTSENT_LOWAT, Linux's number
	})
	if err != nil || got != wsNotSentLowat {
		t.Fatalf("TCP_NOTSENT_LOWAT = %d (%v), want %d", got, err, wsNotSentLowat)
	}
}
