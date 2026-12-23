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
	"slices"
	"strings"
	"sync"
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
	// switched, when set, hears that the switch changed.
	switched func(on bool)
	// granting is held while what the switch allowed is changed.
	granting sync.Mutex
}

type pluginHandler func(context.Context, connections.Request) (connections.Response, error)

// comicWriterModel scripts a comic; the row "Comics" of routing.md picks
// another, and "Private things in comics" another reader for what is private.
const comicWriterModel = "opus"

// comicReaderTask must not begin with the writer's "Comics": routing.md's rows
// are found by how they begin, and this one would name the writer too.
const comicWriterTask, comicReaderTask = "Comics", "Private things in comics"

// startComics makes the comics of this computer and goes on with the ones a
// restart cut short.
func startComics(ctx context.Context, authManager *auth.Manager, brainService *brain.Service, brainStore *brain.Store, brainRoot string, plugins *connections.Manager) (*comicMaker, error) {
	stateDir := authManager.StorageDir()
	preferred := func() string { return work.InferWorkerProvider(brainService.HostExecutor().Command) }
	ask := func(task, model, budget string) comics.AskFunc {
		asker := watch.NewAsker(watch.AskerOptions{
			Task: task, RoutingPath: brainStore.RoutingGuidePath(), Workdir: filepath.Join(brainRoot, "judge-comics"),
			Preferred: preferred, BudgetUSD: budget, Effort: "low", Model: model, Strict: true,
		})
		return func(ctx context.Context, system, prompt, schema string, images []string) (json.RawMessage, error) {
			if brain.HostOff() {
				return nil, errors.New("no agent runs on this computer")
			}
			agent, _, routing := asker.Expected()
			if !comicAgent(agent, preferred(), routing) {
				return nil, comics.ErrNoAgent
			}
			answer, _, err := asker.AskImages(ctx, system, prompt, schema, images)
			return answer, err
		}
	}
	local := &friends.Local{StateDir: stateDir, Auth: authManager}
	maker := &comicMaker{stateDir: stateDir, plugins: plugins.Handle, friends: local}
	maker.Manager = &comics.Manager{
		Dir:   comics.Dir(stateDir),
		Write: ask(comicWriterTask, comicWriterModel, "1"), List: ask(comicReaderTask, "", "0.5"),
		Artist: maker.artist(),
		On:     func() bool { return maker.Setting().Enabled },
		Known: func(text string) []string {
			var out []string
			for _, finding := range local.Scrubber("").Check(text) {
				if finding.Kind != "length" && finding.Kind != "empty" {
					out = append(out, finding.Reason)
				}
			}
			return out
		},
		Show: func(view comics.View, first bool) error {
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
			return brainService.ShowComic(view.ID, "Comic", body, string(raw), first, time.Now().UTC())
		},
		Remove: brainService.RemoveComic,
	}
	if setting := maker.Setting(); !setting.Enabled && len(setting.Granted) > 0 {
		// What could not be taken back when comics went off.
		go maker.takeBack(ctx)
	}
	return maker, maker.Start(ctx)
}

// comicAgent says whether the agent that would be asked is one the person
// chose for it: Brain's own, or the one a row of routing.md names. A moment is
// never handed on to another agent that happens to be installed.
func comicAgent(agent, brains string, routing watch.Routing) bool {
	return agent != "" && (agent == strings.ToLower(strings.TrimSpace(brains)) || routing.Source == "routing.md")
}

// onlora are the person's Onlora accounts with their tools as they stand. One
// that does not answer is left out.
func (c *comicMaker) onlora(ctx context.Context) ([]connections.Account, error) {
	response, err := c.plugins(ctx, connections.Request{Action: "list"})
	if err != nil {
		return nil, err
	}
	var out []connections.Account
	for _, account := range response.Accounts {
		if account.Integration != "onlora" || account.Status == "disconnected" {
			continue
		}
		now, err := c.plugins(ctx, connections.Request{Action: "get", ID: account.ID})
		if err != nil || now.Account == nil {
			continue
		}
		out = append(out, *now.Account)
	}
	return out, nil
}

func comicAccount(account connections.Account) comics.Account {
	out := comics.Account{ID: account.ID, Paused: !account.Enabled, Tools: map[string]bool{}, Changed: map[string]bool{}}
	for _, tool := range account.Tools {
		out.Tools[tool.Name], out.Changed[tool.Name] = tool.Allowed, tool.Changed
	}
	return out
}

func (c *comicMaker) accounts(ctx context.Context) ([]comics.Account, error) {
	accounts, err := c.onlora(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]comics.Account, len(accounts))
	for i, account := range accounts {
		out[i] = comicAccount(account)
	}
	return out, nil
}

func (c *comicMaker) artist() *comics.Artist {
	return &comics.Artist{
		StatePath: filepath.Join(comics.Dir(c.stateDir), "onlora.json"),
		Accounts: func(ctx context.Context) ([]comics.Account, error) {
			// Onlora may have been connected since comics went on.
			c.allow(ctx, false)
			return c.accounts(ctx)
		},
		Call: func(ctx context.Context, account, tool string, args map[string]any) (json.RawMessage, error) {
			raw, err := json.Marshal(args)
			if err != nil {
				return nil, err
			}
			response, err := c.plugins(ctx, connections.Request{Action: "invoke", ID: account, Tool: tool, Arguments: raw})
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

// Set turns comics on or off. Turning them on is the person's yes to the tools
// that draw them on their Onlora account (comics.Tools), and to no other. Off
// ends what is being made first, then takes back what the switch allowed.
// Check says how it stands.
func (c *comicMaker) Set(ctx context.Context, on bool, pet string) error {
	if err := comics.ChangeSetting(c.stateDir, func(s *comics.Setting) { s.Enabled, s.Pet = on, comics.Pet(pet) }); err != nil {
		return errors.New("The setting could not be saved.")
	}
	if c.switched != nil {
		c.switched(on)
	}
	if !on && c.Manager != nil {
		c.Stop()
	}
	return nil
}

const comicsStillAllowed = "Onlora still allows comics. Turn its drawing tools off in Extensions"

// Check brings the tools in line with the switch and says what is left for
// the person to do: on, what keeps a comic from being drawn; off, what could
// not be taken back. "" is nothing.
func (c *comicMaker) Check(ctx context.Context) string {
	if !c.Setting().Enabled {
		c.takeBack(ctx)
		return c.Left()
	}
	c.allow(ctx, true)
	accounts, err := c.accounts(ctx)
	if err != nil {
		return "Extensions didn’t answer"
	}
	return comics.Missing(accounts)
}

// Left is what Off could not take back, as far as is known without asking.
func (c *comicMaker) Left() string {
	if setting := c.Setting(); !setting.Enabled && len(setting.Granted) > 0 {
		return comicsStillAllowed
	}
	return ""
}

// allow lets the comic tools run on every Onlora account the switch has not
// seen to since it went on: once each, so a tool the person turns off after
// that stays off. A tool Onlora changed after it was allowed is never allowed
// here; that is the person's to review in Extensions. look asks Onlora for its
// tools when an account lacks them. One account that fails keeps no other back.
func (c *comicMaker) allow(ctx context.Context, look bool) {
	c.granting.Lock()
	defer c.granting.Unlock()
	accounts, err := c.onlora(ctx)
	if err != nil {
		return
	}
	for _, account := range accounts {
		setting := c.Setting()
		if !setting.Enabled {
			return
		}
		if _, seen := setting.Granted[account.ID]; seen || !account.Enabled {
			continue
		}
		tools, whole := comicTools(account)
		if !whole && look {
			// The tools are newer than the list this computer has.
			if now, err := c.plugins(ctx, connections.Request{Action: "updates", ID: account.ID}); err == nil && now.Account != nil {
				tools, whole = comicTools(*now.Account)
			}
		}
		if !whole {
			continue
		}
		mine := []string{}
		for _, tool := range tools {
			if !tool.Allowed && !tool.Changed {
				mine = append(mine, tool.Name)
			}
		}
		// Written down first: what is allowed is never forgotten.
		if comics.ChangeSetting(c.stateDir, func(s *comics.Setting) { s.Granted[account.ID] = mine }) != nil {
			return
		}
		if len(mine) == 0 {
			continue
		}
		if _, err := c.plugins(ctx, connections.Request{Action: "policy", ID: account.ID, Tools: mine, Allowed: true}); err != nil {
			_ = comics.ChangeSetting(c.stateDir, func(s *comics.Setting) { delete(s.Granted, account.ID) })
		}
	}
}

func comicTools(account connections.Account) (tools []connections.Tool, whole bool) {
	for _, tool := range account.Tools {
		if slices.Contains(comics.Tools, tool.Name) {
			tools = append(tools, tool)
		}
	}
	return tools, len(tools) == len(comics.Tools)
}

// takeBack turns off what the switch allowed, on paused accounts too, and
// forgets what is off. What fails is kept, and tried again by the next Check
// and when the daemon starts.
func (c *comicMaker) takeBack(ctx context.Context) {
	c.granting.Lock()
	defer c.granting.Unlock()
	setting := c.Setting()
	if setting.Enabled || len(setting.Granted) == 0 {
		return
	}
	response, err := c.plugins(ctx, connections.Request{Action: "list"})
	if err != nil {
		return
	}
	for id, names := range setting.Granted {
		// An account that is gone, or signed out, allows nothing any more.
		at := slices.IndexFunc(response.Accounts, func(a connections.Account) bool { return a.ID == id && a.Status != "disconnected" })
		off := at < 0 || len(names) == 0
		if !off {
			off = true
			for _, name := range names {
				// One by one: a tool Onlora no longer has must not keep the other allowed.
				if _, err := c.plugins(ctx, connections.Request{Action: "policy", ID: id, Tools: []string{name}, Allowed: false}); err != nil && !c.toolGone(ctx, id, name) {
					off = false
				}
			}
		}
		if off {
			_ = comics.ChangeSetting(c.stateDir, func(s *comics.Setting) { delete(s.Granted, id) })
		}
	}
}

func (c *comicMaker) toolGone(ctx context.Context, id, name string) bool {
	response, err := c.plugins(ctx, connections.Request{Action: "get", ID: id})
	return err == nil && response.Account != nil && !slices.ContainsFunc(response.Account.Tools, func(t connections.Tool) bool { return t.Name == name })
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
	if text == "" || c.friends.Check(text) != nil || !c.Passes(id, text) {
		// The title is the agent's own and went nowhere yet: it is held to
		// what this moment holds that is private, like every text that leaves.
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
