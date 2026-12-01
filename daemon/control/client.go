package control

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"strings"
	"time"

	"github.com/daoleno/mewla/daemon/platform"
)

// ErrNotRunning means no Mewla answers on the control socket: it was never
// started, or it stopped and left the socket behind.
var ErrNotRunning = errors.New("Mewla is not running")

// Caller marks: who asks, as the environment of the process says. The daemon
// refuses what only the person does to either (cmd/mewla refuseManagedCaller).
const (
	// PeerCallerPrefix marks what another computer runs here: its commands
	// (MEWLA_CALLER=computer:<name>) and the Workers it started.
	PeerCallerPrefix = "computer:"
	// SessionCallerPrefix marks a Session Mewla manages (MEWLA_WORKER_ID).
	SessionCallerPrefix = "session:"
)

// WithCallerMarks puts the caller's mark on req: every request the CLI sends
// goes through here, so no command can leave it out (re-check N2b). It sets
// Caller only; CallerSession stays what each command chose, since it also
// decides whose Worker a request acts for.
func WithCallerMarks(req Request) Request {
	if strings.TrimSpace(req.Caller) != "" {
		return req
	}
	if caller := strings.TrimSpace(os.Getenv("MEWLA_CALLER")); caller != "" {
		req.Caller = caller
	} else if session := strings.TrimSpace(os.Getenv("MEWLA_WORKER_ID")); session != "" {
		req.Caller = SessionCallerPrefix + session
	}
	return req
}

type CallResult struct {
	Response              Response
	RequestMayHaveArrived bool
}

func Call(socketPath string, req Request) (Response, error) {
	return CallWithTimeout(socketPath, req, 30*time.Second)
}

func CallWithTimeout(
	socketPath string,
	req Request,
	timeout time.Duration,
) (Response, error) {
	result, err := CallWithTimeoutResult(socketPath, req, timeout)
	return result.Response, err
}

func CallWithTimeoutResult(
	socketPath string,
	req Request,
	timeout time.Duration,
) (CallResult, error) {
	if socketPath == "" {
		return CallResult{}, fmt.Errorf("control socket path required")
	}
	if timeout <= 0 {
		return CallResult{}, fmt.Errorf("control request timeout required")
	}
	req = WithCallerMarks(req)
	conn, err := dial(socketPath)
	if err != nil {
		if platform.NoListener(err) {
			return CallResult{}, fmt.Errorf("%w (%v)", ErrNotRunning, err)
		}
		return CallResult{}, fmt.Errorf("connect to Mewla control socket: %w", err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(timeout))

	if err := json.NewEncoder(conn).Encode(req); err != nil {
		return CallResult{RequestMayHaveArrived: true}, fmt.Errorf(
			"send control request: %w",
			err,
		)
	}
	result := CallResult{RequestMayHaveArrived: true}
	var resp Response
	if err := json.NewDecoder(conn).Decode(&resp); err != nil {
		return result, fmt.Errorf("read control response: %w", err)
	}
	result.Response = resp
	return result, nil
}

// PeerPID connects to the control socket and returns the PID the kernel
// records for the process serving it. Unlike anything the daemon says about
// itself, it needs no cooperation from the daemon, so it works against any
// release and cannot be misreported.
func PeerPID(socketPath string) (int, error) {
	if socketPath == "" {
		return 0, fmt.Errorf("control socket path required")
	}
	conn, err := dial(socketPath)
	if err != nil {
		if platform.NoListener(err) {
			return 0, fmt.Errorf("%w (%v)", ErrNotRunning, err)
		}
		return 0, fmt.Errorf("connect to Mewla control socket: %w", err)
	}
	defer conn.Close()
	unixConn, ok := conn.(*net.UnixConn)
	if !ok {
		return 0, fmt.Errorf("control socket is not a unix connection")
	}
	return peerPID(unixConn)
}
