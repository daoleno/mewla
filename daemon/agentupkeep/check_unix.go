//go:build linux || darwin

package agentupkeep

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/daoleno/mewla/daemon/applog"
	"github.com/daoleno/mewla/daemon/ghosttyvt"
	"github.com/daoleno/mewla/daemon/shellquote"
	"github.com/daoleno/mewla/daemon/watcher"
	"github.com/daoleno/mewla/daemon/work"
	"github.com/daoleno/mewla/daemon/workerproc"
)

// checkTimeout bounds one turn of a check. It takes about five seconds; a cold
// disk or a busy computer takes longer, and running out of it is no verdict
// about the version (errCheckLate).
const checkTimeout = 2 * time.Minute

const (
	// readyWait is how long the screen is waited for before the turn, and
	// settleWait how long one that shows the whole turn has to read as ready.
	readyWait  = 45 * time.Second
	settleWait = 10 * time.Second
)

// errCheckLate: the check did not finish in time, or could not run here. The
// version is not condemned; it is tried again another day.
var errCheckLate = errors.New("the check did not finish")

func late(err error) error { return fmt.Errorf("%w: %w", errCheckLate, err) }

// inputReady is how Mewla reads an agent's screen; tests replace it.
var inputReady = watcher.InputReady

// A bench is where a version is tried: a home of its own, so that it never
// sees the person's config, sign-in or conversations (a newer version changes
// those, and an older one may not read them afterwards), and a stand-in model
// on this computer.
type bench struct {
	dir, home, cwd string
	path           string
	env            []string
	model          *standInModel
}

func newBench(dir, path string) (*bench, error) {
	// Agents name their conversations by the folder as the system says it.
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		dir = real
	}
	b := &bench{dir: dir, home: filepath.Join(dir, "home"), cwd: filepath.Join(dir, "work"), path: path}
	tmp := filepath.Join(dir, "tmp")
	for _, folder := range []string{b.home, b.cwd, tmp} {
		if err := os.MkdirAll(folder, 0o700); err != nil {
			return nil, err
		}
	}
	model, err := newStandInModel()
	if err != nil {
		return nil, err
	}
	b.model = model
	// Nothing of the person's, and no way to the network: the model is here.
	b.env = []string{
		"HOME=" + b.home, "ZDOTDIR=" + b.home, "TMPDIR=" + tmp, "PATH=" + path,
		"SHELL=/bin/sh", "TERM=xterm-256color", "LANG=C.UTF-8", "STANDIN_KEY=k",
		"HTTP_PROXY=http://127.0.0.1:9", "HTTPS_PROXY=http://127.0.0.1:9", "NO_PROXY=127.0.0.1,localhost",
		"http_proxy=http://127.0.0.1:9", "https_proxy=http://127.0.0.1:9", "no_proxy=127.0.0.1,localhost",
	}
	return b, nil
}

// Close ends what still runs in the bench's home.
func (b *bench) Close() {
	b.model.Close()
	records, err := workerproc.Processes(true)
	if err != nil {
		return
	}
	for pid, p := range records {
		if p.UID != 0 && p.UID != os.Getuid() {
			continue
		}
		if pid != os.Getpid() && slices.Contains(workerproc.Environ(pid), "HOME="+b.home) {
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
	}
}

// write puts a file into the bench's home.
func (b *bench) write(name, content string) error {
	path := filepath.Join(b.home, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(content), 0o600)
}

// command is the launch line of a delegated Worker with program.
func (b *bench) command(provider, program, resume string) (string, error) {
	command := shellquote.Word(program)
	var err error
	if resume != "" {
		if command, err = work.WithProviderResumeToken(provider, command, resume); err != nil {
			return "", err
		}
	}
	if command, err = work.PrepareDelegatedCommand(provider, command); err != nil {
		return "", err
	}
	return work.PrepareDelegatedWorkspace(command, b.cwd, map[string]string{"HOME": b.home, "CODEX_HOME": filepath.Join(b.home, ".codex"), "CLAUDE_CONFIG_DIR": ""})
}

// tryout is how one agent is tried.
type tryout struct {
	says *regexp.Regexp
	// setup points the agent at the bench's model.
	setup func(ctx context.Context, b *bench, program string) error
	// turn starts program as Mewla starts a Worker's, in the conversation
	// resume when it is not "", and has it do one turn. It returns the
	// conversation, and the screen, still open.
	turn func(ctx context.Context, b *bench, program, resume string) (string, *screenProgram, error)
	// beside has an open old one do another turn next to the new version.
	beside func(ctx context.Context, b *bench, program, id string, old *screenProgram) error
}

// check tries a version: it does one turn from the start, and goes on with a
// conversation of the version that runs now, as a Session that is started
// again does.
func (a tryout) check(ctx context.Context, t trial) (verdict, error) {
	if !ghosttyvt.Available() {
		return verdict{}, late(errors.New("this Mewla has no terminal engine"))
	}
	version, err := a.fresh(ctx, t, t.Program)
	if err != nil && t.Old != "" && ctx.Err() == nil {
		// Whose fault it is, says the version that runs now.
		if _, oldErr := a.fresh(ctx, t, t.Old); oldErr != nil {
			return verdict{Version: version}, late(fmt.Errorf("the version that runs now does not pass either (%.200v): %w", oldErr, err))
		}
		first := err
		if version, err = a.fresh(ctx, t, t.Program); err != nil {
			// Twice, with the other one well in between: slow is no excuse.
			return verdict{Version: version}, fmt.Errorf("%.600v", errors.Join(first, err))
		}
	}
	if err != nil || t.Old == "" {
		return verdict{Version: version, Resumes: err == nil}, err
	}
	return a.goOn(ctx, t, version)
}

func (a tryout) bench(ctx context.Context, t trial, program string) (*bench, func(), error) {
	dir, err := os.MkdirTemp(t.Dir, "bench-")
	if err != nil {
		return nil, nil, late(err)
	}
	b, err := newBench(dir, t.PATH)
	if err != nil {
		return nil, nil, late(err)
	}
	done := func() {
		b.Close()
		_ = os.RemoveAll(dir)
	}
	if err := a.setup(ctx, b, program); err != nil {
		done()
		return nil, nil, err
	}
	return b, done, nil
}

// fresh has program do one turn in a home of its own.
func (a tryout) fresh(ctx context.Context, t trial, program string) (string, error) {
	limited, cancel := context.WithTimeout(ctx, checkTimeout)
	defer cancel()
	b, done, err := a.bench(limited, t, program)
	if err != nil {
		return "", err
	}
	defer done()
	version, err := versionIn(limited, a.says, program, b.env)
	if err != nil {
		return "", err
	}
	_, screen, err := a.turn(limited, b, program, "")
	if screen != nil {
		screen.Close()
	}
	if err != nil && limited.Err() != nil && !errors.Is(err, errCheckLate) {
		err = late(err)
	}
	return version, err
}

// goOn has the old version do a turn and the new one the next.
func (a tryout) goOn(ctx context.Context, t trial, version string) (verdict, error) {
	passed := verdict{Version: version}
	oldCtx, cancel := context.WithTimeout(ctx, checkTimeout)
	defer cancel()
	b, done, err := a.bench(oldCtx, t, t.Old)
	if err != nil {
		return passed, err
	}
	defer done()
	id, screen, err := a.turn(oldCtx, b, t.Old, "")
	if err == nil && id != "" && a.beside != nil {
		if err := a.beside(oldCtx, b, t.Program, id, screen); err != nil {
			logger.Info("an open one of the version before does not go on beside the new one", "version", version, applog.Err(err))
			passed.Closed = true
		}
	}
	if screen != nil {
		screen.Close()
	}
	if err != nil || id == "" {
		// The new one works, and this cannot be asked of it.
		logger.Info("the version that runs now does no turn to go on from", "version", version, applog.Err(err))
		passed.Closed = a.beside != nil
		return passed, ctx.Err()
	}
	resume := func() error {
		limited, cancel := context.WithTimeout(ctx, checkTimeout)
		defer cancel()
		_, screen, err := a.turn(limited, b, t.Program, id)
		if screen != nil {
			screen.Close()
		}
		if err != nil && limited.Err() != nil {
			err = late(err)
		}
		return err
	}
	if err := resume(); err != nil {
		if errors.Is(err, errCheckLate) && ctx.Err() == nil {
			err = resume()
		}
		if err != nil {
			return passed, fmt.Errorf("it does not go on with a conversation of the version before: %w", err)
		}
	}
	passed.Resumes = true
	return passed, nil
}

// sent is one message on its way, for turnOn.
type sent struct {
	command string
	// send submits the message; it is typed when nil.
	send func(ctx context.Context, screen *screenProgram) error
	// over reports whether the agent says that the turn has ended; nil when
	// the end of it shows in the conversation alone.
	over func(ctx context.Context) (bool, error)
	// read is Mewla's reading of the conversation.
	read func(ctx context.Context) (string, work.CodexConversation, error)
	// ends says more about a program that ended.
	ends func(err error) error
}

// turnOn has the agent on screen do one turn, and Mewla read it.
func (b *bench) turnOn(ctx context.Context, screen *screenProgram, s sent) (string, error) {
	ends := s.ends
	if ends == nil {
		ends = func(err error) error { return err }
	}
	word := b.model.begin()
	reads := func(text string) bool { return inputReady(s.command, text) }
	// Time alone is no verdict: a busy computer draws late. A screen that
	// Mewla cannot read is one that shows the whole turn and still does not
	// read as ready.
	ready, err := screen.waitFor(ctx, readyWait, reads)
	if err != nil {
		return "", ends(err)
	}
	if s.send == nil {
		err = screen.say(ctx, "Check")
	} else {
		err = s.send(ctx, screen)
	}
	if err != nil {
		return "", ends(fmt.Errorf("it takes no message: %w", err))
	}
	for over := false; !over; {
		answered, ran := b.model.state()
		if answered && !ran {
			return "", errors.New("the turn's command did not run")
		}
		if answered {
			if s.over == nil {
				break
			}
			if over, err = s.over(ctx); err != nil {
				return "", err
			}
		}
		if ended, err := screen.waitFor(ctx, 100*time.Millisecond, func(string) bool { return over }); err != nil {
			return "", ends(err)
		} else if !ended && ctx.Err() != nil {
			if answered {
				return "", errors.New("the turn does not end")
			}
			return "", fmt.Errorf("the turn did not reach its model:\n%s", screen.text())
		}
	}
	id, err := b.read(ctx, word, s.read)
	if err != nil {
		return "", err
	}
	if ready {
		return id, nil
	}
	if shown, err := screen.waitFor(ctx, checkTimeout, func(text string) bool { return strings.Contains(text, word) }); err != nil {
		return "", err
	} else if !shown {
		return "", late(errors.New("its screen does not show the turn"))
	}
	ready, err = screen.waitFor(ctx, settleWait, reads)
	if err == nil && !ready {
		err = fmt.Errorf("Mewla does not read its screen as ready:\n%s", screen.text())
	}
	return id, err
}

// read waits until Mewla finds the turn in the conversation: the command with
// what it printed, and the last words.
func (b *bench) read(ctx context.Context, word string, read func(ctx context.Context) (string, work.CodexConversation, error)) (string, error) {
	limited, cancel := context.WithTimeout(ctx, 3*settleWait)
	defer cancel()
	for {
		id, conversation, err := read(limited)
		ran, said := false, false
		for _, event := range conversation.Events {
			ran = ran || strings.Contains(event.Output+event.Body, checkWord)
			said = said || strings.Contains(event.Body, word)
		}
		if err == nil && ran && said {
			return id, nil
		}
		if pause(limited, 200*time.Millisecond) != nil {
			if err == nil {
				err = fmt.Errorf("%d entries, the command %t, the reply %t %s", len(conversation.Events), ran, said, conversation.Reason)
			}
			return "", fmt.Errorf("Mewla does not find the turn in its conversation: %w", err)
		}
	}
}
