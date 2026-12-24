//go:build linux || darwin

package agentupkeep

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"syscall"
	"time"

	"github.com/creack/pty"

	"github.com/daoleno/mewla/daemon/ghosttyvt"
)

// screenProgram is a program in a terminal of its own, read as a Session's is.
type screenProgram struct {
	cmd  *exec.Cmd
	pty  *os.File
	term *ghosttyvt.Terminal
	done chan struct{}
}

func startScreen(command, dir string, env []string) (*screenProgram, error) {
	const cols, rows = 100, 36
	term, err := ghosttyvt.New(ghosttyvt.Options{Cols: cols, Rows: rows})
	if err != nil {
		return nil, err
	}
	cmd := exec.Command("/bin/sh", "-c", command)
	cmd.Dir, cmd.Env = dir, env
	file, err := pty.StartWithSize(cmd, &pty.Winsize{Cols: cols, Rows: rows})
	if err != nil {
		term.Close()
		return nil, err
	}
	s := &screenProgram{cmd: cmd, pty: file, term: term, done: make(chan struct{})}
	go func() {
		defer close(s.done)
		buf := make([]byte, 32<<10)
		for {
			n, err := file.Read(buf)
			if n > 0 {
				if out := term.Write(buf[:n]); len(out.Reply) > 0 {
					_, _ = file.Write(out.Reply)
				}
			}
			if err != nil {
				return
			}
		}
	}()
	return s, nil
}

func (s *screenProgram) text() string {
	text, _ := s.term.Capture(ghosttyvt.CaptureOptions{Scope: ghosttyvt.ScopeScreen, Trim: true})
	return text
}

// waitFor reports whether the screen comes to look like what is wanted within
// limit. It is an error when the program ends.
func (s *screenProgram) waitFor(ctx context.Context, limit time.Duration, wanted func(text string) bool) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	for {
		if wanted(s.text()) {
			return true, nil
		}
		select {
		case <-s.done:
			return false, fmt.Errorf("it ends at start:\n%s", s.text())
		default:
		}
		if pause(ctx, 150*time.Millisecond) != nil {
			return false, nil
		}
	}
}

func (s *screenProgram) Close() {
	// pty.Start made it a session leader: its group is its own pid.
	_ = syscall.Kill(-s.cmd.Process.Pid, syscall.SIGKILL)
	_ = s.cmd.Wait()
	_ = s.pty.Close()
	<-s.done
	s.term.Close()
}

// say types a message as Mewla does: pasted, and sent with Enter once the
// composer has it.
func (s *screenProgram) say(ctx context.Context, text string) error {
	if _, err := s.pty.WriteString("\x1b[200~" + text + "\x1b[201~"); err != nil {
		return err
	}
	if err := pause(ctx, 500*time.Millisecond); err != nil {
		return err
	}
	_, err := s.pty.WriteString("\r")
	return err
}
