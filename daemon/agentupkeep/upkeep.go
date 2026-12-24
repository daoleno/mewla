// Package agentupkeep keeps the agents on this computer up to date: Codex and
// its background service so far. Once a day, and when a Session asks for a
// model the installed Codex does not list, it looks for a newer release where
// that install gets its own; tries the release in a folder of its own, the way
// Mewla uses it (check_unix.go); and only then has the install's own updater
// put it in. Nothing here runs while a Session of that agent has a turn.
package agentupkeep

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/daoleno/mewla/daemon/agentcopy"
	"github.com/daoleno/mewla/daemon/applog"
	"github.com/daoleno/mewla/daemon/atomicfile"
	"github.com/daoleno/mewla/daemon/diag"
	"github.com/daoleno/mewla/daemon/hostdeps"
	"github.com/daoleno/mewla/daemon/providerpaths"
	"github.com/daoleno/mewla/daemon/watcher"
)

var logger = applog.Component("agent_upkeep")

// Why an agent that is behind stays behind (Status.Reason).
const (
	// ReasonNotWritable: this user may not write where it is installed.
	ReasonNotWritable = "not_writable"
	// ReasonInApp: it is part of another application, which updates it.
	ReasonInApp = "in_app"
	// ReasonOtherTool: a tool Mewla does not drive installed it.
	ReasonOtherTool = "other_tool"
	// ReasonPinned: it was put on one release by name.
	ReasonPinned = "pinned"
	// ReasonTurnedOff: its own updates are turned off.
	ReasonTurnedOff = "turned_off"
	// ReasonFailed: the update did not take; Mewla tries again tomorrow.
	ReasonFailed = "failed"
)

const (
	// First after the daemon is up and its Sessions are known.
	firstPass = 10 * time.Minute
	// pollEvery is how often Run looks whether something is due: a pass, or
	// an update that waited for a turn to end.
	pollEvery = 5 * time.Minute
	passEvery = 24 * time.Hour
	// serviceEvery is how often an update that waits for the background
	// service looks again: each look asks the update source too.
	serviceEvery = 30 * time.Minute
	// wantedEvery bounds how often an unknown model asks for a pass.
	wantedEvery = time.Hour
)

// Status is one agent of this computer, for its page.
type Status struct {
	ID      string `json:"id"`
	Version string `json:"version,omitempty"`
	// Latest is the newer version it is behind, "" when it is current or the
	// newest is not known.
	Latest string `json:"latest,omitempty"`
	// Reason is why it stays behind, "" when it does not or an update is on
	// its way.
	Reason string `json:"reason,omitempty"`
	// App is the application a copy with ReasonInApp is inside.
	App string `json:"app,omitempty"`
	// Command updates it by hand.
	Command string `json:"command,omitempty"`
	// Service is that the reason is about Codex's background service.
	Service bool `json:"service,omitempty"`
	// Updating: a pass is under way or about to be.
	Updating bool `json:"updating,omitempty"`
	// Waiting: a newer version waits for a turn to end.
	Waiting bool `json:"waiting,omitempty"`
}

// record is what is kept between passes and restarts.
type record struct {
	CheckedAt time.Time `json:"checked_at"`
	Version   string    `json:"version,omitempty"`
	Latest    string    `json:"latest,omitempty"`
	Reason    string    `json:"reason,omitempty"`
	App       string    `json:"app,omitempty"`
	Command   string    `json:"command,omitempty"`

	ServiceLatest string `json:"service_latest,omitempty"`
	ServiceReason string `json:"service_reason,omitempty"`
	// Passed is the newest version that passed the check, Skipped the newest
	// that failed it: neither is tried again.
	Passed  string `json:"passed,omitempty"`
	Skipped string `json:"skipped,omitempty"`
	// Waiting: a newer version waits for a turn in a Session to end, and
	// ServiceWaiting: for one in Codex's background service.
	Waiting        bool `json:"waiting,omitempty"`
	ServiceWaiting bool `json:"service_waiting,omitempty"`
}

// Options configure a Keeper.
type Options struct {
	StateDir string
	// Mewla is this mewla's own binary.
	Mewla string
	// AtWork reports whether a Session of the agent has a turn under way on
	// this computer, however quiet.
	AtWork func(agent string) bool
	// Off: this Mewla shows the agents' versions and updates none of them.
	Off bool
}

// Keeper keeps this computer's agents up to date.
type Keeper struct {
	opts Options

	// These are the outside world; tests replace them.
	now     func() time.Time
	resolve func(name string) (agentcopy.Copy, error)
	version func(ctx context.Context, program string, env []string) (string, error)
	source  func(c agentcopy.Copy, path string) (source, *left)
	check   func(ctx context.Context, program, dir, path string) (string, error)
	service func() backgroundService
	// serviceSource is where the service's releases come from: Codex's own
	// installer, whatever installed the command.
	serviceSource source
	path          func() string

	passMu sync.Mutex // one pass at a time

	mu       sync.Mutex
	codex    record
	wanted   bool
	passing  bool
	wantedAt time.Time
	models   func() []string
	wake     chan struct{}
}

type backgroundService interface {
	Version() string
	Left() *left
	AtWork(ctx context.Context) (bool, error)
	Update(ctx context.Context, codex string, env []string) error
}

// New returns a keeper with what the last one knew.
func New(opts Options) *Keeper {
	k := &Keeper{
		opts: opts, now: time.Now, resolve: agentcopy.Resolve, version: codexVersion, source: codexSource,
		serviceSource: &codexInstaller{},
		service: func() backgroundService {
			home, _ := os.UserHomeDir()
			return codexService{home: providerpaths.CodexHome(home)}
		},
		path: func() string { return hostdeps.UserPATH(os.Getenv("PATH")) },
		wake: make(chan struct{}, 1),
	}
	k.check = func(ctx context.Context, program, dir, path string) (string, error) {
		return codexCheck{Program: program, Dir: dir, PATH: path, Mewla: opts.Mewla}.Run(ctx)
	}
	if raw, err := os.ReadFile(k.statePath()); err == nil {
		var state map[string]record
		if json.Unmarshal(raw, &state) == nil {
			k.codex = state["codex"]
		}
	}
	return k
}

func (k *Keeper) statePath() string { return filepath.Join(k.opts.StateDir, "agent-updates.json") }

// SetModels tells the keeper what the installed Codex lists, for Wanted.
func (k *Keeper) SetModels(models func() []string) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.models = models
}

// Run keeps the agents up to date until ctx ends.
func (k *Keeper) Run(ctx context.Context) {
	if k.opts.Off {
		return
	}
	timer := time.NewTimer(firstPass)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		case <-k.wake:
		}
		if k.due() {
			k.Pass(ctx)
		}
		timer.Reset(pollEvery)
	}
}

func (k *Keeper) due() bool {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.wanted {
		return true
	}
	if k.codex.Waiting && !k.atWork() {
		return true
	}
	since := k.now().Sub(k.codex.CheckedAt)
	if k.codex.ServiceWaiting && since >= serviceEvery {
		return true
	}
	return since >= passEvery || since < 0
}

func (k *Keeper) atWork() bool { return k.opts.AtWork != nil && k.opts.AtWork("codex") }

// Wanted hears the model a Codex Session is started with. One of OpenAI's that
// the installed Codex does not list may need a newer Codex: look now.
func (k *Keeper) Wanted(model string) {
	model = strings.ToLower(strings.TrimSpace(model))
	if !strings.HasPrefix(model, "gpt-") {
		return
	}
	k.mu.Lock()
	models, soon := k.models, k.now().Sub(k.wantedAt) < wantedEvery
	k.mu.Unlock()
	if models == nil || soon {
		return
	}
	known := models()
	if len(known) == 0 {
		return
	}
	for _, id := range known {
		if strings.EqualFold(id, model) {
			return
		}
	}
	k.mu.Lock()
	k.wanted, k.wantedAt = true, k.now()
	k.mu.Unlock()
	logger.Info("a Session asks for a model this Codex does not list, looking for a newer Codex", slog.String("model", model))
	k.poke()
}

// Retry looks again now, for the page's Try again.
func (k *Keeper) Retry() {
	if k.opts.Off {
		return
	}
	k.mu.Lock()
	k.wanted = true
	k.mu.Unlock()
	k.poke()
}

func (k *Keeper) poke() {
	select {
	case k.wake <- struct{}{}:
	default:
	}
}

// Codex is Codex as the computer's page shows it.
func (k *Keeper) Codex() Status {
	k.mu.Lock()
	r, updating := k.codex, k.wanted || k.passing
	k.mu.Unlock()
	status := Status{ID: "codex", Version: r.Version, Updating: updating, Waiting: r.Waiting || r.ServiceWaiting}
	switch {
	case r.Reason != "":
		status.Latest, status.Reason, status.App, status.Command = r.Latest, r.Reason, r.App, r.Command
	case r.ServiceReason != "":
		status.Latest, status.Reason, status.Service = r.ServiceLatest, r.ServiceReason, true
		status.Command = "codex app-server daemon update"
	}
	return status
}

// Pass looks after every agent once.
func (k *Keeper) Pass(ctx context.Context) {
	k.passMu.Lock()
	defer k.passMu.Unlock()
	// A Session may have started Codex's background service since.
	watcher.KeepSharedServicesApart()
	k.mu.Lock()
	r := k.codex
	k.wanted, k.passing = false, true
	k.mu.Unlock()
	defer func() {
		k.mu.Lock()
		k.passing = false
		k.mu.Unlock()
	}()
	copy, err := k.resolve("codex")
	if err != nil {
		// Not installed: nothing to keep, nothing to show.
		r = record{CheckedAt: k.now(), Passed: r.Passed, Skipped: r.Skipped}
	} else {
		k.passCodex(ctx, copy, &r)
	}
	if ctx.Err() != nil {
		return // the daemon is stopping: nothing learned
	}
	k.mu.Lock()
	k.codex = r
	k.mu.Unlock()
	raw, _ := json.MarshalIndent(map[string]record{"codex": r}, "", "  ")
	if err := atomicfile.Write(k.statePath(), append(raw, '\n'), 0o600); err != nil {
		logger.Warn("cannot keep what is known of the agents' updates", applog.Err(err))
	}
}

func (k *Keeper) passCodex(ctx context.Context, copy agentcopy.Copy, r *record) {
	path := k.path()
	env := personEnv(path, filepath.Dir(copy.Program))
	r.CheckedAt, r.Waiting, r.ServiceWaiting = k.now(), false, false
	version, err := k.version(ctx, copy.Program, env)
	if err != nil {
		logger.Warn("Codex does not say its version", applog.Err(err), slog.String("path", copy.Program))
		return
	}
	r.Version = version
	k.passCommand(ctx, copy, path, r)
	if ctx.Err() == nil && !r.Waiting {
		k.passService(ctx, copy, path, r)
	}
}

// passCommand looks after the `codex` command.
func (k *Keeper) passCommand(ctx context.Context, copy agentcopy.Copy, path string, r *record) {
	src, leave := k.source(copy, path)
	r.Latest, r.Reason, r.App, r.Command = "", "", "", ""
	if leave != nil {
		// Said only when it is behind.
		latest, err := k.serviceSource.Latest(ctx)
		if err == nil && newer(latest, r.Version) {
			r.Latest, r.Reason, r.App, r.Command = latest, leave.Code, leave.App, leave.Command
		}
		return
	}
	r.Command = src.Command()
	latest, err := src.Latest(ctx)
	if err != nil {
		// Offline, or the source is down: ask again tomorrow, say nothing.
		logger.Info("cannot ask for Codex's newest version", applog.Err(err))
		return
	}
	if !newer(latest, r.Version) || latest == r.Skipped {
		return
	}
	r.Latest = latest
	if k.atWork() {
		r.Waiting = true
		return
	}
	version, ok := k.tried(ctx, src, latest, path, r)
	if !ok || !newer(version, r.Version) {
		return
	}
	if k.atWork() {
		r.Waiting = true
		return
	}
	before := r.Version
	installErr := src.Install(ctx, version)
	if ctx.Err() != nil {
		return
	}
	// What runs now decides, not how the updater ended: npm under mise ends
	// with an error after an install that took.
	now, err := k.runs(ctx, path)
	if err == nil && !newer(version, now) {
		r.Version, r.Latest = now, ""
		logger.Info("updated Codex", slog.String("from", before), slog.String("to", now), slog.String("by", src.Command()))
		return
	}
	if err != nil {
		// Nothing starts any more: put back what did.
		if backErr := src.Install(ctx, before); backErr != nil {
			installErr = errors.Join(installErr, backErr)
		}
		now, err = k.runs(ctx, path)
	}
	if err == nil {
		r.Version = now
	}
	r.Reason = ReasonFailed
	k.report("codex "+version, "the update did not take, Codex stays on "+r.Version, errors.Join(installErr, err))
}

// runs is the version a Session started now would get.
func (k *Keeper) runs(ctx context.Context, path string) (string, error) {
	copy, err := k.resolve("codex")
	if err != nil {
		return "", err
	}
	return k.version(ctx, copy.Program, personEnv(path, filepath.Dir(copy.Program)))
}

// tried puts src's newest release in a folder of its own and checks it there,
// unless latest has passed before. It returns the version that passed.
func (k *Keeper) tried(ctx context.Context, src source, latest, path string, r *record) (string, bool) {
	if latest == r.Passed {
		return latest, true
	}
	dir, err := os.MkdirTemp("", "mewla-agent-")
	if err != nil {
		logger.Warn("no folder to try a new Codex in", applog.Err(err))
		return "", false
	}
	defer os.RemoveAll(dir)
	program, err := src.Stage(ctx, dir)
	if err != nil {
		// A broken download is not the release's fault: tomorrow again.
		if ctx.Err() == nil {
			logger.Warn("cannot get the new Codex to try it", applog.Err(err), slog.String("version", latest))
		}
		return "", false
	}
	version, err := k.check(ctx, program, dir, joinPath(append([]string{filepath.Dir(program)}, filepath.SplitList(path)...)...))
	switch {
	case ctx.Err() != nil:
		return "", false
	case errors.Is(err, errCheckLate):
		logger.Warn("the new Codex was not checked, it is tried again tomorrow", applog.Err(err), slog.String("version", latest))
		return "", false
	case err != nil:
		if version == "" {
			version = latest
		}
		r.Skipped, r.Latest = version, ""
		k.report("codex "+version, "a new version does not work with Mewla and is skipped, Codex stays on "+r.Version, err)
		return "", false
	}
	r.Passed = version
	return version, true
}

// passService looks after Codex's background service, which has its own copy.
func (k *Keeper) passService(ctx context.Context, copy agentcopy.Copy, path string, r *record) {
	r.ServiceLatest, r.ServiceReason = "", ""
	service := k.service()
	version := service.Version()
	if version == "" {
		return
	}
	latest, err := k.serviceSource.Latest(ctx)
	if err != nil || !newer(latest, version) || latest == r.Skipped {
		return
	}
	if leave := service.Left(); leave != nil {
		r.ServiceLatest, r.ServiceReason = latest, leave.Code
		return
	}
	atWork := func() bool {
		busy, err := service.AtWork(ctx)
		if err != nil {
			logger.Info("cannot ask Codex's background service whether it is at work", applog.Err(err))
		}
		return busy || k.atWork()
	}
	if atWork() {
		r.ServiceWaiting = true
		return
	}
	if _, ok := k.tried(ctx, k.serviceSource, latest, path, r); !ok {
		return
	}
	if atWork() {
		r.ServiceWaiting = true
		return
	}
	err = service.Update(ctx, copy.Program, personEnv(path, filepath.Dir(copy.Program)))
	if ctx.Err() != nil {
		return
	}
	if now := service.Version(); newer(now, version) {
		logger.Info("updated Codex's background service", slog.String("from", version), slog.String("to", now))
		return
	}
	r.ServiceLatest, r.ServiceReason = latest, ReasonFailed
	k.report("codex service "+latest, "the update of Codex's background service did not take, it stays on "+version, err)
}

// report tells Brain's Watch, never the person.
func (k *Keeper) report(subject, what string, err error) {
	detail := what
	if err != nil {
		detail += ": " + err.Error()
	}
	diag.Report("agent_update", diag.SeverityWarn, subject, detail)
}
