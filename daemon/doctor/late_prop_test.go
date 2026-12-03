package doctor

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"pgregory.net/rapid"
)

// Bug 81d8e0373: a check whose probe ran out of time gave a verdict anyway: a
// busy Mewla's address was "in use by a non-Mewla process" and a cold ffmpeg
// was "missing an H.264 encoder". Property: for any probe failure, the listen
// check and the Screen check conclude something (the address is another
// process's, ffmpeg lacks an encoder) only when the probe answered or failed
// in its own right; when it ran out of time, in any of the shapes a timeout
// takes, they say it did not answer in time and conclude nothing.
func TestPropProbeOutOfTimeIsNeverAVerdict(t *testing.T) {
	type failure struct {
		name string
		late bool
		// wait: the probe answers only once its budget is gone.
		wait bool
		err  func(ctx context.Context) error
	}
	failures := []failure{
		{"silent until the budget ends", true, true, func(ctx context.Context) error { return ctx.Err() }},
		{"killed at the budget's end", true, true, func(context.Context) error { return errors.New("signal: killed") }},
		{"deadline exceeded", true, false, func(context.Context) error { return context.DeadlineExceeded }},
		{"wrapped deadline", true, false, func(context.Context) error { return fmt.Errorf("probe: %w", context.DeadlineExceeded) }},
		{"url timeout", true, false, func(context.Context) error {
			return &url.Error{Op: "Get", URL: "http://127.0.0.1/health", Err: context.DeadlineExceeded}
		}},
		{"dial timeout", true, false, func(context.Context) error {
			return &net.OpError{Op: "dial", Net: "tcp", Err: os.ErrDeadlineExceeded}
		}},
		{"refused", false, false, func(context.Context) error { return errors.New("connect: connection refused") }},
		{"exit status", false, false, func(context.Context) error { return errors.New("exit status 1") }},
	}
	inUse := func(network, address string) (io.Closer, error) { return nil, errors.New("address in use") }
	found := func(file string) (string, error) { return "/usr/bin/" + file, nil }
	stateDir := t.TempDir() // empty: no control socket to find
	rapid.Check(t, func(t *rapid.T) {
		f := rapid.SampledFrom(failures).Draw(t, "failure")
		fail := func(ctx context.Context) error {
			if f.wait {
				<-ctx.Done()
			}
			return f.err(ctx)
		}
		opts := Options{
			GOOS: "linux", Addr: "127.0.0.1:9876", Listen: inUse, LookPath: found, ProbeTimeout: 2 * time.Millisecond,
			HTTPGet:    func(ctx context.Context, url string) (int, []byte, error) { return 0, nil, fail(ctx) },
			RunCommand: func(ctx context.Context, name string, args ...string) ([]byte, error) { return nil, fail(ctx) },
		}
		if !f.wait {
			opts.ProbeTimeout = time.Minute
		}
		e := newEnv(opts)

		listen := e.checkListen(stateDir)
		verdict := listen.Status == StatusFail || strings.Contains(listen.Summary, "non-Mewla")
		if f.late && verdict {
			t.Fatalf("%s: listen check gave a verdict: %+v", f.name, listen)
		}
		if !f.late && !verdict {
			t.Fatalf("%s: listen check concluded nothing from an answer: %+v", f.name, listen)
		}

		screen := e.checkScreen()
		missing := len(screen.Missing) > 0
		if f.late && (missing || !strings.Contains(screen.Summary, "did not answer in time")) {
			t.Fatalf("%s: Screen check gave a verdict: %+v", f.name, screen)
		}
		if !f.late && !missing {
			t.Fatalf("%s: Screen check concluded nothing from an answer: %+v", f.name, screen)
		}
	})
}
