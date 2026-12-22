package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/daoleno/mewla/daemon/auth"
	"github.com/daoleno/mewla/daemon/brain"
	"github.com/daoleno/mewla/daemon/comics"
	"github.com/daoleno/mewla/daemon/connections"
	"github.com/daoleno/mewla/daemon/control"
	"github.com/daoleno/mewla/daemon/friends"
	"github.com/daoleno/mewla/daemon/watch"
	"github.com/daoleno/mewla/daemon/work"
)

// comicMaker is the comics of this computer (daemon/comics) with its switch.
type comicMaker struct {
	*comics.Manager
	stateDir string
	plugins  pluginHandler
	friends  *friends.Local
}

type pluginHandler func(context.Context, connections.Request) (connections.Response, error)

// comicWriterModel scripts a comic; the row "Comics" of routing.md picks
// another, and "Comics check" another reader for what is private.
const comicWriterModel = "opus"

// startComics makes the comics of this computer and goes on with the ones a
// restart cut short.
func startComics(ctx context.Context, authManager *auth.Manager, brainService *brain.Service, brainStore *brain.Store, brainRoot string, plugins *connections.Manager) (*comicMaker, error) {
	stateDir := authManager.StorageDir()
	handle := comicPlugins(plugins.Handle)
	preferred := func() string { return work.InferWorkerProvider(brainService.HostExecutor().Command) }
	ask := func(task, model, budget string) comics.AskFunc {
		asker := watch.NewAsker(watch.AskerOptions{
			Task: task, RoutingPath: brainStore.RoutingGuidePath(), Workdir: filepath.Join(brainRoot, "judge-comics"),
			Preferred: preferred, BudgetUSD: budget, Effort: "low", Model: model,
		})
		return func(ctx context.Context, system, prompt, schema string, images []string) (json.RawMessage, error) {
			if brain.HostOff() {
				return nil, errors.New("no agent runs on this computer")
			}
			answer, _, err := asker.AskImages(ctx, system, prompt, schema, images)
			return answer, err
		}
	}
	local := &friends.Local{StateDir: stateDir, Auth: authManager}
	maker := &comicMaker{stateDir: stateDir, plugins: handle, friends: local, Manager: &comics.Manager{
		Dir:   comics.Dir(stateDir),
		Write: ask("Comics", comicWriterModel, "1"), List: ask("Comics check", "", "0.5"),
		Artist: newComicArtist(handle),
		Known: func(text string) []string {
			var out []string
			for _, finding := range local.Scrubber("").Check(text) {
				if finding.Kind != "length" && finding.Kind != "empty" {
					out = append(out, finding.Reason)
				}
			}
			return out
		},
		Show: func(view comics.View) error {
			raw, err := json.Marshal(view)
			if err != nil {
				return err
			}
			body := view.Say
			for _, take := range view.Takes {
				if len(take.Captions) > 0 {
					body = strings.Join(take.Captions, "\n")
				}
			}
			if body == "" {
				body = "A comic is being drawn."
			}
			return brainService.ShowComic(view.ID, "Comic", body, string(raw), time.Now().UTC())
		},
	}}
	return maker, maker.Start(ctx)
}

// comicPlugins is handle, or, for a proof on a daemon of its own, the plugins
// of the daemon behind the control socket MEWLA_COMICS_PLUGINS_SOCKET names, so
// no sign-in is ever copied.
func comicPlugins(handle pluginHandler) pluginHandler {
	socket := strings.TrimSpace(os.Getenv("MEWLA_COMICS_PLUGINS_SOCKET"))
	if socket == "" {
		return handle
	}
	return func(_ context.Context, request connections.Request) (connections.Response, error) {
		response, err := control.CallWithTimeout(socket, control.Request{Type: "connections", ConnectionRequest: &request}, connections.MaxCallTimeout+time.Minute)
		switch {
		case err != nil:
			return connections.Response{}, err
		case response.Error != nil:
			return connections.Response{}, errors.New(response.Error.Message)
		case response.Connections == nil:
			return connections.Response{}, errors.New("the plugins did not answer")
		}
		return *response.Connections, nil
	}
}

// comicAccounts are the connected Onlora accounts and what each may be asked.
func comicAccounts(ctx context.Context, handle pluginHandler) ([]comics.Account, error) {
	response, err := handle(ctx, connections.Request{Action: "list"})
	if err != nil {
		return nil, err
	}
	var out []comics.Account
	for _, account := range response.Accounts {
		if account.Integration != "onlora" || !account.Enabled || account.Status == "disconnected" {
			continue
		}
		tools, err := handle(ctx, connections.Request{Action: "describe", ID: account.ID})
		if err != nil {
			return nil, err
		}
		allowed := map[string]bool{}
		for _, tool := range tools.Matches {
			allowed[tool.Name] = tool.Allowed
		}
		out = append(out, comics.Account{ID: account.ID, Allowed: allowed})
	}
	return out, nil
}

func newComicArtist(handle pluginHandler) *comics.Artist {
	return &comics.Artist{
		Accounts: func(ctx context.Context) ([]comics.Account, error) { return comicAccounts(ctx, handle) },
		Call: func(ctx context.Context, account, tool string, args map[string]any) (json.RawMessage, error) {
			raw, err := json.Marshal(args)
			if err != nil {
				return nil, err
			}
			response, err := handle(ctx, connections.Request{Action: "invoke", ID: account, Tool: tool, Arguments: raw})
			if err != nil {
				return nil, err
			}
			if len(response.Result) == 0 {
				return nil, errors.New("Onlora sent no answer")
			}
			return response.Result, nil
		},
	}
}

// Setting is the Labs switch.
func (c *comicMaker) Setting() comics.Setting { return comics.ReadSetting(c.stateDir) }

// Set turns comics on or off. Turning them on is the person's yes to the two
// tools that draw them on their Onlora account, and to nothing else there:
// every other tool stays as it is. Off takes the same two back.
func (c *comicMaker) Set(ctx context.Context, on bool, pet string) error {
	if err := comics.WriteSetting(c.stateDir, comics.Setting{Enabled: on, Pet: comics.Pet(pet)}); err != nil {
		return errors.New("The setting could not be saved.")
	}
	// Without an account, or with one that does not answer now, the switch
	// still stands: Ready says what is missing.
	_ = allowComics(ctx, c.plugins, on)
	return nil
}

func allowComics(ctx context.Context, handle pluginHandler, on bool) error {
	accounts, err := comicAccounts(ctx, handle)
	if err != nil {
		return err
	}
	for _, account := range accounts {
		if _, known := account.Allowed[comics.Tools[0]]; !known && on {
			// The tools are newer than the list this computer has.
			if _, err := handle(ctx, connections.Request{Action: "updates", ID: account.ID}); err != nil {
				return err
			}
		}
		if _, err := handle(ctx, connections.Request{Action: "policy", ID: account.ID, Tools: comics.Tools, Allowed: on}); err != nil {
			return err
		}
	}
	return nil
}

// Ready says whether a connected account may draw comics now.
func (c *comicMaker) Ready(ctx context.Context) bool {
	accounts, err := comicAccounts(ctx, c.plugins)
	if err != nil {
		return false
	}
	for _, account := range accounts {
		if account.Allowed[comics.Tools[0]] && account.Allowed[comics.Tools[1]] {
			return true
		}
	}
	return false
}

// Draft keeps an ending as a Friends draft: Friends' own checks hold it, and
// only the person posts it.
func (c *comicMaker) Draft(ctx context.Context, id string, take int, mark bool) error {
	if _, on := c.friends.Enabled(); !on {
		return errors.New("Friends is off.")
	}
	view, err := c.Get(id)
	if err != nil || take < 0 || take >= len(view.Takes) || view.Takes[take].Picture == "" {
		return errors.New("This comic is not drawn yet.")
	}
	shown := view.Takes[take]
	picture := shown.Picture
	if mark {
		picture = shown.Marked
	}
	text := shown.Title
	if text == "" || c.friends.Check(text) != nil {
		// The title is the agent's own and was never held to anything.
		text = "A comic"
	}
	if _, err := c.friends.SubmitMedia(ctx, text, "a comic", []string{picture}); err != nil {
		return errors.New("Friends would not take it: " + err.Error())
	}
	return nil
}

// handleComic is `mewla comic make`: Brain asks for a comic the person asked
// for in Chat.
func (a *controlApp) handleComic(req control.Request) control.Response {
	if a.comics == nil {
		return control.ErrorResponse("comics_unavailable", "Comics are not running")
	}
	setting := a.comics.Setting()
	if !setting.Enabled {
		return control.ErrorResponse("comics_off", "Comics are off: the person turns them on in Settings, Labs")
	}
	if _, err := a.comics.Make(comics.Source{Text: req.Text, Picture: req.Path}, setting.Pet); err != nil {
		return control.ErrorResponse("comic_refused", err.Error())
	}
	return control.Response{OK: true}
}

const comicUsage = `Usage: mewla comic make [--text-file <file|->] [--picture <file>]

Makes a four-panel comic of a moment from Chat, starring the person's cat, in
their Chat. Only when they ask for one ("make a comic of that", "画成漫画");
never offer one.

--text-file has the words of the moment as they were written (who said what,
one line each), --picture a picture they sent; both when it had words with it.
Give the moment, not a joke or a script, and don't take names out first: a
separate writer finds the joke and leaves every name, company, place, date,
price and long number out before anything leaves this computer.

It returns at once and the comic draws itself in Chat: reply in a few words,
don't describe it or wait for it. Another ending, a changed line and sharing
are buttons under the comic.`

func runComicCommand(args []string, stderr io.Writer) error {
	return runComic(args, os.Stdin, os.Stdout, stderr)
}

func runComic(args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	if len(args) == 0 || isHelpArg(args[0]) {
		fmt.Fprintln(stderr, comicUsage)
		fmt.Fprintln(stderr)
		if dir, err := auth.ResolveStorageDir(os.Getenv("MEWLA_STATE_DIR")); err == nil && comics.Enabled(dir) {
			fmt.Fprintln(stderr, "Comics are on for this computer.")
		} else {
			fmt.Fprintln(stderr, "Comics are off for this computer (Settings → Labs → Comics): say so if the person asks for one.")
		}
		return nil
	}
	if args[0] != "make" {
		return errors.New("usage: mewla comic make [--text-file <file|->] [--picture <file>]")
	}
	fs := flag.NewFlagSet("mewla comic make", flag.ContinueOnError)
	fs.SetOutput(stderr)
	stateDir := fs.String("state-dir", "", "daemon state directory")
	textFile := fs.String("text-file", "", "the moment's words (- reads them from standard input)")
	picture := fs.String("picture", "", "the moment's picture")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return errors.New("give the words with --text-file, so a shell never reads them")
	}
	request := control.Request{Type: "comic"}
	if *textFile != "" {
		raw, err := []byte(nil), error(nil)
		if *textFile == "-" {
			raw, err = io.ReadAll(io.LimitReader(stdin, 1<<20))
		} else {
			raw, err = os.ReadFile(*textFile)
		}
		if err != nil {
			return err
		}
		request.Text = string(raw)
	}
	if *picture != "" {
		path, err := filepath.Abs(*picture)
		if err != nil {
			return err
		}
		request.Path = path
	}
	dir, err := auth.ResolveStorageDir(*stateDir)
	if err != nil {
		return err
	}
	socket, err := control.DefaultSocketPath(dir)
	if err != nil {
		return err
	}
	response, err := control.CallWithTimeout(socket, request, 30*time.Second)
	if err != nil {
		return err
	}
	if response.Error != nil {
		return errors.New(response.Error.Message)
	}
	fmt.Fprintln(stdout, "The comic is being drawn in Chat.")
	return nil
}
