// Package agentupkeep keeps the agents on this computer up to date: Codex,
// Grok, OpenCode, pi, Claude Code and Antigravity (kinds.go). Once a day, and when a Session asks for a
// model the installed Codex does not list, it looks for a newer release where
// that install gets its own; tries the release in a folder of its own, the way
// Mewla uses it (check_unix.go); and only then puts it in, the install's own
// way (install.go). The copy that worked is set aside until the new one has
// started (keep.go), and an install cut off with the daemon is mended by the
// next one. Nothing is replaced while a Session of that agent has a turn, and
// one that starts meanwhile waits for the end of it (Launching). Brain's own
// long Session is moved to the new version while it rests (brain.go).
package agentupkeep

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/daoleno/mewla/daemon/agentcopy"
	"github.com/daoleno/mewla/daemon/applog"
	"github.com/daoleno/mewla/daemon/diag"
	"github.com/daoleno/mewla/daemon/hostdeps"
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
	// ReasonNotify: the person asked to be told, and to update it themselves.
	ReasonNotify = "notify"
	// ReasonSettings: the person's update choices could not be established.
	ReasonSettings     = "settings_unknown"
	ReasonRecovery     = "recovery"
	ReasonPackage      = "package_manager"
	ReasonSelfUpdating = "self_updating"
	ReasonManual       = "manual"
	ReasonManaged      = "managed"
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
	launchWait  = 2 * time.Minute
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
	// LastWorkingVersion is a repair target, never the installed version.
	LastWorkingVersion string `json:"lastWorkingVersion,omitempty"`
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
	// Waiting: a newer version waits for a turn to end, or with Open until
	// none of the agent is open.
	Waiting bool `json:"waiting,omitempty"`
	Open    bool `json:"open,omitempty"`
}

// record is what is kept between passes and restarts.
type record struct {
	// BehindSince gives an unchanged native installation a day to update
	// itself. It is cleared whenever the copy or the installed version changes.
	BehindSince time.Time `json:"behind_since,omitzero"`
	CheckedAt   time.Time `json:"checked_at"`
	Version     string    `json:"version,omitempty"`
	Latest      string    `json:"latest,omitempty"`
	Reason      string    `json:"reason,omitempty"`
	App         string    `json:"app,omitempty"`
	Command     string    `json:"command,omitempty"`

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
	// Only a proof tied to this copy and program can be reused.
	Proof   *checkProof `json:"proof,omitempty"`
	Skipped string      `json:"skipped,omitempty"`
	// Waiting: a newer version waits for a turn in a Session to end, and
	// ServiceWaiting: for one in Codex's background service.
	Waiting        bool `json:"waiting,omitempty"`
	ServiceWaiting bool `json:"service_waiting,omitempty"`
	// Open: it waits until none of the agent is open, which a turn's end alone
	// does not bring.
	Open bool `json:"open,omitempty"`
	// Asked: the person's Try again is kept while it waits.
	Asked bool `json:"asked,omitempty"`
	// Brain is Brain's own Session on this agent (brain.go).
	Brain *brainNote `json:"brain,omitempty"`
}

type installing struct {
	// Original and Written identify each destination across checks and restarts.
	Original []string    `json:"original,omitempty"`
	Written  []string    `json:"written,omitempty"`
	Digest   string      `json:"digest,omitempty"`
	Cask     *caskChange `json:"cask,omitempty"`

	Succeeded bool           `json:"succeeded,omitempty"`
	From      string         `json:"from"`
	To        string         `json:"to"`
	Copy      agentcopy.Copy `json:"copy"`
	Kept      aside          `json:"kept"`
	// Broken: From does not start, so there is nothing to go back to.
	Broken bool `json:"broken,omitempty"`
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
	// Brain is Brain's own Session on this computer, false when it has none;
	// MoveBrain ends it and starts it again in the same conversation.
	Brain     func() (Brain, bool)
	MoveBrain func(session, why string)
	// Updated is told when a new version of an agent is in.
	Updated func()
	// Off: this Mewla shows the agents' versions and updates none of them.
	Off bool
}

// keeper keeps one agent up to date.
type keeper struct {
	kind
	opts Options
	book *book

	// These are the outside world; tests replace them.
	identify func(string) (string, error)
	now      func() time.Time
	resolve  func(name string) (agentcopy.Copy, error)
	version  func(ctx context.Context, program string, env []string) (string, error)
	path     func() string
	// trials is where a new version is tried: on disk, not in the memory a
	// computer's temporary folder may be.
	trials string

	// installing is closed when the install under way has ended, nil when
	// there is none; launchedAt is when a Session last started the agent.
	gateMu     sync.Mutex
	installing chan struct{}
	launchedAt time.Time

	passMu *sync.Mutex // one pass at a time, of all the agents

	mu       sync.Mutex
	rec      record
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

// off: Windows shows versions and updates nothing yet.
func (k *keeper) off() bool { return k.opts.Off || runtime.GOOS == "windows" }

// keepRecord makes r what is known, now and after a restart.
func (k *keeper) keepRecord(r record) error {
	k.mu.Lock()
	k.rec = r
	k.mu.Unlock()
	err := k.book.put(k.id, r)
	if err != nil {
		logger.Warn("cannot keep what is known of the agents' updates", applog.Err(err))
	}
	return err
}

// Launching is called before a Session starts the agent. While an install replaces
// it there is none to start: the launch waits for the end of it.
func (k *keeper) Launching() error {
	return k.launch(context.Background())
}

func (k *keeper) launch(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, launchWait)
	defer cancel()
	var checked *installing
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		k.gateMu.Lock()
		if ended := k.installing; ended != nil {
			k.gateMu.Unlock()
			select {
			case <-ended:
				checked = nil
				continue
			case <-ctx.Done():
				return fmt.Errorf("waiting for the %s update: %w", k.name, ctx.Err())
			}
		}
		k.mu.Lock()
		pending := k.rec.Installing
		k.mu.Unlock()
		if pending == nil || pending == checked || runtime.GOOS == "windows" {
			k.launchedAt = k.now()
			k.gateMu.Unlock()
			return nil
		}
		k.gateMu.Unlock()
		if err := k.canStart(ctx, pending.Copy); err != nil {
			return fmt.Errorf("cannot start %s during recovery: %w", k.name, err)
		}
		checked = pending
	}
}

// Publish the verdict before waking launches. Cancellation leaves the durable
// install record pending until the next pass can finish recovery.
func (k *keeper) finishInstall(ctx context.Context, r *record) {
	if ctx.Err() == nil {
		k.mu.Lock()
		k.rec = *r
		k.mu.Unlock()
	}
	k.endInstall()
}

// Installing reports whether the agent is being replaced now.
func (k *keeper) Installing() bool {
	k.gateMu.Lock()
	defer k.gateMu.Unlock()
	return k.installing != nil
}

// beginInstall holds back Sessions that start the agent until endInstall. Without
// force it gives way to one that has just started, or that is at work, and
// says to which.
func (k *keeper) beginInstall(copy agentcopy.Copy, force bool) hold {
	k.gateMu.Lock()
	k.installing = make(chan struct{})
	since := k.now().Sub(k.launchedAt)
	k.gateMu.Unlock()
	held := free
	if !force {
		if held = k.holding(copy); held == free && since >= 0 && since < launchGrace {
			held = turn
		}
	}
	if held != free {
		k.endInstall()
	}
	return held
}

// waits notes what an update waits for.
func (r *record) waits(held hold) {
	if held == serviceTurn {
		r.ServiceWaiting = true
		return
	}
	r.Waiting, r.Open = true, held == open
}

func (k *keeper) endInstall() {
	k.gateMu.Lock()
	defer k.gateMu.Unlock()
	close(k.installing)
	k.installing = nil
}

// SetModels tells the keeper what the installed Codex lists, for Wanted.
func (k *keeper) SetModels(models func() []string) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.models = models
}

// Run keeps the agent up to date until ctx ends.
func (k *keeper) Run(ctx context.Context) {
	if k.off() {
		return
	}
	first := firstPass
	k.mu.Lock()
	if k.rec.Installing != nil {
		// Cut off with the last daemon: there may be none now.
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
		k.look(ctx)
		timer.Reset(pollEvery)
	}
}

// look is one look at the agent. One without a source updates itself: it is
// only watched, for Brain.
func (k *keeper) look(ctx context.Context) {
	if k.source != nil && k.due() {
		k.Pass(ctx)
	}
	if hostdeps.LoginSettingsKnown() {
		k.followBrain(ctx)
	}
}

func (k *keeper) due() bool {
	k.mu.Lock()
	r, wanted := k.rec, k.wanted
	k.mu.Unlock()
	if wanted {
		return true
	}
	if r.Waiting && !k.atWork(r.Copy) {
		return true
	}
	if !r.RetryAt.IsZero() && !k.now().Before(r.RetryAt) {
		return true
	}
	since := k.now().Sub(r.CheckedAt)
	if r.ServiceWaiting && since >= serviceEvery {
		return true
	}
	return since >= passEvery || since < 0
}

func (k *keeper) atWork(copy agentcopy.Copy) bool { return k.holding(copy) != free }

// holding is what keeps the agent from being replaced now.
func (k *keeper) holding(copy agentcopy.Copy) hold {
	if k.opts.AtWork != nil && k.opts.AtWork(k.id) {
		return turn
	}
	if k.outside == nil {
		return free
	}
	k.mu.Lock()
	closed := k.rec.Proof != nil && k.rec.Proof.Closed
	k.mu.Unlock()
	return k.outside(copy, closed, k.restingBrain())
}

// Wanted hears the model a Codex Session is started with. One of OpenAI's that
// the installed Codex does not list may need a newer Codex: look now.
func (k *keeper) Wanted(model string) {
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
func (k *keeper) Retry() {
	if k.off() {
		return
	}
	k.mu.Lock()
	k.wanted, k.again = true, true
	k.mu.Unlock()
	k.poke()
}

func (k *keeper) poke() {
	select {
	case k.wake <- struct{}{}:
	default:
	}
}

// status is the agent as the computer's page shows it.
func (k *keeper) status() Status {
	installing := k.Installing()
	k.mu.Lock()
	r, updating := k.rec, k.wanted || k.passing
	k.mu.Unlock()
	status := Status{ID: k.id, Version: r.Version, Updating: updating, Waiting: r.Waiting || r.ServiceWaiting, Open: r.Waiting && r.Open}
	switch {
	case r.Installing != nil && r.Reason == "":
		// Under way, or cut off with the daemon before and about to be mended.
		if !installing {
			status.Version, status.Reason = "", ReasonRecovery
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

// Pass looks after the agent once.
func (k *keeper) Pass(ctx context.Context) {
	if k.off() || k.source == nil {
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
	r := k.rec
	asked := k.again || r.Asked
	if asked {
		r.Skipped = ""
	}
	r.Asked = false
	k.wanted, k.again, k.passing = false, false, true
	k.mu.Unlock()
	defer func() {
		k.mu.Lock()
		k.passing = false
		k.mu.Unlock()
	}()
	k.pass(ctx, asked, &r)
	if ctx.Err() != nil {
		return // the daemon is stopping: nothing learned
	}
	_ = k.keepRecord(r)
}

func (k *keeper) pass(ctx context.Context, asked bool, r *record) {
	path := k.path()
	r.CheckedAt, r.RetryAt, r.Waiting, r.Open, r.ServiceWaiting = k.now(), time.Time{}, false, false, false
	if r.Installing != nil {
		k.mend(ctx, path, r)
		return
	}
	copy, err := k.resolve(k.command())
	if err != nil {
		// Not installed: nothing to keep, nothing to show.
		*r = record{CheckedAt: r.CheckedAt, Brain: r.Brain}
		return
	}
	if copy.Unconfirmed || !samePlace(r.Copy, copy) {
		r.Proof = nil
		r.Skipped = ""
		r.Held = ""
	}
	version, err := k.version(ctx, copy.Program, personEnv(path, filepath.Dir(copy.Program)))
	if ctx.Err() != nil {
		return
	}
	broken, slow := false, noVerdict(err)
	switch {
	case slow && (!asked || k.atWork(copy)):
		// Nothing to install over yet, and nothing that starts either. Asked to
		// all the same, it waits for the end of the work.
		logger.Warn(k.name+" could not be asked for its version", applog.Err(err), slog.String("path", copy.Program))
		r.Latest, r.Reason, r.Cause, r.RetryAt = "", ReasonBroken, cause(err), k.now().Add(pollEvery)
		r.Waiting, r.Asked = asked, asked
		return
	case err != nil:
		// Said first; the next pass installs over it, or this one when the
		// person has read it and pressed Try again.
		broken = r.Reason == ReasonBroken || asked
		r.Copy, r.Latest, r.Reason, r.Cause = copy, "", ReasonBroken, cause(err)
		if !broken {
			r.RetryAt = k.now().Add(soon)
			k.report(k.id, k.name+" does not start", err)
			return
		}
	default:
		if !samePlace(r.Copy, copy) || r.Version != version {
			r.BehindSince = time.Time{}
			if r.Reason == ReasonSettings {
				r.Reason = ""
			}
		}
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
	if copy.Unconfirmed || !hostdeps.LoginSettingsKnown() {
		r.unknownSettings(k.now())
		return
	}
	k.passCommand(ctx, copy, path, broken, r)
	if ctx.Err() != nil || r.Installing != nil || r.Waiting || r.ServiceWaiting || r.Reason == ReasonBroken || r.Reason == ReasonSettings {
		return
	}
	if k.service != nil {
		k.passService(ctx, copy, path, r)
	}
	if k.align != nil && k.stale(r.Version) && k.beginInstall(copy, false) == free {
		k.alignService(ctx, copy, path, r.Version)
		k.endInstall()
	}
}

func (r *record) unknownSettings(now time.Time) {
	r.Latest, r.Command, r.Cause, r.Reason = "", "", "", ReasonSettings
	r.RetryAt = now.Add(pollEvery)
}

// alignService brings what runs beside the command onto its version.
func (k *keeper) alignService(ctx context.Context, copy agentcopy.Copy, path, version string) {
	if err := k.align(ctx, copy, version, personEnv(path, filepath.Dir(copy.Program))); err != nil && ctx.Err() == nil {
		k.report(k.id+" service "+version, k.name+"'s background service did not start on the new version", err)
	}
}

// passCommand looks after the agent's command, including a repair on Retry.
func (k *keeper) passCommand(ctx context.Context, copy agentcopy.Copy, path string, broken bool, r *record) {
	src, leave := k.source(copy, path)
	if k.id == "claude" || k.id == "agy" || copy.Manager == agentcopy.Homebrew {
		// Never try to repair an unidentifiable installation by installing
		// over it, or ask for a release against an explicit policy.
		if broken {
			return
		}
		if leave != nil {
			switch leave.Code {
			case ReasonSelfUpdating:
				r.Reason, r.Latest, r.Command, r.Cause = "", "", "", ""
				r.BehindSince = time.Time{}
				return
			case ReasonSettings:
				r.unknownSettings(k.now())
				return
			case ReasonTurnedOff, ReasonPinned, ReasonManaged, ReasonManual:
				r.Reason, r.Latest, r.Command, r.Cause = leave.Code, "", leave.Command, ""
				r.BehindSince = time.Time{}
				return
			}
		}
	}
	if k.unfit != nil {
		if why := k.unfit(r.Version); why != nil {
			leave = why
		}
	}
	if cask, ok := src.(*agentCask); ok && cask.version(cask.installed) != r.Version {
		r.Reason, r.Command, r.Latest, r.Cause = ReasonManual, cask.Command(), "", ""
		return
	}
	if leave == nil && r.Held != "" {
		leave = &left{Code: ReasonPinned, Command: src.Command()}
	}
	newest := k.newest
	if leave == nil || src != nil && r.Held != "" {
		newest = src.Latest
	}
	latest, err := newest(ctx)
	if errors.Is(err, errCaskPinned) || errors.Is(err, errCaskChanged) {
		r.Reason, r.Latest, r.Command, r.Cause = ReasonManual, latest, src.Command(), ""
		if errors.Is(err, errCaskPinned) {
			if !newer(latest, r.Version) {
				r.Latest = ""
			}
			r.Reason = ReasonPinned
		}
		return
	}
	if err != nil {
		// Nothing learned: what was said stays said, with why nothing came of
		// another try.
		logger.Info("cannot ask for the newest "+k.name, applog.Err(err))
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
		r.BehindSince = time.Time{}
		return
	}
	if native, ok := src.(*nativeUpdate); ok {
		if native.name == "claude" && filepath.Base(copy.Real) != r.Version {
			r.Reason, r.Latest = ReasonOtherTool, latest
			return
		}
		if r.BehindSince.IsZero() || k.now().Before(r.BehindSince) {
			r.BehindSince = k.now()
		}
		if k.now().Sub(r.BehindSince) < passEvery {
			return
		}
	}
	r.Latest = latest
	if latest == r.Skipped {
		if !broken {
			r.Reason = ReasonSkipped
		}
		return
	}
	if !broken {
		held := k.holding(copy)
		if held == free && k.cutsService(ctx, src) {
			held = serviceTurn
		}
		if held != free {
			r.waits(held)
			return
		}
	}
	dir, err := k.trialFolder()
	if err != nil {
		logger.Warn("no folder to try a new "+k.name+" in", applog.Err(err))
		r.Reason, r.Cause = ReasonFailed, cause(err)
		return
	}
	defer os.RemoveAll(dir)
	old := copy.Program
	if broken {
		old = ""
	}
	version, trouble := k.tried(ctx, src, latest, old, dir, path, r)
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
	if held := k.beginInstall(copy, false); held != free {
		r.waits(held)
		r.Asked = broken
		return
	}
	defer k.finishInstall(ctx, r)
	if !broken && k.cutsService(ctx, src) {
		r.waits(serviceTurn)
		return
	}
	if !broken && !k.brainEnds(ctx, copy, version, r) {
		r.waits(open)
		return
	}
	// Each command has its own backup and final check. Only retry after
	// the previous attempt left the original installation intact.
	own := !broken && !k.mewlaFirst(src)
	if _, checked := src.(checkedSource); checked {
		own = false
	}
	if k.prepare(copy, src, version, broken, r) && k.apply(ctx, src, dir, path, r, own) {
		if k.prepare(copy, src, version, broken, r) {
			k.apply(ctx, src, dir, path, r, !own)
		}
	}
}

// prepare saves the copy that worked before the command can run.
func (k *keeper) prepare(copy agentcopy.Copy, src source, version string, broken bool, r *record) bool {
	failed := func(what string, err error) {
		if !broken {
			r.Reason = ReasonFailed
		}
		r.Cause = cause(err)
		k.report(k.id+" "+version, what, err)
	}
	dir, paths := src.Keeps()
	cut := &installing{From: r.Version, To: version, Copy: copy, Broken: broken}
	var staged string
	if checked, ok := src.(checkedSource); ok {
		staged = checked.stagedFile()
	}
	if s, ok := src.(*agentCask); ok {
		cut.Cask = &caskChange{From: s.installed, To: s.wanted}
		if present(filepath.Join(copy.Root, "Caskroom", copy.Package, s.wanted)) {
			r.Reason = ReasonManual
			return false
		}
	}
	if staged != "" {
		digest, err := binaryDigest(staged)
		if err != nil || !r.Proof.matches(copy, version, digest) {
			failed("cannot verify the staged executable", errInstallChanged)
			return false
		}
		cut.Digest = digest
	}
	if copy.Launcher != "" {
		for _, p := range paths {
			cut.Kept.Paths = append(cut.Kept.Paths, asidePath{Path: p})
		}
		original, err := revisions(cut.paths())
		if err != nil {
			failed("cannot verify the current installation", err)
			return false
		}
		cut.Original = original
	}
	kept, err := keep(dir, paths)
	if err != nil {
		failed("the update was not begun, the working copy cannot be set aside", err)
		return false
	}
	cut.Kept = kept
	r.Installing = cut
	if err := k.keepRecord(*r); err != nil {
		_, r.Installing = kept.drop(), nil
		failed("the update was not begun, it cannot be noted", err)
		return false
	}
	return true
}

// mewlaFirst: the agent's own update command knows ways of installing it that
// Mewla does not, so it goes first, but where the file that was tried is there
// already, and where it would restart Codex's background service.
func (k *keeper) mewlaFirst(src source) bool {
	if _, only := src.(*ownWay); only {
		return false
	}
	return holdsTried(src) || (k.service != nil && k.service().Version() != "")
}

// holdsTried: what src stages is the one file that is installed. The agent's
// own command would download it again.
func holdsTried(src source) bool {
	switch src.(type) {
	case *grokInstaller, *opencodeInstaller:
		return true
	}
	return false
}

// cutsService: the update of this install is left to Codex's own command, which
// restarts the background service too, and that one has a turn.
func (k *keeper) cutsService(ctx context.Context, src source) bool {
	if _, only := src.(*ownWay); !only || k.service == nil {
		return false
	}
	service := k.service()
	return service.Version() != "" && serviceAtWork(ctx, service)
}

func serviceAtWork(ctx context.Context, service backgroundService) bool {
	busy, err := service.AtWork(ctx)
	if err != nil {
		logger.Info("cannot ask Codex's background service whether it is at work", applog.Err(err))
	}
	return busy || err != nil
}

// updatesItself runs the agent's own update command and reports whether the
// version is in, or nothing else is to be tried.
func (k *keeper) updatesItself(ctx context.Context, copy agentcopy.Copy, src source, version, path string) (bool, error) {
	k.mu.Lock()
	skipped := k.rec.Skipped
	k.mu.Unlock()
	if k.update == nil || newer(skipped, version) {
		return false, nil // it would bring the one that does not work
	}
	env := personEnv(path, filepath.Dir(copy.Program))
	if own, ok := src.(interface{ env() []string }); ok {
		env = own.env()
	}
	args := k.update(version)
	_, err := tool(ctx, installTimeout, append(env, "CODEX_NON_INTERACTIVE=1"), copy.Program, args...)
	if ctx.Err() != nil {
		return true, ctx.Err()
	}
	now, saysErr := k.version(ctx, copy.Program, env)
	if saysErr == nil && !newer(version, now) {
		return true, nil
	}
	if err == nil && noVerdict(saysErr) {
		return true, saysErr // slow: settle asks again
	}
	words := ""
	if err != nil {
		words = err.Error()
	}
	if unknownInstallRe.MatchString(words) {
		err = fmt.Errorf("%w: %w", errNotKnown, err)
	}
	logger.Info(k.name+"'s own update command did not update it", applog.Err(err), slog.String("command", k.command()+" "+strings.Join(args, " ")))
	if _, only := src.(*ownWay); !only && errors.Is(err, errNotKnown) {
		return false, nil // Mewla knows this install
	}
	return false, err
}

// errNotKnown: the agent's own update command does not know how it was
// installed, and changed nothing.
var errNotKnown = errors.New("it does not know how it was installed")

var unknownInstallRe = regexp.MustCompile(`(?i)(could not detect|cannot detect) the .*installation method|cannot self-update|update .* manually`)

const checkLateCause = "Trying it out did not finish"

// samePlace reports whether two copies are one install, whatever its version.
func samePlace(a, b agentcopy.Copy) bool {
	return a.Launcher == b.Launcher && a.Program == b.Program && a.Manager == b.Manager && a.Root == b.Root && a.Package == b.Package
}

// trouble is why a new version was not put in.
type trouble struct {
	reason, cause string
	retryAt       time.Time
}

// tried puts src's newest release in dir and checks it there, beside old, the
// program that runs now ("" when none does), unless latest has passed before.
// It returns the version that passed.
func (k *keeper) tried(ctx context.Context, src source, latest, old, dir, path string, r *record) (string, *trouble) {
	program, err := src.Stage(ctx, dir, latest)
	if err != nil {
		if ctx.Err() != nil {
			return "", &trouble{}
		}
		if errors.Is(err, errManualUpdate) || errors.Is(err, errCaskChanged) {
			return "", &trouble{reason: ReasonManual}
		}
		// A broken download is not the release's fault.
		logger.Warn("cannot get the new "+k.name+" to try it", applog.Err(err), slog.String("version", latest))
		t := &trouble{reason: ReasonFailed, cause: cause(err)}
		if offline(err) {
			t.retryAt = k.now().Add(soon)
		}
		return "", t
	}

	digest, err := k.identify(program)
	if err != nil || r.Copy.Unconfirmed {
		return "", &trouble{reason: ReasonSettings, retryAt: k.now().Add(pollEvery)}
	}
	sourceID := fmt.Sprintf("%T", src)
	// Use the actual previous executable for the continuation. A link
	// that moves during the trial is not evidence for a version pair.
	var oldRevision string
	if k.id == "claude" && old != "" {
		oldRevision, err = fileRevision(old)
		if err != nil {
			return "", &trouble{reason: ReasonSettings, retryAt: k.now().Add(pollEvery)}
		}
		if actual, err := k.version(ctx, old, personEnv(path, filepath.Dir(old))); err != nil || actual != r.Version {
			return "", &trouble{retryAt: k.now().Add(pollEvery)}
		}
	}
	if r.Proof.matches(r.Copy, latest, digest) && r.Proof.Source == sourceID && r.Proof.From == r.Version && r.Proof.Previous == oldRevision {
		return latest, nil
	}
	r.Proof = nil
	passed, err := k.check(ctx, trial{Program: program, Old: old, Dir: dir, PATH: joinPath(append([]string{filepath.Dir(program)}, filepath.SplitList(path)...)...)})
	if oldRevision != "" {
		if after, statErr := fileRevision(old); statErr != nil || after != oldRevision {
			return "", &trouble{retryAt: k.now().Add(pollEvery)}
		}
	}
	switch {
	case err == nil:
		if _, ok := src.(checkedSource); ok {
			if passed.Version != latest {
				return "", &trouble{reason: ReasonFailed, cause: "The update did not return the expected version", retryAt: k.now().Add(soon)}
			}
		}
		if checked, err := k.identify(program); err != nil || checked != digest {
			return "", &trouble{reason: ReasonSettings, retryAt: k.now().Add(pollEvery)}
		}
		r.Proof = &checkProof{Place: r.Copy, Previous: oldRevision, Source: sourceID, Digest: digest, Version: passed.Version, From: r.Version}
		r.Proof.Resumes, r.Proof.Closed = passed.Resumes && old != "", passed.Closed
		if passed.Closed {
			logger.Info("the new "+k.name+" is put in once none of it is open", slog.String("version", passed.Version))
		}
		return passed.Version, nil
	case ctx.Err() != nil:
		return "", &trouble{}
	case errors.Is(err, errCheckLate):
		logger.Warn("the new "+k.name+" was not checked, it is tried again tomorrow", applog.Err(err), slog.String("version", latest))
		return "", &trouble{reason: ReasonFailed, cause: checkLateCause}
	}
	r.Skipped = latest
	k.report(k.id+" "+latest, "a new version does not work with Mewla and is skipped, "+k.name+" stays on "+r.Version, err)
	return "", &trouble{reason: ReasonSkipped}
}

func (k *keeper) trialFolder() (string, error) {
	if k.trials == "" {
		return os.MkdirTemp("", "mewla-agent-")
	}
	if err := os.MkdirAll(k.trials, 0o700); err != nil {
		return "", err
	}
	return os.MkdirTemp(k.trials, "")
}

// passService looks after Codex's background service, which has its own copy.
func (k *keeper) passService(ctx context.Context, copy agentcopy.Copy, path string, r *record) {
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
	atWork := func() bool { return serviceAtWork(ctx, service) || k.atWork(copy) }
	if atWork() {
		r.ServiceWaiting = true
		return
	}
	dir, err := k.trialFolder()
	if err != nil {
		logger.Warn("no folder to try a new "+k.name+" in", applog.Err(err))
		r.ServiceLatest, r.ServiceReason, r.ServiceCause = latest, ReasonFailed, cause(err)
		return
	}
	defer os.RemoveAll(dir)
	if trouble := k.serviceTrial(ctx, copy, latest, dir, path, r); trouble != nil {
		r.ServiceLatest, r.ServiceReason, r.ServiceCause = latest, trouble.reason, trouble.cause
		if r.RetryAt.IsZero() {
			r.RetryAt = trouble.retryAt
		}
		return
	}
	if k.beginInstall(copy, false) != free {
		r.ServiceWaiting = true
		return
	}
	defer k.endInstall()
	u := &updateRequest{cliVersion: r.Version, copy: copy, service: service, path: path, from: version, version: latest}
	err = k.startUpdate(ctx, u, func(run context.Context) error {
		return service.Update(run, copy.Program, personEnv(path, filepath.Dir(copy.Program)))
	})
	if ctx.Err() != nil {
		return
	}
	if !u.started {
		switch {
		case u.leave != nil:
			r.ServiceLatest, r.ServiceReason = latest, u.leave.Code
		case u.held != free:
			r.ServiceWaiting = true
		default:
			r.RetryAt = k.now().Add(pollEvery)
		}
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
func (k *keeper) report(subject, what string, err error) {
	detail := what
	if err != nil {
		detail += ": " + err.Error()
	}
	diag.Report("agent_update", diag.SeverityWarn, subject, detail)
}
