// Package agentupkeep keeps the agents on this computer up to date: Codex and
// its background service so far. Once a day, and when a Session asks for a
// model the installed Codex does not list, it looks for a newer release where
// that install gets its own; tries the release in a folder of its own, the way
// Mewla uses it (check_unix.go); and only then has the install's own updater
// put it in. The copy that worked is set aside until the new one has started
// (keep.go), and an install cut off with the daemon is mended by the next one.
// Nothing is replaced while a Session of that agent has a turn, and one that
// starts meanwhile waits for the end of it (Launching).
package agentupkeep

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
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
	// ReasonFailed: the update did not take; Mewla tries again by itself.
	ReasonFailed = "failed"
	// ReasonSkipped: the newer version does not work with Mewla.
	ReasonSkipped = "skipped"
	// ReasonBroken: it does not start.
	ReasonBroken = "broken"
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
	// soon is when a look that did not get through is made again.
	soon = time.Hour
	// launchWait bounds how long a Session waits for the end of an install,
	// and launchGrace is how long a Session that starts counts as at work
	// before it is one of the daemon's Sessions.
	launchWait  = time.Minute
	launchGrace = 30 * time.Second
	// unaskedTries is how often a new Codex may not answer before the one
	// that worked is put back.
	unaskedTries = 3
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
	// Cause says in a few words why it failed.
	Cause string `json:"cause,omitempty"`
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

	Cause string `json:"cause,omitempty"`
	// RetryAt is when to look again before the day is over.
	RetryAt time.Time `json:"retry_at,omitzero"`
	// Copy is the copy Version is the version of.
	Copy agentcopy.Copy `json:"copy,omitzero"`
	// Held is an older version the person went back to: theirs to change.
	Held string `json:"held,omitempty"`
	// Installing is an install that has begun and is not known to have ended
	// well. One found at start was cut off with the daemon before.
	Installing *installing `json:"installing,omitempty"`

	ServiceLatest string `json:"service_latest,omitempty"`
	ServiceReason string `json:"service_reason,omitempty"`
	ServiceCause  string `json:"service_cause,omitempty"`
	// Passed is the newest version that passed the check, Skipped the newest
	// that failed it: neither is tried again, unless the person asks.
	Passed  string `json:"passed,omitempty"`
	Skipped string `json:"skipped,omitempty"`
	// Waiting: a newer version waits for a turn in a Session to end, and
	// ServiceWaiting: for one in Codex's background service.
	Waiting        bool `json:"waiting,omitempty"`
	ServiceWaiting bool `json:"service_waiting,omitempty"`
}

type installing struct {
	From string         `json:"from"`
	To   string         `json:"to"`
	Copy agentcopy.Copy `json:"copy"`
	Kept aside          `json:"kept"`
	// Unasked counts how often in a row the new one could not be asked
	// whether it starts (noVerdict).
	Unasked int `json:"unasked,omitempty"`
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
	// execAtWork reports whether a `codex exec` from outside Mewla runs.
	execAtWork func(copy agentcopy.Copy) bool
	// serviceSource is where the service's releases come from: Codex's own
	// installer, whatever installed the command.
	serviceSource source
	path          func() string
	// trials is where a new version is tried: on disk, not in the memory a
	// computer's temporary folder may be.
	trials string

	// installing is closed when the install under way has ended, nil when
	// there is none; launchedAt is when a Session last started the agent.
	gateMu     sync.Mutex
	installing chan struct{}
	launchedAt time.Time

	passMu sync.Mutex // one pass at a time

	mu       sync.Mutex
	codex    record
	wanted   bool
	passing  bool
	again    bool // the person asked: a skipped version gets another try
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
		opts: opts, now: time.Now, resolve: agentcopy.Resolve, version: codexVersion, source: codexSource, execAtWork: execAtWork,
		serviceSource: &codexInstaller{},
		service: func() backgroundService {
			home, _ := os.UserHomeDir()
			return codexService{home: providerpaths.CodexHome(home)}
		},
		path: func() string { return hostdeps.UserPATH(os.Getenv("PATH")) },
		wake: make(chan struct{}, 1),
	}
	if cache, err := os.UserCacheDir(); err == nil {
		k.trials = filepath.Join(cache, "mewla", "agent-trials")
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

// off: Windows shows versions and updates nothing yet.
func (k *Keeper) off() bool { return k.opts.Off || runtime.GOOS == "windows" }

// keepRecord makes r what is known, now and after a restart.
func (k *Keeper) keepRecord(r record) error {
	k.mu.Lock()
	k.codex = r
	k.mu.Unlock()
	raw, err := json.MarshalIndent(map[string]record{"codex": r}, "", "  ")
	if err == nil {
		err = atomicfile.Write(k.statePath(), append(raw, '\n'), 0o600)
	}
	if err != nil {
		logger.Warn("cannot keep what is known of the agents' updates", applog.Err(err))
	}
	return err
}

// Launching is called before a Session starts Codex. While an install replaces
// it there is none to start: the launch waits for the end of it.
func (k *Keeper) Launching() {
	limit := time.NewTimer(launchWait)
	defer limit.Stop()
	for {
		k.gateMu.Lock()
		ended := k.installing
		if ended == nil {
			k.launchedAt = k.now()
			k.gateMu.Unlock()
			return
		}
		k.gateMu.Unlock()
		select {
		case <-ended:
		case <-limit.C:
			logger.Warn("a Session starts Codex while its update is still being installed")
			return
		}
	}
}

// Installing reports whether an agent is being replaced now.
func (k *Keeper) Installing() bool {
	k.gateMu.Lock()
	defer k.gateMu.Unlock()
	return k.installing != nil
}

// beginInstall holds back Sessions that start Codex until endInstall. Without
// force it gives way to one that has just started, or that is at work.
func (k *Keeper) beginInstall(copy agentcopy.Copy, force bool) bool {
	k.gateMu.Lock()
	k.installing = make(chan struct{})
	since := k.now().Sub(k.launchedAt)
	k.gateMu.Unlock()
	if !force && ((since >= 0 && since < launchGrace) || k.atWork(copy)) {
		k.endInstall()
		return false
	}
	return true
}

func (k *Keeper) endInstall() {
	k.gateMu.Lock()
	defer k.gateMu.Unlock()
	close(k.installing)
	k.installing = nil
}

// SetModels tells the keeper what the installed Codex lists, for Wanted.
func (k *Keeper) SetModels(models func() []string) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.models = models
}

// Run keeps the agents up to date until ctx ends.
func (k *Keeper) Run(ctx context.Context) {
	if k.off() {
		return
	}
	first := firstPass
	k.mu.Lock()
	if k.codex.Installing != nil {
		// Cut off with the last daemon: there may be no Codex now.
		first, k.wanted = 0, true
	}
	k.mu.Unlock()
	timer := time.NewTimer(first)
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
	if k.codex.Waiting && !k.atWork(k.codex.Copy) {
		return true
	}
	if !k.codex.RetryAt.IsZero() && !k.now().Before(k.codex.RetryAt) {
		return true
	}
	since := k.now().Sub(k.codex.CheckedAt)
	if k.codex.ServiceWaiting && since >= serviceEvery {
		return true
	}
	return since >= passEvery || since < 0
}

func (k *Keeper) atWork(copy agentcopy.Copy) bool {
	return k.opts.AtWork != nil && k.opts.AtWork("codex") || k.execAtWork(copy)
}

// Wanted hears the model a Codex Session is started with. One of OpenAI's that
// the installed Codex does not list may need a newer Codex: look now.
func (k *Keeper) Wanted(model string) {
	model = strings.ToLower(strings.TrimSpace(model))
	if !strings.HasPrefix(model, "gpt-") {
		return
	}
	k.mu.Lock()
	models, recent := k.models, k.now().Sub(k.wantedAt) < wantedEvery
	k.mu.Unlock()
	if models == nil || recent || k.off() {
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

// Retry looks again now, for the page's Try again: also at a version that did
// not work before.
func (k *Keeper) Retry() {
	if k.off() {
		return
	}
	k.mu.Lock()
	k.wanted, k.again = true, true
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
	installing := k.Installing()
	k.mu.Lock()
	r, updating := k.codex, k.wanted || k.passing
	k.mu.Unlock()
	status := Status{ID: "codex", Version: r.Version, Updating: updating, Waiting: r.Waiting || r.ServiceWaiting}
	switch {
	case r.Installing != nil && r.Reason == "":
		// Under way, or cut off with the daemon before and about to be mended.
		if !installing {
			status.Version, status.Latest, status.Reason, status.Command, status.Updating = "", r.Installing.To, ReasonBroken, r.Command, true
		}
	case r.Reason == ReasonBroken:
		status.Version = ""
		fallthrough
	case r.Reason != "":
		status.Latest, status.Reason, status.Cause, status.App, status.Command = r.Latest, r.Reason, r.Cause, r.App, r.Command
	case r.ServiceReason != "":
		status.Latest, status.Reason, status.Cause, status.Service = r.ServiceLatest, r.ServiceReason, r.ServiceCause, true
		status.Command = "codex app-server daemon update"
	}
	return status
}

// Pass looks after every agent once.
func (k *Keeper) Pass(ctx context.Context) {
	if k.off() {
		return
	}
	k.passMu.Lock()
	defer k.passMu.Unlock()
	// A Session may have started Codex's background service since.
	watcher.KeepSharedServicesApart()
	if k.trials != "" {
		_ = os.RemoveAll(k.trials) // of a daemon that ended during one
	}
	k.mu.Lock()
	r := k.codex
	asked := k.again
	if asked {
		r.Skipped = ""
	}
	k.wanted, k.again, k.passing = false, false, true
	k.mu.Unlock()
	defer func() {
		k.mu.Lock()
		k.passing = false
		k.mu.Unlock()
	}()
	k.passCodex(ctx, asked, &r)
	if ctx.Err() != nil {
		return // the daemon is stopping: nothing learned
	}
	_ = k.keepRecord(r)
}

func (k *Keeper) passCodex(ctx context.Context, asked bool, r *record) {
	path := k.path()
	r.CheckedAt, r.RetryAt, r.Waiting, r.ServiceWaiting = k.now(), time.Time{}, false, false
	if r.Installing != nil && !k.mend(ctx, path, r) {
		return
	}
	copy, err := k.resolve("codex")
	if err != nil {
		// Not installed: nothing to keep, nothing to show.
		*r = record{CheckedAt: r.CheckedAt, Passed: r.Passed, Skipped: r.Skipped}
		return
	}
	version, err := k.version(ctx, copy.Program, personEnv(path, filepath.Dir(copy.Program)))
	if ctx.Err() != nil {
		return
	}
	broken := false
	switch {
	case err != nil && noVerdict(err) && !asked:
		// Nothing to install over yet, and nothing that starts either.
		logger.Warn("Codex could not be asked for its version", applog.Err(err), slog.String("path", copy.Program))
		r.Latest, r.Reason, r.Cause, r.RetryAt = "", ReasonBroken, cause(err), k.now().Add(pollEvery)
		return
	case err != nil:
		// Said first; the next pass installs over it, or this one when the
		// person has read it and pressed Try again.
		broken = r.Reason == ReasonBroken || asked
		r.Copy, r.Latest, r.Reason, r.Cause = copy, "", ReasonBroken, cause(err)
		if !broken {
			r.RetryAt = k.now().Add(soon)
			k.report("codex", "Codex does not start", err)
			return
		}
	default:
		if samePlace(r.Copy, copy) && (r.Held == version || newer(r.Version, version)) {
			r.Held = version
		} else {
			r.Held = ""
		}
		r.Copy, r.Version = copy, version
		if r.Reason == ReasonBroken {
			r.Latest, r.Reason, r.Cause = "", "", ""
		}
	}
	k.passCommand(ctx, copy, path, broken, r)
	if ctx.Err() == nil && !r.Waiting && r.Reason != ReasonBroken {
		k.passService(ctx, copy, path, r)
	}
}

// passCommand looks after the `codex` command. A broken one does not start:
// whatever works is better.
func (k *Keeper) passCommand(ctx context.Context, copy agentcopy.Copy, path string, broken bool, r *record) {
	src, leave := k.source(copy, path)
	if leave == nil && r.Held != "" {
		leave = &left{Code: ReasonPinned, Command: src.Command()}
	}
	asked := k.serviceSource
	if leave == nil {
		asked = src
	}
	latest, err := asked.Latest(ctx)
	if err != nil {
		// Nothing learned: what was said stays said, with why nothing came of
		// another try.
		logger.Info("cannot ask for Codex's newest version", applog.Err(err))
		r.RetryAt = k.now().Add(soon)
		if r.Reason == ReasonFailed || r.Reason == ReasonSkipped || broken {
			r.Cause = cause(err)
		}
		return
	}
	if !broken {
		r.Latest, r.Reason, r.Cause, r.App, r.Command = "", "", "", "", ""
	}
	if leave != nil {
		// Said only when it is behind.
		if broken {
			r.App, r.Command = leave.App, leave.Command
		} else if newer(latest, r.Version) {
			r.Latest, r.Reason, r.App, r.Command = latest, leave.Code, leave.App, leave.Command
		}
		return
	}
	r.Command = src.Command()
	if !broken && !newer(latest, r.Version) {
		return
	}
	r.Latest = latest
	if latest == r.Skipped {
		if !broken {
			r.Reason = ReasonSkipped
		}
		return
	}
	if !broken && k.atWork(copy) {
		r.Waiting = true
		return
	}
	version, trouble := k.tried(ctx, src, latest, path, r)
	if trouble != nil {
		r.RetryAt = trouble.retryAt
		if r.Cause = trouble.cause; !broken {
			r.Reason = trouble.reason
		}
		return
	}
	if ctx.Err() != nil || (!broken && !newer(version, r.Version)) {
		return
	}
	k.install(ctx, copy, src, version, path, broken, r)
}

// install puts version in, with the copy that worked set aside.
func (k *Keeper) install(ctx context.Context, copy agentcopy.Copy, src source, version, path string, broken bool, r *record) {
	if !k.beginInstall(copy, broken) {
		r.Waiting = true
		return
	}
	defer k.endInstall()
	failed := func(what string, err error) {
		if !broken {
			r.Reason = ReasonFailed
		}
		r.Cause = cause(err)
		k.report("codex "+version, what, err)
	}
	dir, paths := src.Keeps()
	kept, err := keep(dir, paths)
	if err != nil {
		failed("the update was not begun, the working Codex cannot be set aside", err)
		return
	}
	r.Installing = &installing{From: r.Version, To: version, Copy: copy, Kept: kept}
	if err := k.keepRecord(*r); err != nil {
		_, r.Installing = kept.drop(), nil
		failed("the update was not begun, it cannot be noted", err)
		return
	}
	k.settle(ctx, src, k.put(ctx, src, version), path, r)
}

// put runs the updater, which goes on should this daemon end.
func (k *Keeper) put(ctx context.Context, src source, version string) error {
	wait, cancel := context.WithTimeout(ctx, installTimeout)
	defer cancel()
	lock, err := takeInstallLock(wait, filepath.Join(k.opts.StateDir, "agent-install.lock"))
	if err != nil {
		logger.Warn("an install is not locked", applog.Err(err))
	} else {
		defer lock.Close()
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return src.Install(outliving(ctx, lock), version)
}

// settle ends an install by what runs now, not by how the updater ended: npm
// under mise ends with an error after an install that took.
func (k *Keeper) settle(ctx context.Context, src source, installErr error, path string, r *record) {
	cut := r.Installing
	now, err := k.runs(ctx, path, cut.Copy)
	if ctx.Err() != nil {
		return // the next daemon goes on from the note
	}
	if k.askLater(err, r) {
		return
	}
	if err == nil && !newer(cut.To, now) {
		_, r.Installing = cut.Kept.drop(), nil
		r.Version, r.Latest, r.Reason, r.Cause = now, "", "", ""
		logger.Info("updated Codex", slog.String("from", cut.From), slog.String("to", now), slog.String("by", src.Command()))
		return
	}
	problem, why := errors.Join(installErr, err), causeOf(installErr, err)
	if err != nil {
		// Nothing starts any more: put back what did.
		backErr := cut.Kept.putBack()
		problem = errors.Join(problem, backErr)
		now, err = k.runs(ctx, path, cut.Copy)
		if ctx.Err() != nil {
			return
		}
	}
	r.Latest, r.Cause = cut.To, why
	if err != nil && noVerdict(err) {
		k.unsure(err, r)
		return
	}
	if err != nil {
		// Still noted as begun: the next pass goes on from here.
		r.Reason, r.RetryAt = ReasonBroken, k.now().Add(soon)
		k.report("codex "+cut.To, "the update did not take and no Codex starts, also not the "+cut.From+" that was put back", errors.Join(problem, err))
		return
	}
	_, r.Installing = cut.Kept.drop(), nil
	r.Version, r.Reason = now, ReasonFailed
	k.report("codex "+cut.To, "the update did not take, Codex stays on "+now, problem)
}

// askLater reports that err says nothing about the new Codex yet, and has it
// asked again in a few minutes; meanwhile the page says that it does not start.
// After a few times the answer is no: a working one lies aside.
func (k *Keeper) askLater(err error, r *record) bool {
	cut := r.Installing
	if !noVerdict(err) {
		return false
	}
	if cut.Unasked++; cut.Unasked >= unaskedTries {
		return false
	}
	r.Latest, r.Reason, r.Cause, r.RetryAt = cut.To, ReasonBroken, cause(err), k.now().Add(pollEvery)
	return true
}

// unsure ends an install with the working copy back in its place, on a
// computer that does not get to say whether it starts.
func (k *Keeper) unsure(err error, r *record) {
	cut := r.Installing
	_, r.Installing = cut.Kept.drop(), nil
	r.Copy, r.Version = cut.Copy, cut.From
	r.Latest, r.Reason, r.Cause, r.RetryAt = cut.To, ReasonBroken, cause(err), k.now().Add(pollEvery)
}

// mend ends an install that was begun and not ended: by a daemon that ended
// under it, or by this one when nothing started after it. It reports whether
// there is a Codex to go on with.
func (k *Keeper) mend(ctx context.Context, path string, r *record) bool {
	cut := r.Installing
	k.beginInstall(cut.Copy, true)
	defer k.endInstall()
	now, err := k.waitedRun(ctx, path, cut.Copy)
	if ctx.Err() != nil {
		return false
	}
	src, leave := k.source(cut.Copy, path)
	if leave != nil {
		src = nil
	}
	if k.askLater(err, r) {
		return false
	}
	if src != nil {
		src.Tidy()
	}
	if err == nil {
		// It had ended well, or had changed nothing yet.
		_, r.Installing = cut.Kept.drop(), nil
		r.Copy, r.Version, r.Latest, r.Reason, r.Cause = cut.Copy, now, "", "", ""
		return true
	}
	logger.Warn("the update of Codex was cut off, and it does not start", applog.Err(err), slog.String("to", cut.To))
	// The working copy first: it needs no network.
	if backErr := cut.Kept.putBack(); backErr == nil {
		why := cause(err)
		now, err = k.runs(ctx, path, cut.Copy)
		if ctx.Err() != nil {
			return false
		}
		if err == nil {
			_, r.Installing = cut.Kept.drop(), nil
			r.Copy, r.Version, r.Latest, r.Reason, r.Cause = cut.Copy, now, "", "", ""
			logger.Info("put the working Codex back", slog.String("version", now))
			if cut.Unasked >= unaskedTries {
				// It was not cut off, it never answered: not again at once.
				r.Latest, r.Reason, r.Cause = cut.To, ReasonFailed, why
				k.report("codex "+cut.To, "the new Codex never said that it starts, Codex stays on "+now, errors.New(why))
				return false
			}
			return true
		}
		if noVerdict(err) {
			k.unsure(err, r)
			return false
		}
	}
	if src == nil {
		r.Latest, r.Reason, r.Cause, r.RetryAt = cut.To, ReasonBroken, cause(err), k.now().Add(soon)
		return false
	}
	r.Command = src.Command()
	k.settle(ctx, src, k.put(ctx, src, cut.To), path, r)
	return r.Installing == nil
}

// waitedRun is runs once an updater that outlived its daemon has ended.
func (k *Keeper) waitedRun(ctx context.Context, path string, copy agentcopy.Copy) (string, error) {
	wait, cancel := context.WithTimeout(ctx, installTimeout)
	defer cancel()
	if lock, err := takeInstallLock(wait, filepath.Join(k.opts.StateDir, "agent-install.lock")); err == nil {
		_ = lock.Close()
	}
	return k.runs(ctx, path, copy)
}

// samePlace reports whether two copies are one install, whatever its version.
func samePlace(a, b agentcopy.Copy) bool {
	return a.Launcher == b.Launcher && a.Manager == b.Manager && a.Root == b.Root
}

// runs is the version of copy that a Session started now would get. Another
// copy further down PATH is not it.
func (k *Keeper) runs(ctx context.Context, path string, copy agentcopy.Copy) (string, error) {
	now, err := k.resolve("codex")
	if err != nil {
		return "", err
	}
	if !samePlace(now, copy) {
		return "", fmt.Errorf("%s is gone, a Session would start %s", copy.Launcher, now.Launcher)
	}
	return k.version(ctx, now.Program, personEnv(path, filepath.Dir(now.Program)))
}

// trouble is why a new version was not put in.
type trouble struct {
	reason, cause string
	retryAt       time.Time
}

// tried puts src's newest release in a folder of its own and checks it there,
// unless latest has passed before. It returns the version that passed.
func (k *Keeper) tried(ctx context.Context, src source, latest, path string, r *record) (string, *trouble) {
	if latest == r.Passed {
		return latest, nil
	}
	dir, err := k.trialFolder()
	if err != nil {
		logger.Warn("no folder to try a new Codex in", applog.Err(err))
		return "", &trouble{reason: ReasonFailed, cause: cause(err)}
	}
	defer os.RemoveAll(dir)
	program, err := src.Stage(ctx, dir)
	if err != nil {
		if ctx.Err() != nil {
			return "", &trouble{}
		}
		// A broken download is not the release's fault.
		logger.Warn("cannot get the new Codex to try it", applog.Err(err), slog.String("version", latest))
		t := &trouble{reason: ReasonFailed, cause: cause(err)}
		if offline(err) {
			t.retryAt = k.now().Add(soon)
		}
		return "", t
	}
	version, err := k.check(ctx, program, dir, joinPath(append([]string{filepath.Dir(program)}, filepath.SplitList(path)...)...))
	switch {
	case err == nil:
		r.Passed = version
		return version, nil
	case ctx.Err() != nil:
		return "", &trouble{}
	case errors.Is(err, errCheckLate):
		logger.Warn("the new Codex was not checked, it is tried again tomorrow", applog.Err(err), slog.String("version", latest))
		return "", &trouble{reason: ReasonFailed, cause: "Trying it out did not finish"}
	}
	r.Skipped = latest
	k.report("codex "+latest, "a new version does not work with Mewla and is skipped, Codex stays on "+r.Version, err)
	return "", &trouble{reason: ReasonSkipped}
}

func (k *Keeper) trialFolder() (string, error) {
	if k.trials == "" {
		return os.MkdirTemp("", "mewla-agent-")
	}
	if err := os.MkdirAll(k.trials, 0o700); err != nil {
		return "", err
	}
	return os.MkdirTemp(k.trials, "")
}

// passService looks after Codex's background service, which has its own copy.
func (k *Keeper) passService(ctx context.Context, copy agentcopy.Copy, path string, r *record) {
	service := k.service()
	version := service.Version()
	if version == "" {
		r.ServiceLatest, r.ServiceReason, r.ServiceCause = "", "", ""
		return
	}
	latest, err := k.serviceSource.Latest(ctx)
	if err != nil {
		r.RetryAt = k.now().Add(soon)
		if r.ServiceReason == ReasonFailed || r.ServiceReason == ReasonSkipped {
			r.ServiceCause = cause(err)
		}
		return
	}
	r.ServiceLatest, r.ServiceReason, r.ServiceCause = "", "", ""
	if !newer(latest, version) {
		return
	}
	if leave := service.Left(); leave != nil {
		r.ServiceLatest, r.ServiceReason = latest, leave.Code
		return
	}
	if latest == r.Skipped {
		r.ServiceLatest, r.ServiceReason = latest, ReasonSkipped
		return
	}
	atWork := func() bool {
		busy, err := service.AtWork(ctx)
		if err != nil {
			logger.Info("cannot ask Codex's background service whether it is at work", applog.Err(err))
		}
		return busy || k.atWork(copy)
	}
	if atWork() {
		r.ServiceWaiting = true
		return
	}
	if _, trouble := k.tried(ctx, k.serviceSource, latest, path, r); trouble != nil {
		r.ServiceLatest, r.ServiceReason, r.ServiceCause = latest, trouble.reason, trouble.cause
		if r.RetryAt.IsZero() {
			r.RetryAt = trouble.retryAt
		}
		return
	}
	if atWork() {
		r.ServiceWaiting = true
		return
	}
	// Codex swaps its service's package in one step; that and the restart go
	// on should this daemon end.
	err = service.Update(outliving(ctx, nil), copy.Program, personEnv(path, filepath.Dir(copy.Program)))
	if ctx.Err() != nil {
		return
	}
	if now := service.Version(); newer(now, version) {
		logger.Info("updated Codex's background service", slog.String("from", version), slog.String("to", now))
		return
	}
	r.ServiceLatest, r.ServiceReason, r.ServiceCause = latest, ReasonFailed, cause(err)
	k.report("codex service "+latest, "the update of Codex's background service did not take, it stays on "+version, err)
}

// report tells Brain's Watch.
func (k *Keeper) report(subject, what string, err error) {
	detail := what
	if err != nil {
		detail += ": " + err.Error()
	}
	diag.Report("agent_update", diag.SeverityWarn, subject, detail)
}
