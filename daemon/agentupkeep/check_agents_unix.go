//go:build linux || darwin

package agentupkeep

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/daoleno/mewla/daemon/agentevents/codex"
	"github.com/daoleno/mewla/daemon/agentevents/pi"
	"github.com/daoleno/mewla/daemon/codexctl"
	"github.com/daoleno/mewla/daemon/opencodeapi"
	"github.com/daoleno/mewla/daemon/platform"
	"github.com/daoleno/mewla/daemon/shellquote"
	"github.com/daoleno/mewla/daemon/work"
)

// How each agent is tried: pointed at the bench's model, started and given its
// message the way Mewla does it, and read by Mewla's own reader.

func checkCodex(ctx context.Context, t trial, mewla string) (verdict, error) {
	return codexTryout(mewla).check(ctx, t)
}

func checkGrok(ctx context.Context, t trial) (verdict, error) { return grokTryout.check(ctx, t) }
func checkPi(ctx context.Context, t trial) (verdict, error)   { return piTryout.check(ctx, t) }
func checkOpenCode(ctx context.Context, t trial) (verdict, error) {
	return opencodeTryout.check(ctx, t)
}
func checkClaude(ctx context.Context, t trial) (verdict, error) { return claudeTryout.check(ctx, t) }

// loaded is Mewla's reading of a conversation at path.
func loaded(provider, id, path string) (work.CodexConversation, error) {
	return work.LoadHostConversationByIdentity(work.HostTranscriptIdentity{Provider: provider, SessionID: id, Path: path})
}

// codexTryout is Codex's; mewla is this mewla's own binary, for the launch's
// server wait.
func codexTryout(mewla string) tryout {
	return tryout{
		says: codexSays,
		setup: func(ctx context.Context, b *bench, program string) error {
			b.env = append(b.env, "CODEX_HOME="+filepath.Join(b.home, ".codex"))
			if err := b.write(".codex/config.toml", fmt.Sprintf("model = \"stand-in\"\nmodel_provider = \"standin\"\n[model_providers.standin]\nname = \"standin\"\nbase_url = %q\nwire_api = \"responses\"\nenv_key = \"STANDIN_KEY\"\n[analytics]\nenabled = false\n", b.model.URL+"/v1")); err != nil {
				return late(err)
			}
			return nil
		},
		turn: func(ctx context.Context, b *bench, program, resume string) (string, *screenProgram, error) {
			if resume == "" {
				if err := codexListsModels(ctx, program, b.env); err != nil {
					return "", nil, err
				}
			}
			command, err := b.command(work.WorkerProviderCodex, program, "")
			if err == nil && resume != "" {
				command, err = work.RelaunchCommand(work.WorkerProviderCodex, command, resume)
			}
			if err != nil {
				return "", nil, late(err)
			}
			ctl := filepath.Join(b.dir, "ctl")
			if err := os.MkdirAll(ctl, 0o700); err != nil {
				return "", nil, late(err)
			}
			adapter := codex.Adapter{ControlDir: ctl, Mewla: mewla}
			launch, err := adapter.PrepareLaunch(command)
			if resume != "" {
				launch, err = adapter.PrepareRelaunch(command, "")
			}
			if err != nil || launch.Control == "" {
				return "", nil, late(fmt.Errorf("the launch was not wrapped: %v", err))
			}
			defer func() {
				// Its socket may be outside the bench (platform.SocketPath).
				for _, path := range []string{launch.Control, codex.ControlLogPath(launch.Control), codex.ControlPidPath(launch.Control)} {
					_ = os.Remove(path)
				}
			}()
			screen, err := startScreen(launch.Command, b.cwd, b.env)
			if err != nil {
				return "", nil, late(err)
			}
			started := time.Now()
			said := func(err error) error { return fmt.Errorf("%w\n%s", err, tailOf(codex.ControlLogPath(launch.Control))) }
			var client *codexctl.Client
			var thread string
			defer func() {
				if client != nil {
					client.Close()
				}
			}()
			id, err := b.turnOn(ctx, screen, sent{
				command: command,
				send: func(ctx context.Context, _ *screenProgram) (err error) {
					client, thread, err = codexSends(ctx, launch.Control)
					return err
				},
				over: func(ctx context.Context) (bool, error) {
					// The turn is over for Mewla once the server says so.
					status, err := client.ReadStatus(ctx, thread, "")
					return err == nil && status.Thread != nil && status.Thread.State == "idle", nil
				},
				read: func(ctx context.Context) (string, work.CodexConversation, error) {
					paths, _ := filepath.Glob(filepath.Join(b.home, ".codex", "sessions", "*", "*", "*", "*-"+thread+".jsonl"))
					if len(paths) == 0 {
						return thread, work.CodexConversation{Reason: "no conversation"}, nil
					}
					conversation, err := loaded(work.WorkerProviderCodex, thread, paths[0])
					return thread, conversation, err
				},
				ends: func(err error) error {
					// Its launch waits this long for its server, and it ends
					// without. A server that has no such option is a verdict,
					// one that is slow is not.
					if time.Since(started) >= codex.ServerWaitTimeout && codexServes(ctx, program, b.env) == nil {
						return late(fmt.Errorf("its server did not come up in time: %w", err))
					}
					return said(err)
				},
			})
			return id, screen, err
		},
	}
}

// codexServes asks for the option of Codex's server that Mewla's launch needs.
func codexServes(ctx context.Context, program string, env []string) error {
	cmd := exec.CommandContext(ctx, program, "app-server", "--listen", "stdio://", "--help")
	cmd.Env, cmd.WaitDelay = env, 2*time.Second
	err := cmd.Run()
	if noVerdict(err) {
		return nil
	}
	return err
}

func tailOf(path string) string {
	raw, _ := os.ReadFile(path)
	if len(raw) > 600 {
		raw = raw[len(raw)-600:]
	}
	return strings.TrimSpace(string(raw))
}

// codexListsModels: the list behind Mewla's pickers is there and not empty.
func codexListsModels(ctx context.Context, program string, env []string) error {
	cmd := exec.CommandContext(ctx, program, "debug", "models", "--bundled")
	cmd.Env, cmd.WaitDelay = env, 2*time.Second
	out, err := cmd.Output()
	if err != nil {
		if noVerdict(err) {
			err = late(err)
		}
		return fmt.Errorf("it does not list its models: %w", err)
	}
	var list struct {
		Models []struct {
			Slug string `json:"slug"`
		} `json:"models"`
	}
	if err := json.Unmarshal(out, &list); err != nil || len(list.Models) == 0 || list.Models[0].Slug == "" {
		return errors.New("its model list does not read as before")
	}
	return nil
}

// codexSends sends one message the way Mewla does.
func codexSends(ctx context.Context, socket string) (*codexctl.Client, string, error) {
	var client *codexctl.Client
	for client == nil {
		var err error
		client, err = codexctl.Open(ctx, socket, codexctl.DialOptions{})
		// Not there yet: until the whole check is late.
		if errors.Is(err, codexctl.ErrConnect) && pause(ctx, 250*time.Millisecond) == nil {
			continue
		}
		if err != nil {
			return nil, "", fmt.Errorf("its control connection does not answer: %w", err)
		}
	}
	for {
		ids, err := client.LoadedThreadIDs(ctx)
		if err != nil {
			return client, "", fmt.Errorf("its thread list does not read: %w", err)
		}
		if len(ids) > 0 {
			_, err := client.StartTurn(ctx, ids[0], "mewla-check", "Check", nil)
			return client, ids[0], err
		}
		if pause(ctx, 100*time.Millisecond) != nil {
			return client, "", errors.New("it started no thread")
		}
	}
}

var grokTryout = tryout{
	says: grokSays,
	setup: func(_ context.Context, b *bench, _ string) error {
		if err := b.write(".grok/config.toml", fmt.Sprintf("[cli]\nauto_update = false\n[models]\ndefault = \"stand-in\"\n[model.stand-in]\nmodel = \"stand-in\"\nbase_url = %q\nenv_key = \"STANDIN_KEY\"\napi_backend = \"responses\"\ncontext_window = 200000\n[features]\ntelemetry = false\n", b.model.URL+"/v1")); err != nil {
			return late(err)
		}
		return nil
	},
	turn: func(ctx context.Context, b *bench, program, resume string) (string, *screenProgram, error) {
		return b.typed(ctx, work.WorkerProviderGrok, program, resume, func(context.Context) (string, work.CodexConversation, error) {
			dirs, _ := filepath.Glob(filepath.Join(b.home, ".grok", "sessions", "*", "*", "chat_history.jsonl"))
			for _, path := range dirs {
				dir := filepath.Dir(path)
				if id := filepath.Base(dir); resume == "" || id == resume {
					conversation, err := loaded(work.WorkerProviderGrok, id, dir)
					return id, conversation, err
				}
			}
			return "", work.CodexConversation{Reason: "no conversation"}, nil
		})
	},
}

// typed has a program that takes its messages on its screen do one turn.
func (b *bench) typed(ctx context.Context, provider, program, resume string, read func(ctx context.Context) (string, work.CodexConversation, error)) (string, *screenProgram, error) {
	command, err := b.command(provider, program, resume)
	if err != nil {
		return "", nil, late(err)
	}
	screen, err := startScreen(command, b.cwd, b.env)
	if err != nil {
		return "", nil, late(err)
	}
	id, err := b.turnOn(ctx, screen, sent{command: command, read: read})
	return id, screen, err
}

var claudeTryout = tryout{
	says: claudeSays,
	setup: func(_ context.Context, b *bench, _ string) error {
		b.env = append(b.env, "ANTHROPIC_BASE_URL="+b.model.URL, "ANTHROPIC_AUTH_TOKEN=k", "DISABLE_AUTOUPDATER=1", "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1")
		if err := errors.Join(
			b.write(".claude.json", `{"hasCompletedOnboarding":true,"theme":"dark"}`),
			b.write(".claude/settings.json", `{"skipDangerousModePermissionPrompt":true}`),
		); err != nil {
			return late(err)
		}
		return nil
	},
	turn: func(ctx context.Context, b *bench, program, resume string) (string, *screenProgram, error) {
		if resume == "" {
			models, err := work.ReadClaudeModels(ctx, shellquote.Word(program), b.cwd, b.env)
			if err != nil {
				return "", nil, fmt.Errorf("Claude Code did not list its models: %w", err)
			}
			if len(models) == 0 {
				return "", nil, errors.New("Claude Code listed no models")
			}
		}
		// The versions Claude Code keeps are files named by their number.
		named := filepath.Join(b.dir, "bin", "claude")
		if filepath.Base(program) != "claude" {
			if err := errors.Join(os.MkdirAll(filepath.Dir(named), 0o700), os.Symlink(program, named)); err != nil {
				return "", nil, late(err)
			}
			program = named
		}
		return b.typed(ctx, work.WorkerProviderClaude, program, resume, func(context.Context) (string, work.CodexConversation, error) {
			paths, _ := filepath.Glob(filepath.Join(b.home, ".claude", "projects", "*", "*.jsonl"))
			for _, path := range paths {
				if id := strings.TrimSuffix(filepath.Base(path), ".jsonl"); resume == "" || id == resume {
					conversation, err := loaded(work.WorkerProviderClaude, id, path)
					return id, conversation, err
				}
			}
			return "", work.CodexConversation{Reason: "no conversation"}, nil
		})
	},
}

var piTryout = tryout{
	says: piSays,
	setup: func(_ context.Context, b *bench, _ string) error {
		// With thinking, as the models people use: its line ends in the level.
		models, _ := json.Marshal(object{"providers": object{"standin": object{"baseUrl": b.model.URL + "/v1", "api": "openai-responses", "apiKey": "k", "models": []any{object{"id": "stand-in", "reasoning": true}}}}})
		if err := errors.Join(
			b.write(".pi/agent/models.json", string(models)),
			b.write(".pi/agent/settings.json", `{"defaultProvider":"standin","defaultModel":"stand-in","defaultProjectTrust":"always"}`),
		); err != nil {
			return late(err)
		}
		return nil
	},
	turn: func(ctx context.Context, b *bench, program, resume string) (string, *screenProgram, error) {
		session := resume
		if session == "" {
			session = filepath.Join(b.dir, "conversation.jsonl")
		}
		command, err := b.command(work.WorkerProviderPi, program, session)
		if err != nil {
			return "", nil, late(err)
		}
		socket := platform.SocketPath(filepath.Join(b.dir, "pi.sock"))
		_ = os.Remove(socket)
		if err := platform.EnsureSocketDir(socket); err != nil {
			return "", nil, late(err)
		}
		listener, err := net.Listen("unix", socket)
		if err != nil {
			return "", nil, late(err)
		}
		defer listener.Close()
		extension := filepath.Join(b.dir, "pi-extension.js")
		if err := pi.WriteExtension(extension, socket); err != nil {
			return "", nil, late(err)
		}
		launch, err := pi.Adapter{ExtensionPath: extension}.PrepareLaunch(command)
		if err != nil || !strings.Contains(launch.Command, extension) {
			return "", nil, late(fmt.Errorf("the launch was not wrapped: %v", err))
		}
		screen, err := startScreen(launch.Command, b.cwd, b.env)
		if err != nil {
			return "", nil, late(err)
		}
		hello, ended := make(chan net.Conn, 1), make(chan error, 1)
		go piListens(listener, hello, ended)
		id, err := b.turnOn(ctx, screen, sent{
			command: command,
			send: func(ctx context.Context, _ *screenProgram) error {
				select {
				case conn := <-hello:
					_, err := fmt.Fprintln(conn, `{"t":"send","id":"1","text":"Check"}`)
					return err
				case <-screen.done:
					return fmt.Errorf("it ends at start:\n%s", screen.text())
				case <-ctx.Done():
					return errors.New("Mewla's extension does not report")
				}
			},
			over: func(context.Context) (bool, error) {
				select {
				case err := <-ended:
					return true, err
				default:
					return false, nil
				}
			},
			read: func(context.Context) (string, work.CodexConversation, error) {
				conversation, err := loaded(work.WorkerProviderPi, session, session)
				return session, conversation, err
			},
		})
		return id, screen, err
	},
}

// piListens is the daemon's end of the extension's socket.
func piListens(listener net.Listener, hello chan<- net.Conn, ended chan<- error) {
	conn, err := listener.Accept()
	if err != nil {
		return
	}
	defer conn.Close()
	lines := bufio.NewScanner(conn)
	lines.Buffer(nil, 4<<20)
	for lines.Scan() {
		message, err := pi.ParseMessage(lines.Bytes())
		if err != nil {
			continue
		}
		switch message.T {
		case "hello":
			select {
			case hello <- conn:
			default:
			}
		case "turn_end":
			if message.Aborted || message.Stop == "error" {
				err = fmt.Errorf("the turn failed: %.200s", message.Error)
			}
			ended <- err
			return
		case "send_failed":
			ended <- fmt.Errorf("it takes no message: %.200s", message.Error)
			return
		}
	}
}

var opencodeTryout = tryout{
	says: opencodeSays,
	setup: func(_ context.Context, b *bench, _ string) error {
		// Its service has a fixed port, which the person's has.
		free, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return late(err)
		}
		port := free.Addr().(*net.TCPAddr).Port
		_ = free.Close()
		settings, _ := json.Marshal(object{
			"update": "disable", "model": "standin/stand-in",
			"providers": object{"standin": object{
				"name": "standin", "package": "@opencode/ai/providers/openai",
				"settings": object{"baseURL": b.model.URL + "/v1", "apiKey": "k"},
				"models":   object{"stand-in": object{"name": "stand-in"}},
			}},
		})
		if err := errors.Join(
			b.write(".config/opencode/opencode.json", string(settings)),
			b.write(".config/opencode/service.json", fmt.Sprintf(`{"port":%d}`, port)),
		); err != nil {
			return late(err)
		}
		return nil
	},
	turn: func(ctx context.Context, b *bench, program, resume string) (string, *screenProgram, error) {
		command, err := b.command(work.WorkerProviderOpenCode, program, resume)
		if err != nil {
			return "", nil, late(err)
		}
		id := work.OpenCodeOwnedSessionID(command)
		screen, err := startScreen(command, b.cwd, b.env)
		if err != nil {
			return "", nil, late(err)
		}
		api := opencodeapi.WithBinary(ctx, program, b.env)
		message := sent{command: command, read: func(context.Context) (string, work.CodexConversation, error) { return opencodeReads(api, id) }}
		if resume != "" {
			// A conversation that is there gets its messages through the
			// service; the first one makes it, and is typed.
			message.send = func(context.Context, *screenProgram) error { return opencodeSends(api, id) }
		}
		id, err = b.turnOn(ctx, screen, message)
		return id, screen, err
	},
	beside: func(ctx context.Context, b *bench, program, id string, old *screenProgram) error {
		if _, err := tool(ctx, askTimeout, b.env, program, "service", "restart"); err != nil {
			return err
		}
		api := opencodeapi.WithBinary(ctx, program, b.env)
		word := b.model.begin()
		if err := opencodeSends(api, id); err != nil {
			return err
		}
		if shown, err := old.waitFor(ctx, 3*settleWait, func(text string) bool { return strings.Contains(text, word) }); err != nil {
			return err
		} else if !shown {
			return fmt.Errorf("its screen does not show the next turn:\n%s", old.text())
		}
		return nil
	},
}

func opencodeReads(ctx context.Context, id string) (string, work.CodexConversation, error) {
	messages, err := opencodeapi.ListMessages(ctx, id, "")
	if err != nil {
		return "", work.CodexConversation{}, err
	}
	return id, work.OpenCodeConversation(id, messages), nil
}

func opencodeSends(ctx context.Context, id string) error {
	live, err := opencodeapi.OpenLive(ctx)
	if err != nil {
		return err
	}
	_, err = live.Prompt(ctx, id, fmt.Sprintf("msg_mewla%d", time.Now().UnixNano()), "Check")
	return err
}

// checkAgy can check the actual ACP protocol, but cannot continue a
// conversation without a Google sign-in. Never mark this verdict resumable.
func checkAgy(ctx context.Context, t trial) (verdict, error) {
	ctx, cancel := context.WithTimeout(ctx, askTimeout)
	defer cancel()
	b, err := newBench(t.Dir, t.PATH)
	if err != nil {
		return verdict{}, late(err)
	}
	defer b.Close()
	b.env = append(b.env, "AGY_CLI_DISABLE_AUTO_UPDATE=true")
	version, err := versionIn(ctx, agySays, t.Program, b.env)
	if err != nil {
		return verdict{}, err
	}
	err = work.CheckAntigravityACP(ctx, t.Program, b.cwd, b.env, version)
	if ctx.Err() != nil {
		return verdict{}, late(ctx.Err())
	}
	return verdict{Version: version}, err
}
