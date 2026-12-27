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
	"slices"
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
	ReasonPackage      = "package_manager"
	ReasonManual       = "manual"
	ReasonSelfUpdating = "self_updating"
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
	// Passed is the newest version that passed the check, Skipped the newest
	// that failed it: neither is tried again, unless the person asks.
	Passed  string `json:"passed,omitempty"`
	Skipped string `json:"skipped,omitempty"`
	// Waiting: a newer version waits for a turn in a Session to end, and
	// ServiceWaiting: for one in Codex's background service.
	Waiting        bool `json:"waiting,omitempty"`
	ServiceWaiting bool `json:"service_waiting,omitempty"`
	// Open: it waits until none of the agent is open, which a turn's end alone
	// does not bring.
	Open bool `json:"open,omitempty"`
	// Asked: the person's Try again is kept while it waits.
	Asked bool `json:"asked,omitempty"`
	// Closed is the version that an open one of before cannot go on beside.
	Closed string `json:"closed,omitempty"`
	// Resumed is the newest version that went on with a conversation of the
	// one before.
	Resumed     string `json:"resumed,omitempty"`
	ResumedFrom string `json:"resumed_from,omitempty"`
	// Brain is Brain's own Session on this agent (brain.go).
	Brain *brainNote `json:"brain,omitempty"`
}

type installing struct {
	// Original and Written identify each destination across checks and restarts.
	Original  []string       `json:"original,omitempty"`
	Written   []string       `json:"written,omitempty"`
	Digest    string         `json:"digest,omitempty"`
	Cask      *caskChange    `json:"cask,omitempty"`
	Finished  bool           `json:"finished,omitempty"`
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
	now     func() time.Time
	resolve func(name string) (agentcopy.Copy, error)
	version func(ctx context.Context, program string, env []string) (string, error)
	path    func() string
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
	for {
		k.gateMu.Lock()
		ended := k.installing
		if ended == nil {
			defer k.gateMu.Unlock()
			if err := ctx.Err(); err != nil {
				return err
			}
			k.mu.Lock()
			pending := k.rec.Installing != nil
			k.mu.Unlock()
			if pending {
				return fmt.Errorf("%s update has not been verified yet. Try again after recovery", k.name)
			}
			k.launchedAt = k.now()
			return nil
		}
		k.gateMu.Unlock()
		select {
		case <-ended:
		case <-ctx.Done():
			return fmt.Errorf("waiting for the %s update: %w", k.name, ctx.Err())
		}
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
	closed := k.rec.Closed != ""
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
	if r.Installing != nil && !k.mend(ctx, path, r) {
		return
	}
	copy, err := k.resolve(k.command())
	if err != nil {
		// Not installed: nothing to keep, nothing to show.
		*r = record{CheckedAt: r.CheckedAt, Passed: r.Passed, Skipped: r.Skipped, Resumed: r.Resumed, Brain: r.Brain}
		return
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
	k.passCommand(ctx, copy, path, broken, slow, r)
	if ctx.Err() != nil || r.Waiting || r.ServiceWaiting || r.Reason == ReasonBroken || r.Reason == ReasonSettings {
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

// passCommand looks after the agent's command. A broken one does not start:
// whatever works is better, unless it is only slow and something runs.
func (k *keeper) passCommand(ctx context.Context, copy agentcopy.Copy, path string, broken, slow bool, r *record) {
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
	if held := k.beginInstall(copy, broken && !slow); held != free {
		r.waits(held)
		r.Asked = slow
		return
	}
	defer k.finishInstall(ctx, r)
	if !hostdeps.LoginSettingsKnown() {
		r.unknownSettings(k.now())
		return
	}
	if !broken && k.cutsService(ctx, src) {
		r.waits(serviceTurn)
		return
	}
	if isolatedUpdate(src) {
		// Trial downloads can take minutes. Do not undo a separate update,
		// a switch of channel, a new opt-out or a changed launcher.
		fresh, err := k.resolve(k.command())
		if err != nil || fresh != copy {
			r.RetryAt = k.now().Add(pollEvery)
			return
		}
		now, err := k.version(ctx, copy.Program, personEnv(path, filepath.Dir(copy.Program)))
		if err != nil || now != r.Version {
			r.RetryAt = k.now().Add(pollEvery)
			return
		}
		next, leave := k.source(fresh, path)
		if leave != nil || !sameSource(src, next) {
			r.unknownSettings(k.now())
			return
		}
		if held := k.holding(copy); held != free {
			r.waits(held)
			return
		}
	}
	if !broken && !k.brainEnds(ctx, copy, version, r) {
		r.waits(open)
		return
	}
	k.install(ctx, copy, src, version, dir, path, broken, r)
}

// install puts version in, with the copy that worked set aside.
func (k *keeper) install(ctx context.Context, copy agentcopy.Copy, src source, version, trials, path string, broken bool, r *record) {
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
	switch s := src.(type) {
	case *nativeUpdate:
		staged = s.tried
	case *agentCask:
		staged = s.tried
		cut.Cask = &caskChange{From: s.installed, To: s.wanted}
		if present(filepath.Join(copy.Root, "Caskroom", copy.Package, s.wanted)) {
			r.Reason = ReasonManual
			return
		}
	}
	if staged != "" {
		digest, err := binaryDigest(staged)
		if err != nil {
			failed("cannot verify the staged executable", err)
			return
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
			return
		}
		cut.Original = original
	}
	kept, err := keep(dir, paths)
	if err != nil {
		failed("the update was not begun, the working copy cannot be set aside", err)
		return
	}
	cut.Kept = kept
	r.Installing = cut
	if err := k.keepRecord(*r); err != nil {
		_, r.Installing = kept.drop(), nil
		failed("the update was not begun, it cannot be noted", err)
		return
	}
	k.apply(ctx, src, trials, path, r)
}

// apply takes the lock after backup. A command that outlives this daemon
// holds it until it finishes. Failure to acquire the lock never permits a write.
func (k *keeper) apply(ctx context.Context, src source, trials, path string, r *record) {
	cut := r.Installing
	wait, cancel := context.WithTimeout(ctx, installTimeout)
	defer cancel()
	lock, err := takeInstallLock(wait, filepath.Join(k.opts.StateDir, "agent-install.lock"))
	if err == nil {
		defer lock.Close()
		err = k.beforeWrite(ctx, src, path, cut)
	}
	if err != nil {
		_, r.Installing = cut.Kept.drop(), nil
		var held heldBack
		switch {
		case errors.As(err, &held):
			r.waits(held.why)
		case errors.Is(err, errPreferencesChanged):
			r.unknownSettings(k.now())
		case errors.Is(err, errInstallChanged):
			r.RetryAt = k.now().Add(pollEvery)
		case errors.Is(err, errCaskChanged):
			r.Reason = ReasonManual
		case errors.Is(err, errCaskPinned):
			r.Reason = ReasonPinned
		default:
			r.Reason, r.Cause, r.RetryAt = ReasonFailed, cause(err), k.now().Add(soon)
		}
		return
	}
	err = k.put(outliving(ctx, lock), cut.Copy, src, trials, cut.To, path)
	cut.Finished, cut.Succeeded = true, err == nil
	if captureErr := cut.capture(); captureErr != nil {
		r.RetryAt = k.now().Add(pollEvery)
		return
	}
	if saveErr := k.keepRecord(*r); saveErr != nil {
		r.RetryAt = k.now().Add(pollEvery)
		return
	}
	k.settle(ctx, src, err, path, r)
}

func (k *keeper) put(ctx context.Context, copy agentcopy.Copy, src source, trials, version, path string) error {
	if isolatedUpdate(src) {
		return src.Install(ctx, trials, version)
	}
	if !k.mewlaFirst(src) {
		done, ownErr := k.updatesItself(ctx, copy, src, version, path)
		if done || errors.Is(ownErr, errNotKnown) {
			return ownErr
		}
		src.Tidy()
		return errors.Join(ownErr, src.Install(ctx, trials, version))
	}
	err := src.Install(ctx, trials, version)
	if err == nil || ctx.Err() != nil || !holdsTried(src) {
		return err
	}
	done, ownErr := k.updatesItself(ctx, copy, src, version, path)
	if done {
		return ownErr
	}
	return errors.Join(err, ownErr)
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
	if k.cutsService(ctx, src) {
		return true, errServiceBusy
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
var errServiceBusy = errors.New("Codex's background service is at work")

var unknownInstallRe = regexp.MustCompile(`(?i)(could not detect|cannot detect) the .*installation method|cannot self-update|update .* manually`)

// settle ends an install by what runs now, not by how the updater ended: npm
// under mise ends with an error after an install that took.
func (k *keeper) settle(ctx context.Context, src source, installErr error, path string, r *record) {
	cut := r.Installing
	if errors.Is(installErr, errInstallChanged) || errors.Is(installErr, errManualUpdate) {
		// A native installer got there first. We did not touch its files.
		// In particular do not roll a concurrently installed version back.
		_, r.Installing = cut.Kept.drop(), nil
		r.RetryAt = k.now().Add(pollEvery)
		r.Reason, r.Cause = "", ""
		return
	}
	if errors.Is(installErr, errServiceBusy) {
		// The very last look stopped the command before it changed anything.
		_, r.Installing = cut.Kept.drop(), nil
		r.Reason, r.Cause = "", ""
		r.waits(serviceTurn)
		return
	}
	now, err := k.runs(ctx, path, cut.Copy)
	if !k.inspectResult(ctx, path, now, err, r) {
		return
	}
	if cut.Cask != nil && (!cut.Succeeded || installErr != nil || now != cut.To || cut.Cask.verify(cut.Copy, cut.Cask.To) != nil) {
		k.rejectCask(ctx, path, r, installErr)
		return
	}
	if k.askLater(err, r) {
		return
	}
	if err == nil && !newer(cut.To, now) {
		if !k.stays(ctx, path, now, r) {
			return
		}
		_, r.Installing = cut.Kept.drop(), nil
		r.Version, r.Latest, r.Reason, r.Cause = now, "", "", ""
		r.BehindSince = time.Time{}
		logger.Info("updated "+k.name, slog.String("from", cut.From), slog.String("to", now))
		if k.opts.Updated != nil {
			k.opts.Updated()
		}
		return
	}
	problem, why := errors.Join(installErr, err), causeOf(installErr, err)
	if err != nil {
		// Nothing starts any more: put back what did.
		backErr := k.restore(ctx, path, r)
		if r.Installing == nil || ctx.Err() != nil {
			return
		}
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
		k.report(k.id+" "+cut.To, "the update did not take and no "+k.name+" starts, also not the "+cut.From+" that was put back", errors.Join(problem, err))
		return
	}
	_, r.Installing = cut.Kept.drop(), nil
	r.Version, r.Reason = now, ReasonFailed
	if errors.Is(installErr, errCaskPinned) || errors.Is(installErr, errCaskChanged) {
		r.Reason, r.Cause = ReasonManual, ""
		if errors.Is(installErr, errCaskPinned) {
			r.Reason = ReasonPinned
		}
		return
	}
	if errors.Is(installErr, errNotKnown) {
		// Nothing went wrong, it is the person's to update.
		r.Reason, r.Cause = ReasonOtherTool, ""
		return
	}
	k.report(k.id+" "+cut.To, "the update did not take, "+k.name+" stays on "+now, problem)
}

// stays reports whether version, which an install put in and which starts, stays
// there. If not, the working copy is back in its place.
func (k *keeper) stays(ctx context.Context, path, version string, r *record) bool {
	cut := r.Installing
	replaced := !cut.Broken && version != cut.From
	// The agent's own command takes the newest there is by then.
	// Verify the actual installed path after a native swap or a cask
	// upgrade, too. The package manager may wrap the tested executable.
	verify := k.id == "claude" || k.id == "agy" || cut.Cask != nil
	if replaced && (verify || version != cut.To && version != r.Passed) && !k.passesInPlace(ctx, path, version, r) {
		return false
	}
	if !k.stillOurs(ctx, path, r) {
		return false
	}
	if k.align == nil || !k.stale(version) {
		return true
	}
	held := k.holding(cut.Copy)
	if held == free {
		k.alignService(ctx, cut.Copy, path, version)
		return ctx.Err() == nil
	}
	if !replaced {
		return true
	}
	// Something began while the new one was put in. The next screen of the new
	// version would restart the background service under it, so there is to be
	// none until the end of it.
	logger.Info("a turn began during the update of "+k.name+", which waits for the end of it", slog.String("version", version))
	if k.goesBack(ctx, path, r) {
		r.Latest = cut.To
		r.waits(held)
	}
	return false
}

// passesInPlace tries a version that this computer has not tried where it is
// installed, and goes back when it does not work.
func (k *keeper) passesInPlace(ctx context.Context, path, version string, r *record) bool {
	err := errCheckLate
	if copy, gone := k.resolve(k.command()); gone == nil {
		dir, noFolder := k.trialFolder()
		if noFolder == nil {
			defer os.RemoveAll(dir)
			var result verdict
			result, err = k.check(ctx, trial{Program: copy.Program, Dir: dir, PATH: joinPath(append([]string{filepath.Dir(copy.Program)}, filepath.SplitList(path)...)...)})
			if err == nil && result.Version != version {
				err = errors.New("the checked version differs from the installed version")
			}
		}
	}
	if !k.stillOurs(ctx, path, r) {
		return false
	}
	if err == nil {
		r.Passed = version
		return true
	}
	if cut := r.Installing; cut.Broken {
		k.report(k.id+" "+version, "a version that does not work with Mewla is in, for the one before did not start", err)
		return true
	}
	if !k.goesBack(ctx, path, r) {
		return false
	}
	if r.Passed == version {
		r.Passed = ""
	}
	if r.Resumed == version {
		r.Resumed, r.ResumedFrom = "", ""
	}
	r.Latest = version
	if errors.Is(err, errCheckLate) {
		logger.Warn("the new "+k.name+" was not checked, it is tried again tomorrow", applog.Err(err), slog.String("version", version))
		r.Reason, r.Cause = ReasonFailed, checkLateCause
		return false
	}
	r.Reason, r.Skipped = ReasonSkipped, version
	k.report(k.id+" "+version, "a new version does not work with Mewla and is skipped, "+k.name+" stays on "+r.Version, err)
	return false
}

const checkLateCause = "Trying it out did not finish"

// goesBack ends an install of a version that starts with the one of before.
func (k *keeper) goesBack(ctx context.Context, path string, r *record) bool {
	cut := r.Installing
	backErr := k.restore(ctx, path, r)
	if r.Installing == nil || ctx.Err() != nil {
		return false
	}
	now, err := k.runs(ctx, path, cut.Copy)
	if backErr != nil || now != cut.From && err == nil {
		r.RetryAt = k.now().Add(pollEvery)
		return false
	}
	switch {
	case ctx.Err() != nil:
		return false
	case err != nil && noVerdict(err):
		k.unsure(err, r)
		return false
	case err != nil:
		// Still noted as begun: the next pass goes on from here.
		r.Latest, r.Reason, r.Cause, r.RetryAt = cut.To, ReasonBroken, cause(err), k.now().Add(soon)
		k.report(k.id+" "+cut.To, "no "+k.name+" starts, also not the "+cut.From+" that was put back", errors.Join(backErr, err))
		return false
	}
	_, r.Installing = cut.Kept.drop(), nil
	r.Copy, r.Version, r.Latest, r.Reason, r.Cause = cut.Copy, now, "", "", ""
	return true
}

// askLater reports that err says nothing about the new version yet, and has it
// asked again in a few minutes; meanwhile the page says that it does not start.
// After a few times the answer is no: a working one lies aside.
func (k *keeper) askLater(err error, r *record) bool {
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
func (k *keeper) unsure(err error, r *record) {
	cut := r.Installing
	_, r.Installing = cut.Kept.drop(), nil
	r.Copy, r.Version = cut.Copy, cut.From
	r.Latest, r.Reason, r.Cause, r.RetryAt = cut.To, ReasonBroken, cause(err), k.now().Add(pollEvery)
}

// mend ends an install that was begun and not ended: by a daemon that ended
// under it, or by this one when nothing started after it. It reports whether
// there is one to go on with.
func (k *keeper) mend(ctx context.Context, path string, r *record) bool {
	cut := r.Installing
	k.beginInstall(cut.Copy, true)
	defer k.finishInstall(ctx, r)
	wait, cancel := context.WithTimeout(ctx, installTimeout)
	defer cancel()
	lock, lockErr := takeInstallLock(wait, filepath.Join(k.opts.StateDir, "agent-install.lock"))
	if lockErr != nil {
		r.RetryAt = k.now().Add(pollEvery)
		return false
	}
	defer lock.Close()
	if captureErr := cut.capture(); captureErr != nil {
		r.unknownSettings(k.now())
		return false
	}
	if !cut.Finished && cut.Original != nil && slices.Equal(cut.Original, cut.Written) {
		// Interrupted before making any change (for example, while waiting
		// for brew info). Do not reinstall over the unchanged original.
		_, r.Installing = cut.Kept.drop(), nil
		return true
	}
	if !k.stillOurs(ctx, path, r) {
		return false
	}
	now, err := k.runs(ctx, path, cut.Copy)
	if !k.inspectResult(ctx, path, now, err, r) {
		return false
	}
	if cut.Cask != nil && (!cut.Succeeded || now != cut.To || cut.Cask.verify(cut.Copy, cut.Cask.To) != nil) {
		k.rejectCask(ctx, path, r, nil)
		return false
	}
	src, leave := k.source(cut.Copy, path)
	if leave != nil {
		src = nil
	}
	if k.askLater(err, r) {
		return false
	}
	if src != nil && hostdeps.LoginSettingsKnown() && err != nil && cut.Cask == nil {
		src.Tidy()
	}
	if err == nil {
		// It had ended well, or had changed nothing yet.
		if !k.stays(ctx, path, now, r) {
			r.Waiting, r.Open = false, false // this pass asks anew
			return r.Installing == nil && r.Reason == ""
		}
		_, r.Installing = cut.Kept.drop(), nil
		r.Copy, r.Version, r.Latest, r.Reason, r.Cause = cut.Copy, now, "", "", ""
		if now != cut.From {
			r.BehindSince = time.Time{}
			if k.opts.Updated != nil {
				k.opts.Updated()
			}
		}
		return true
	}
	logger.Warn("the update of "+k.name+" was cut off, and it does not start", applog.Err(err), slog.String("to", cut.To))
	// The working copy first: it needs no network.
	if backErr := k.restore(ctx, path, r); backErr == nil {
		why := cause(err)
		now, err = k.runs(ctx, path, cut.Copy)
		if ctx.Err() != nil {
			return false
		}
		if err == nil {
			_, r.Installing = cut.Kept.drop(), nil
			r.Copy, r.Version, r.Latest, r.Reason, r.Cause = cut.Copy, now, "", "", ""
			logger.Info("put the working "+k.name+" back", slog.String("version", now))
			if cut.Unasked >= unaskedTries {
				// It was not cut off, it never answered: not again at once.
				r.Latest, r.Reason, r.Cause = cut.To, ReasonFailed, why
				k.report(k.id+" "+cut.To, "the new "+k.name+" never said that it starts, it stays on "+now, errors.New(why))
				return false
			}
			return true
		}
		if noVerdict(err) {
			k.unsure(err, r)
			return false
		}
	}
	if r.Installing == nil || ctx.Err() != nil {
		return false
	}
	if src == nil || isolatedUpdate(src) || !hostdeps.LoginSettingsKnown() {
		r.Latest, r.Reason, r.Cause, r.RetryAt = cut.To, ReasonBroken, cause(err), k.now().Add(soon)
		return false
	}
	// Never install over a failed restore. A later pass can re-evaluate
	// ownership once the manager has settled.
	r.RetryAt = k.now().Add(pollEvery)
	return false
}

// samePlace reports whether two copies are one install, whatever its version.
func samePlace(a, b agentcopy.Copy) bool {
	return a.Launcher == b.Launcher && a.Program == b.Program && a.Manager == b.Manager && a.Root == b.Root && a.Package == b.Package
}

// runs is the version of copy that a Session started now would get. Another
// copy further down PATH is not it.
func (k *keeper) runs(ctx context.Context, path string, copy agentcopy.Copy) (string, error) {
	now, err := k.resolve(k.command())
	if err != nil {
		return "", err
	}
	if now.Unconfirmed {
		return "", errInstallChanged
	}
	if !samePlace(now, copy) {
		// A missing launcher can expose another copy farther down PATH. An
		// existing launcher resolving to a different installation is neither
		// missing nor ours to repair, even when its name has not changed.
		if _, err := os.Stat(copy.Program); !errors.Is(err, os.ErrNotExist) {
			return "", errInstallChanged
		}
		return "", fmt.Errorf("%s is gone, a Session would start %s", copy.Launcher, now.Launcher)
	}
	return k.version(ctx, now.Program, personEnv(path, filepath.Dir(now.Program)))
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
	if latest == r.Passed && !holdsTried(src) && !isolatedUpdate(src) {
		return latest, nil
	}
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
	if latest == r.Passed && !isolatedUpdate(src) {
		return latest, nil // fetched here, not while Sessions are held back
	}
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
	passed, err := k.check(ctx, trial{Program: program, Old: old, Dir: dir, PATH: joinPath(append([]string{filepath.Dir(program)}, filepath.SplitList(path)...)...)})
	if oldRevision != "" {
		if after, statErr := fileRevision(old); statErr != nil || after != oldRevision {
			return "", &trouble{retryAt: k.now().Add(pollEvery)}
		}
	}
	switch {
	case err == nil:
		if isolatedUpdate(src) {
			if passed.Version != latest {
				return "", &trouble{reason: ReasonFailed, cause: "The update did not return the expected version", retryAt: k.now().Add(soon)}
			}
			r.Resumed, r.ResumedFrom = "", ""
		}
		r.Passed, r.Closed = passed.Version, ""
		if passed.Resumes && old != "" {
			r.Resumed = passed.Version
			r.ResumedFrom = r.Version
		}
		if passed.Closed {
			r.Closed = passed.Version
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
	if _, trouble := k.tried(ctx, k.serviceSource, latest, copy.Program, dir, path, r); trouble != nil {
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
	if !hostdeps.LoginSettingsKnown() {
		r.unknownSettings(k.now())
		return
	}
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
func (k *keeper) report(subject, what string, err error) {
	detail := what
	if err != nil {
		detail += ": " + err.Error()
	}
	diag.Report("agent_update", diag.SeverityWarn, subject, detail)
}
