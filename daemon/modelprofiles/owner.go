package modelprofiles

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/daoleno/mewla/daemon/codexctl"
	"github.com/daoleno/mewla/daemon/listenhandoff"
	"github.com/daoleno/mewla/daemon/platform"
	"github.com/google/uuid"
)

// Typed control / wire error codes for App and CLI consumers.
const (
	CodeProfilesUnavailable        = "model_profiles_unavailable"
	CodeProfileNotFound            = "model_profile_not_found"
	CodeProfileConflict            = "model_profile_conflict"
	CodeProfileInvalid             = "model_profile_invalid"
	CodeProfileInUse               = "model_profile_in_use"
	CodeProfileUnsupported         = "model_profile_unsupported"
	CodeCredentialNotReady         = "model_profile_credential_not_ready"
	CodeCredentialStoreUnavailable = "credential_store_unavailable"
	CodeCredentialStoreFailed      = "credential_store_failed"
	CodeBindingNotFound            = "route_binding_not_found"
	CodeBindingConflict            = "route_binding_conflict"
	CodeBindingBusy                = "route_binding_busy"
	CodeBindingIncompatible        = "route_binding_incompatible"
	CodeBindingNotRouted           = "route_binding_not_routed"
	CodeContractUnverified         = "model_profile_contract_unverified"
	CodeModelUnsupported           = "model_unsupported"
	CodeReasoningEffortUnsupported = "reasoning_effort_unsupported"
	CodeDiscoveryCacheInvalid      = "provider_discovery_cache_invalid"
	CodeRouteListenerFailed        = "route_listener_failed"
	CodeRouteSnapshotInvalid       = "route_snapshot_invalid"
	CodeLaunchBypass               = "model_profile_bypass"
	CodeConnectionTestFailed       = "provider_connection_test_failed"
)

// OwnerConfig configures production Owner paths and seams.
type OwnerConfig struct {
	// DetectUpstreamAPI probes a custom Provider endpoint when it is saved
	// to learn which API it speaks (detectUpstreamAPI). The daemon turns it
	// on; tests whose fake upstreams count requests leave it off.
	DetectUpstreamAPI bool
	// ReplyTap sees the Anthropic replies the gateway streams to agents
	// (Brain Chat's live text); nil sees none.
	ReplyTap ReplyTap
	// ProviderChanged wakes held requests after a switch or key repair.
	ProviderChanged func(client string)
	ProfilesPath    string
	RoutesPath      string
	ListenerPath    string
	DiscoveryPath   string // secret-free TTL/LKG model id cache
	ModelsDevURL    string // models.dev metadata feed; empty disables refresh
	// CodexCatalog reads the installed Codex's own model catalog (see
	// codex_binary_catalog.go). Nil leaves the Codex picker on Codex's
	// models_cache.json and the pinned catalog.
	CodexCatalog CodexCatalogReader
	// ModelsObserved queues downstream metadata work without blocking discovery.
	ModelsObserved func([]string)
	Lookup         func(string) (string, bool)
	Credentials    CredentialStore // Mewla private store (or test fake); optional
	Verifier       ProfileContractVerifier
	// SessionProbe checks restored sessions before new launches begin.
	SessionProbe func(string) (SessionLiveness, error)
	// LiveRouteEndpoints reports addresses embedded in surviving provider clients.
	// Only endpoints whose opaque route is retained by this Owner are restored.
	LiveRouteEndpoints func() ([]LiveRouteEndpoint, error)
	ListenNetwork      string // default "tcp"
	// PreferAddr overrides ListenerFile for tests when the listener is started
	// (live-route restore or first managed launch).
	PreferAddr string
	// RoutesPersistHook is a test seam installed on the route-state file before
	// StartOwner sweeps provisionals / starts the listener.
	RoutesPersistHook func(phase string) error
	// ListenerPersistHook is a test seam installed on the listener file before
	// StartOwner converges inert metadata or restores a sticky listener.
	ListenerPersistHook func(phase string) error
	// CodexControlDir, when set, is the daemon-owned root for per-session
	// Codex app-server control sockets. Managed Codex launches with a Mewla
	// route then run in live-control mode (headless app server + `--remote`
	// TUI), exposing the native thread/settings/update mutation surface to
	// the daemon. Empty keeps the legacy embedded-TUI launch.
	CodexControlDir string
	// CodexDeveloperNote is CompileOptions.CodexDeveloperNote for the live
	// launches this Owner compiles.
	CodexDeveloperNote func(command string) string
	// CodexServerWait is CompileOptions.CodexServerWait (the mewla program)
	// for the live launches this Owner compiles.
	CodexServerWait string
	// GatewayAddr, when set, enables the machine-level Codex gateway on the
	// stable loopback address baked into the takeover projection.
	GatewayAddr string
	// GatewayStateDir is the daemon-owned state dir for the gateway and the
	// Codex config takeover (state + exact backups).
	GatewayStateDir string
	// CodexConfigPath is the CLI's native Codex config file for the takeover
	// projection (CODEX_HOME-aware; empty disables takeover management).
	CodexConfigPath string
	// ClaudeSettingsPath is Claude Code's user settings file. When set, the
	// gateway is projected into its env so every Claude on the machine reaches
	// the selected Claude Provider (empty disables the projection).
	ClaudeSettingsPath string
}

// Owner is the production lifecycle owner for catalog + RouteTable + loopback Router.
// All RouteTable mutations that touch durable state run under Owner.mu as
// mutate+persist transactions with snapshot rollback on save failure.
//
// The loopback listener is started only when live routes are restored or on the
// first managed launch. Cold installs with an empty catalog and no routes stay
// inert: no listen socket and no listener-state file write.
type Owner struct {
	mu              sync.Mutex
	replyTap        ReplyTap
	providerChanged func(string)
	store           *Store
	table           *RouteTable
	codexControlDir string
	codexNote       func(command string) string
	codexServerWait string
	gateway         *Gateway
	claudeTakeover  *ClaudeTakeover
	takeover        *Takeover
	// gatewayStateDir holds the gateway token; set once at start.
	gatewayStateDir string
	gatewayBypass   func() bool
	// nativeMu guards the per-route native-settings monitor registry.
	nativeMu       sync.Mutex
	nativeMonitors map[string]*codexctl.Monitor
	// nativeSettingsLookup, when set (tests), replaces the monitor-backed
	// authoritative native settings source.
	nativeSettingsLookup func(routeID string) (codexctl.NativeSettings, bool)
	// nativeThread names the thread a Session's agent announced ("" when it has
	// not). Unset, monitors find the thread themselves.
	nativeThread  func(sessionID string) string
	router        *Router
	routes        *RouteStateFile
	listener      *ListenerFile
	ln            net.Listener
	srv           *http.Server
	addr          string
	listenNetwork string
	preferAddr    string
	lookup        func(string) (string, bool)
	creds         CredentialStore
	// upstreamAPIDetect finds the API a custom endpoint speaks when it is
	// saved (detectUpstreamAPI; tests replace it).
	upstreamAPIDetect func(ctx context.Context, executorID, baseURL, secret string) (string, bool)
	// failover moves model requests from a failing connection to its
	// fallback, for the router and the gateway alike.
	failover *failover
	// usage keeps what each connection's model requests used and the last
	// ones that failed, for its Provider page.
	usage    *usageLog
	verifier ProfileContractVerifier
	started  bool
	closed   bool
	// idleListenerOwned is true when this Owner started the loopback listener
	// from an inert (no live routes) state and may tear it down on failed first
	// launch / last Abort when no routes remain.
	idleListenerOwned    bool
	listenerBackupRaw    []byte
	listenerBackupHad    bool
	listenerBackupSet    bool
	discovery            *modelDiscoveryCache
	routeRefresh         map[string]*routeRefreshCall
	modelsDev            *modelsDevCatalog
	codexCatalog         CodexCatalogReader
	modelsObserved       func([]string)
	discoveryPath        string
	discoveryLoadWarning error
	// editHook is a test failpoint seam for Provider edit transactions
	// (before_stage/after_stage/before_commit/after_commit/before_cleanup/
	// after_cleanup); it never runs in production.
	editHook func(phase string) error
	// restoreNotices records durable routes restored at StartOwner whose
	// persisted contract drifted from what the current daemon would admit (for
	// example after a daemon upgrade). Set before start and never mutated;
	// surfaced for startup logging and diagnostics only — the routes stay live.
	restoreNotices []RestoreContractNotice
	// credentialSweepWarning records a best-effort orphan-sweep failure; the
	// sweep is deterministic and retried on the next start.
	credentialSweepWarning error

	// backgroundCtx bounds advisory goroutines; Close cancels and joins them.
	backgroundCtx    context.Context
	cancelBackground context.CancelFunc
	background       sync.WaitGroup
	// Provider tasks may take mu. Close joins them after releasing it.
	providerTasks sync.WaitGroup
}

// SessionLaunchPlan is the secret-free result of resolving a profile for create.
type SessionLaunchPlan struct {
	Applied       bool
	Bypass        bool
	Command       string
	Env           map[string]string
	ProvisionalID string
	State         SessionRouteState
	Wire          WireBinding
	Launch        ResolvedLaunch
	Persist       PersistResult
	// CodexControlSocket is the app-server control socket when the launch runs
	// in live-control mode (empty otherwise).
	CodexControlSocket string
}

// WireSessionSnapshot is the control-plane Session Provider selection projection.
// Generation, activation history, and degradation facts are not ordinary public.
type WireSessionSnapshot struct {
	Launched *WireBinding `json:"launched,omitempty"`
	Current  *WireBinding `json:"current,omitempty"`
	Ready    bool         `json:"credential_ready"`
}

// CatalogProjection is an atomic catalog + views snapshot for control-plane
// list/mutation replies (same Store read lock / Owner transaction boundary).
type CatalogProjection struct {
	Catalog Catalog
	Views   []ProfileView
}

// RestoreContractNotices returns the durable routes restored at StartOwner
// whose persisted contract drifted from the current daemon authority
// (secret-free). Released routes are omitted; retained routes keep advisory
// notices for startup logging and diagnostics. Empty when nothing drifted.
func (o *Owner) RestoreContractNotices() []RestoreContractNotice {
	if o == nil {
		return nil
	}
	out := make([]RestoreContractNotice, 0, len(o.restoreNotices))
	for _, notice := range o.restoreNotices {
		if _, exists := o.table.Get(notice.SessionID); exists {
			out = append(out, notice)
		}
	}
	return out
}

// StartOwner loads catalog + durable routes. Missing profile/route files are OK
// (empty). Malformed route snapshots fail closed. Routes whose contract no
// longer verifies under the current daemon authority are still restored and
// kept serving — drift is advisory (reported via RestoreContractNotices for
// startup logging), never destructive, so a snapshot written under an older
// daemon contract can never brick startup nor drop a live Session. The restored
// binding remains authoritative at the Router boundary: stale request payloads
// are normalized to it, while only an explicit Codex model-switch signal may
// mutate the Session runtime.
//
// Listener semantics:
//   - Live (committed) routes: bind the persisted (or PreferAddr) port or fail
//     closed, then serve the Router and refresh listener-state.
//   - No live routes: remain inert — no loopback listener and no listener-state
//     write. Stale/malformed listener metadata is ignored, not rewritten.
//     Catalog CRUD works; the listener starts atomically on first managed launch.
//
// pending:* provisional bindings are cleanup records, never live Sessions. On
// start they are quarantined and removed (and listener metadata cleared when no
// live routes remain) before hasRoutes / sticky listen. Failure to persist that
// sweep fails StartOwner closed.
func StartOwner(cfg OwnerConfig) (*Owner, error) {
	profilesPath := strings.TrimSpace(cfg.ProfilesPath)
	routesPath := strings.TrimSpace(cfg.RoutesPath)
	listenerPath := strings.TrimSpace(cfg.ListenerPath)
	if profilesPath == "" || routesPath == "" || listenerPath == "" {
		return nil, fmt.Errorf("%w: profiles, routes, and listener paths are required", ErrInvalid)
	}
	lookup := cfg.Lookup
	if lookup == nil {
		lookup = lookupEnv
	}
	verifier := cfg.Verifier
	if verifier == nil {
		verifier = BuiltinEnvelopeVerifier{}
	}
	codexControlDir := strings.TrimSpace(cfg.CodexControlDir)
	if codexControlDir != "" {
		// The live-control launch redirects the app-server output and pid to
		// this directory before exec'ing the TUI client. Missing here means
		// the app-server half never starts and the --remote TUI client dies;
		// fail closed at startup instead of launching a broken pane.
		if err := platform.MkdirPrivate(codexControlDir); err != nil {
			return nil, fmt.Errorf("%w: create codex control dir: %v", ErrInvalid, err)
		}
	}

	store, err := NewStore(profilesPath)
	if err != nil {
		return nil, err
	}
	if err := store.MigrateProviderSlugs(); err != nil {
		return nil, fmt.Errorf("migrate provider slugs: %w", err)
	}
	store.SetLookup(lookup)
	if err := reauthorizeCatalogProfiles(store, verifier); err != nil {
		return nil, err
	}

	table := NewRouteTable()
	table.SetLookup(lookup)
	table.SetCredentials(cfg.Credentials)
	table.SetContractVerifier(verifier)

	routes, err := NewRouteStateFile(routesPath)
	if err != nil {
		return nil, err
	}
	if cfg.RoutesPersistHook != nil {
		routes.SetPersistHook(cfg.RoutesPersistHook)
	}
	notices, err := routes.Load(table)
	if err != nil {
		return nil, err
	}

	listenerFile, err := NewListenerFile(listenerPath)
	if err != nil {
		return nil, err
	}
	if cfg.ListenerPersistHook != nil {
		listenerFile.SetPersistHook(cfg.ListenerPersistHook)
	}
	network := strings.TrimSpace(cfg.ListenNetwork)
	if network == "" {
		network = "tcp"
	}

	o := &Owner{
		replyTap:        cfg.ReplyTap,
		providerChanged: cfg.ProviderChanged,
		store:           store,
		table:           table,
		routes:          routes,
		listener:        listenerFile,
		listenNetwork:   network,
		preferAddr:      strings.TrimSpace(cfg.PreferAddr),
		lookup:          lookup,
		creds:           cfg.Credentials,
		verifier:        verifier,
		started:         true,
		discovery:       newModelDiscoveryCache(),
		modelsObserved:  cfg.ModelsObserved,
		discoveryPath:   strings.TrimSpace(cfg.DiscoveryPath),
		restoreNotices:  notices,
		codexControlDir: codexControlDir,
		codexNote:       cfg.CodexDeveloperNote,
		codexServerWait: strings.TrimSpace(cfg.CodexServerWait),
		nativeMonitors:  map[string]*codexctl.Monitor{},
	}
	if cfg.DetectUpstreamAPI {
		o.upstreamAPIDetect = func(ctx context.Context, executorID, baseURL, secret string) (string, bool) {
			return detectUpstreamAPI(ctx, NewSafeHTTPClient(upstreamAPIProbeTimeout), executorID, baseURL, secret)
		}
	}
	modelsDevPath := ""
	if strings.TrimSpace(cfg.DiscoveryPath) != "" {
		modelsDevPath = filepath.Join(filepath.Dir(cfg.DiscoveryPath), modelsDevCacheFile)
	}
	o.backgroundCtx, o.cancelBackground = context.WithCancel(context.Background())
	o.failover = &failover{rests: newConnectionRests(), fallbackOf: o.failoverFor, claudeStandIn: o.gatewayClaudeStandIn}
	usagePath := ""
	if strings.TrimSpace(cfg.DiscoveryPath) != "" {
		usagePath = filepath.Join(filepath.Dir(cfg.DiscoveryPath), providerUsageFile)
	}
	o.usage = newUsageLog(usagePath)
	o.usage.prices = o.usagePrices
	o.modelsDev = newModelsDevCatalog(modelsDevPath, cfg.ModelsDevURL)
	_ = o.modelsDev.load()
	o.codexCatalog = cfg.CodexCatalog
	if err := o.recoverProviderSwitchJournal(); err != nil {
		_ = o.Close()
		return nil, err
	}
	o.router = NewRouter(o.table, WithRouterLookup(lookup), WithRouterCredentials(cfg.Credentials), WithRouterReliableModelCatalog(o.routeModelCatalog), WithRouterModelRefresh(o.refreshRouteModelCatalog), WithRouterModelSwitch(o.ApplyTerminalModelSwitch), WithRouterNativeSettings(o.nativeSettingsForRoute), WithRouterFailover(o.failover), WithRouterUsage(o.usage), WithRouterReplyTap(o.replyTap))
	if err := o.startGateway(cfg); err != nil {
		_ = o.Close()
		return nil, err
	}
	// Metadata enrichment is advisory and never part of startup or first request.
	// Close cancels and joins it, so no refresh outlives the Owner.
	if o.modelsDev.url != "" && o.modelsDev.stale() {
		o.background.Add(1)
		go func() {
			defer o.background.Done()
			_ = o.modelsDev.refresh(o.backgroundCtx)
		}()
	}
	if o.discoveryPath != "" {
		if err := o.discovery.load(o.discoveryPath); err != nil {
			o.discoveryLoadWarning = fmt.Errorf("%w: %v", ErrDiscoveryCacheInvalid, err)
		}
	}
	o.mu.Lock()
	// Deterministic crash recovery for the unified Provider edit: remove every
	// provider:* credential ref that no catalog row or route binding references
	// (staged secrets from crashed edits, old secrets whose cleanup did not run).
	o.sweepOrphanProviderCredentialsLocked()
	sweepErr := o.sweepRestoredRoutesLocked(cfg.SessionProbe)
	// Stale live-control artifacts: restored bindings whose recorded app-server
	// pid is dead (or no longer matches) leave daemon-owned socket/pid/log
	// files behind. Remove them so sessions restart clean; a live matching
	// app server (daemon restart while the pane survives) is left untouched.
	for _, state := range o.table.Snapshot() {
		SweepCodexControlArtifacts(state.Binding.CodexControlSocket)
	}
	hasRoutes := o.table.Len() > 0
	var listenErr error
	if sweepErr == nil {
		if hasRoutes {
			_, listenErr = o.ensureListenerLocked(true)
			if listenErr == nil && cfg.LiveRouteEndpoints != nil {
				var endpoints []LiveRouteEndpoint
				endpoints, listenErr = cfg.LiveRouteEndpoints()
				if listenErr == nil {
					listenErr = o.restoreLiveRouteListenersLocked(endpoints)
				}
			}
		} else {
			// Zero live routes after load/sweep: always converge Mewla-owned
			// listener metadata to inert, including retries after a prior
			// sweep that already removed pending:* but failed RemoveDurable.
			listenErr = o.convergeInertListenerMetadataLocked()
		}
	}
	o.mu.Unlock()
	if sweepErr != nil {
		_ = o.Close()
		return nil, sweepErr
	}
	if listenErr != nil && !listenerMetadataApplied(listenErr) {
		_ = o.Close()
		return nil, listenErr
	}
	// Stops with the background context; Close joins it after letting go of o.mu.
	if o.upstreamAPIDetect != nil {
		o.providerTasks.Go(func() { o.detectSavedUpstreamAPIs(o.backgroundCtx) })
	}
	if o.gateway != nil && o.discoveryPath != "" {
		saved := o.store.Catalog().Profiles
		o.providerTasks.Go(func() { o.renewProviderModels(o.backgroundCtx, 6*time.Hour, saved) })
	}
	return o, nil
}

const provisionalSessionPrefix = "pending:"

func isProvisionalSessionID(sessionID string) bool {
	return strings.HasPrefix(strings.TrimSpace(sessionID), provisionalSessionPrefix)
}

// sweepRestoredRoutesLocked removes abandoned launches and absent sessions before
// live-route listener decisions. Caller must hold o.mu.
func (o *Owner) sweepRestoredRoutesLocked(probe func(string) (SessionLiveness, error)) error {
	if o == nil || o.table == nil {
		return nil
	}
	pending := make([]string, 0)
	for _, state := range o.table.Snapshot() {
		if isProvisionalSessionID(state.Binding.SessionID) {
			pending = append(pending, state.Binding.SessionID)
		} else if probe != nil {
			presence, err := probe(state.Binding.SessionID)
			if err == nil && presence == SessionLivenessAbsent {
				pending = append(pending, state.Binding.SessionID)
			}
		}
	}
	if len(pending) == 0 {
		return nil
	}
	before := o.table.Snapshot()
	for _, id := range pending {
		if err := o.table.Release(id); err != nil && !errors.Is(err, ErrBindingNotFound) {
			o.table.ReplaceSnapshot(before)
			return fmt.Errorf("%w: release orphan route %s: %v", ErrLaunchCleanupIncomplete, id, err)
		}
	}
	after := o.table.Snapshot()
	if err := o.persistStatesLocked(after); err != nil {
		if errors.Is(err, ErrPersistDirSync) {
			// Rename committed: keep swept memory aligned with disk.
		} else {
			o.table.ReplaceSnapshot(before)
			return fmt.Errorf("%w: persist route sweep: %w", ErrLaunchCleanupIncomplete, err)
		}
	}
	// Listener metadata is converged by StartOwner after sweep when the table
	// is empty so a failed RemoveDurable can retry on the next startup even
	// when no pending:* entries remain.
	return nil
}

// convergeInertListenerMetadataLocked removes stale Mewla-owned listener metadata
// when there are zero live routes. Fail closed on not-applied removal; allow
// applied+ErrPersistDirSync conservatively. Caller must hold o.mu.
func (o *Owner) convergeInertListenerMetadataLocked() error {
	if o == nil || o.listener == nil {
		return nil
	}
	if o.table != nil && o.table.Len() > 0 {
		return nil
	}
	if o.srv != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		_ = o.srv.Shutdown(ctx)
		cancel()
	}
	if o.ln != nil {
		_ = o.ln.Close()
	}
	o.ln = nil
	o.srv = nil
	o.addr = ""
	if err := o.listener.RemoveDurable(); err != nil && !listenerMetadataApplied(err) {
		return fmt.Errorf("%w: converge inert listener metadata: %w", ErrLaunchCleanupIncomplete, err)
	} else if errors.Is(err, ErrPersistDirSync) {
		return err
	}
	return nil
}

// ensureListenerLocked binds and serves the loopback Router if needed.
// sticky=true requires the persisted (or PreferAddr) listen address — used when
// restoring live routes. sticky=false ignores stale listener metadata and may
// fall back to an ephemeral port (first managed launch / PreferAddr conflict).
// Returns PersistResult for listener-state durability (ErrPersistDirSync =>
// Applied+!Durable). Caller must hold o.mu.
func (o *Owner) ensureListenerLocked(sticky bool) (PersistResult, error) {
	if o == nil {
		return PersistResult{}, fmt.Errorf("%w: owner not started", ErrInvalid)
	}
	if o.closed {
		return PersistResult{}, fmt.Errorf("%w: owner closed", ErrInvalid)
	}
	if o.ln != nil && o.srv != nil && strings.TrimSpace(o.addr) != "" {
		return PersistResult{Applied: true, Durable: true}, nil
	}

	fromIdle := true
	if !sticky {
		if err := o.captureListenerBackupLocked(); err != nil {
			return PersistResult{}, err
		}
	}

	prefer := strings.TrimSpace(o.preferAddr)
	if prefer == "" && sticky {
		loaded, err := o.listener.Load()
		if err != nil {
			return PersistResult{}, err
		}
		if strings.TrimSpace(loaded) == "" {
			return PersistResult{}, fmt.Errorf("%w: live routes require persisted listen addr", ErrListenerFailed)
		}
		prefer = loaded
	}

	ln, addr, err := bindLoopbackListener(o.listenNetwork, prefer, sticky)
	if err != nil {
		return PersistResult{}, err
	}
	saveErr := o.listener.Save(addr)
	if saveErr != nil && !errors.Is(saveErr, ErrPersistDirSync) {
		_ = ln.Close()
		return PersistResult{Applied: false, Durable: false}, saveErr
	}

	if o.router == nil {
		o.router = NewRouter(o.table, WithRouterLookup(o.lookup), WithRouterCredentials(o.creds), WithRouterReliableModelCatalog(o.routeModelCatalog), WithRouterModelRefresh(o.refreshRouteModelCatalog), WithRouterModelSwitch(o.ApplyTerminalModelSwitch), WithRouterNativeSettings(o.nativeSettingsForRoute), WithRouterFailover(o.failover), WithRouterUsage(o.usage), WithRouterReplyTap(o.replyTap))
	}
	srv := &http.Server{
		Handler:           o.router.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	o.ln = ln
	o.srv = srv
	o.addr = addr
	if fromIdle && !sticky {
		o.idleListenerOwned = true
	}
	go func() {
		_ = srv.Serve(ln)
	}()
	if saveErr != nil && errors.Is(saveErr, ErrPersistDirSync) {
		return PersistResult{Applied: true, Durable: false}, saveErr
	}
	return PersistResult{Applied: true, Durable: true}, nil
}

func (o *Owner) captureListenerBackupLocked() error {
	if o == nil || o.listener == nil {
		return fmt.Errorf("%w: listener file is not configured", ErrInvalid)
	}
	if o.listenerBackupSet {
		return nil
	}
	raw, err := o.listener.readBytes()
	if err != nil {
		if os.IsNotExist(err) {
			o.listenerBackupHad = false
			o.listenerBackupRaw = nil
			o.listenerBackupSet = true
			return nil
		}
		// Present-but-unreadable (or other IO): fail closed before Save.
		return fmt.Errorf("%w: read listener metadata: %v", ErrInvalid, err)
	}
	o.listenerBackupHad = true
	o.listenerBackupRaw = append([]byte{}, raw...)
	o.listenerBackupSet = true
	return nil
}

// releaseIdleListenerLocked stops a listener this Owner started from inert when
// no live routes remain, restoring prior listener metadata bytes (or removing
// a file this attempt created). Never deletes unrelated live-route listener
// state (idleListenerOwned=false).
//
// On pre-rename / not-applied restore failure, retains idleListenerOwned and the
// exact original backup so cleanup is retryable. Clears ownership + backup only
// after restore/remove is applied (including ErrPersistDirSync).
func (o *Owner) releaseIdleListenerLocked() error {
	if o == nil || !o.idleListenerOwned {
		return nil
	}
	if o.table != nil && o.table.Len() > 0 {
		return nil
	}
	var first error
	if o.srv != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		if err := o.srv.Shutdown(ctx); err != nil && !errors.Is(err, http.ErrServerClosed) {
			first = err
		}
		cancel()
	}
	if o.ln != nil {
		_ = o.ln.Close()
	}
	o.ln = nil
	o.srv = nil
	o.addr = ""

	restoreErr := o.restoreListenerBackupLocked()
	if restoreErr != nil {
		first = joinErrors(first, restoreErr)
	}
	if listenerMetadataApplied(restoreErr) {
		o.idleListenerOwned = false
		o.listenerBackupSet = false
		o.listenerBackupHad = false
		o.listenerBackupRaw = nil
	}
	return first
}

// restoreListenerBackupLocked restores or removes listener metadata using the
// captured backup. Does not clear backup ownership; caller clears only after
// the write is applied.
func (o *Owner) restoreListenerBackupLocked() error {
	if o == nil || o.listener == nil {
		return nil
	}
	if !o.listenerBackupSet {
		return nil
	}
	if !o.listenerBackupHad {
		return o.listener.RemoveDurable()
	}
	return o.listener.RestoreBytes(o.listenerBackupRaw)
}

func listenerMetadataApplied(err error) bool {
	return err == nil || errors.Is(err, ErrPersistDirSync)
}

func bindLoopbackListener(network, prefer string, sticky bool) (net.Listener, string, error) {
	if prefer != "" {
		// A restarted daemon takes back the socket its predecessor held open.
		ln, err := listenhandoff.Listen(network, prefer)
		if err == nil {
			return ln, ln.Addr().String(), nil
		}
		if sticky {
			return nil, "", fmt.Errorf("%w: required listen addr %s: %v", ErrListenerFailed, prefer, err)
		}
	}
	ln, err := net.Listen(network, "127.0.0.1:0")
	if err != nil {
		return nil, "", fmt.Errorf("%w: %v", ErrListenerFailed, err)
	}
	return ln, ln.Addr().String(), nil
}

// Close stops the loopback listener and HTTP server.
func (o *Owner) Close() error {
	if o == nil {
		return nil
	}
	err := o.closeLocked()
	// No Provider discovery or projection writes may outlive Close.
	o.providerTasks.Wait()
	return err
}

func (o *Owner) closeLocked() error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.closed {
		return nil
	}
	o.closed = true
	var first error
	if o.srv != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if err := o.srv.Shutdown(ctx); err != nil && !errors.Is(err, http.ErrServerClosed) {
			first = err
		}
	}
	if o.ln != nil {
		_ = o.ln.Close()
	}
	if o.router != nil {
		o.router.CloseWebSocketConnections()
	}
	if o.gateway != nil {
		_ = o.gateway.Close()
	}
	o.started = false
	o.closeNativeMonitors()
	if o.cancelBackground != nil {
		o.cancelBackground()
	}
	o.background.Wait()
	_ = o.usage.save()
	return first
}

// RouterHandler returns the loopback routing handler (nil when the owner is
// not started or has no router).
func (o *Owner) RouterHandler() http.Handler {
	if o == nil {
		return nil
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.router == nil {
		return nil
	}
	return o.router.Handler()
}

// ListenAddr returns the bound loopback host:port.
func (o *Owner) ListenAddr() string {
	if o == nil {
		return ""
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.addr
}

// Store returns the catalog owner (tests / advanced callers).
func (o *Owner) Store() *Store {
	if o == nil {
		return nil
	}
	return o.store
}

// ModelRequestsInFlight is the number of model requests passing through
// Mewla right now (the gateway and every Session route): a daemon restart
// would cut each one mid-reply.
func (o *Owner) ModelRequestsInFlight() int {
	if o == nil {
		return 0
	}
	o.mu.Lock()
	router := o.router
	o.mu.Unlock()
	return router.InFlight() + o.gateway.InFlight()
}

// Table returns the RouteTable (tests).
func (o *Owner) Table() *RouteTable {
	if o == nil {
		return nil
	}
	return o.table
}

// RoutesFile returns the durable route-state owner (tests/failpoints).
func (o *Owner) RoutesFile() *RouteStateFile {
	if o == nil {
		return nil
	}
	return o.routes
}

// Catalog returns the secret-free catalog snapshot.
func (o *Owner) Catalog() Catalog {
	if o == nil || o.store == nil {
		return Catalog{Defaults: map[string]string{}}
	}
	return o.store.Catalog()
}

// Views returns profiles with credential readiness.
func (o *Owner) Views() []ProfileView {
	if o == nil || o.store == nil {
		return nil
	}
	return o.store.Views()
}

// ProjectCatalog captures catalog + views under Owner.mu and one Store read lock
// so list/CRUD replies cannot mix revisions under concurrent mutation.
func (o *Owner) ProjectCatalog() CatalogProjection {
	if o == nil || o.store == nil {
		return CatalogProjection{Catalog: Catalog{Defaults: map[string]string{}}}
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	catalog, views := o.store.Projection()
	return CatalogProjection{Catalog: catalog, Views: views}
}

// GetProfile returns one profile.
func (o *Owner) GetProfile(id string) (Profile, error) {
	if o == nil || o.store == nil {
		return Profile{}, ErrNotFound
	}
	return o.store.Get(id)
}

// modelsForRoute resolves the connection a route is bound to and returns its
// synced model catalog (discovery cache). Serves the local GET /v1/models
// surface; never triggers live discovery and never reaches upstream.
func (o *Owner) modelsForRoute(profileID string) ([]ProviderModelEntry, error) {
	profile, err := o.GetProfile(profileID)
	if err != nil {
		return nil, err
	}
	return o.modelsForConnection(profile, false)
}

func (o *Owner) routeModelCatalog(profileID string) (RouteModelCatalog, error) {
	profile, err := o.GetProfile(profileID)
	if err != nil {
		return RouteModelCatalog{}, err
	}
	entries, err := o.modelsForConnection(profile, false)
	if err != nil {
		return RouteModelCatalog{}, err
	}
	// Only discovery-backed entries are authoritative for preflight. Fallback
	// rows keep the Models page useful while allowing local Agent model ids.
	reliable := false
	o.mu.Lock()
	if o.discovery != nil {
		if discovered, ok := o.discovery.get(profile.ID); ok {
			reliable = discovered.ExposurePolicySet || len(discovered.IDs) > 0 || len(discovered.LastGood) > 0
		}
	}
	o.mu.Unlock()
	catalog := RouteModelCatalog{Entries: entries, Reliable: reliable, Connection: strings.TrimSpace(profile.Name)}
	if isAccountConnection(profile) && executorFromClient(profile.Client) == ExecutorCodex && inferPresetID(profile) == ProviderPresetOpenRouter {
		catalog.VendorAlias = openRouterOpenAIPrefix
	}
	return catalog, nil
}

// routeRefreshMinAge bounds route-triggered rediscovery: a list fetched this
// recently (successfully or not) is not fetched again for a request naming an
// unknown model, so junk model names cannot turn into upstream traffic.
const routeRefreshMinAge = 30 * time.Second

// refreshRouteModelCatalog is the preflight's one live look at a connection's
// model list when the cache does not know the requested model. Concurrent
// requests for the same connection share one fetch; the upstream is not
// contacted when the list was fetched in the last routeRefreshMinAge. The
// error is non-nil only when a fetch was attempted and failed; the returned
// catalog is then last-known-good, exactly what preflight used before.
func (o *Owner) refreshRouteModelCatalog(profileID string) (RouteModelCatalog, error) {
	profile, err := o.GetProfile(profileID)
	if err != nil {
		return RouteModelCatalog{}, err
	}
	id := normalizeID(profile.ID)
	o.mu.Lock()
	cache := o.discovery
	if o.routeRefresh == nil {
		o.routeRefresh = map[string]*routeRefreshCall{}
	}
	if call, ok := o.routeRefresh[id]; ok {
		o.mu.Unlock()
		<-call.done
		catalog, cerr := o.routeModelCatalog(profileID)
		if cerr != nil {
			return RouteModelCatalog{}, cerr
		}
		return catalog, call.err
	}
	if cache != nil {
		if e, ok := cache.get(id); ok && !e.FetchedAt.IsZero() && o.routeRefreshNow().Sub(e.FetchedAt) < routeRefreshMinAge {
			o.mu.Unlock()
			catalog, cerr := o.routeModelCatalog(profileID)
			if cerr == nil && e.Err != "" {
				// The fetch that just failed is still the latest word.
				cerr = errors.New(e.Err)
			}
			return catalog, cerr
		}
	}
	call := &routeRefreshCall{done: make(chan struct{})}
	o.routeRefresh[id] = call
	o.mu.Unlock()

	_, call.err = o.DiscoverProviderModelsDetailed(id, true)
	o.mu.Lock()
	delete(o.routeRefresh, id)
	o.mu.Unlock()
	close(call.done)

	catalog, cerr := o.routeModelCatalog(profileID)
	if cerr != nil {
		return RouteModelCatalog{}, cerr
	}
	return catalog, call.err
}

type routeRefreshCall struct {
	done chan struct{}
	err  error
}

func (o *Owner) routeRefreshNow() time.Time {
	if o.discovery != nil && o.discovery.now != nil {
		return o.discovery.now()
	}
	return time.Now()
}

// UpsertProfile creates or updates a profile under CAS revision after full
// AuthorizeProfileContract admission. Serialized under Owner.mu against
// PrepareLaunch/ActivateSession profile resolution. Returns an atomic
// catalog+views projection from the same transaction.
func (o *Owner) UpsertProfile(profile Profile, expectedRevision int64, create bool) (CatalogProjection, error) {
	if o == nil || o.store == nil {
		return CatalogProjection{}, fmt.Errorf("%w: owner not started", ErrInvalid)
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if err := o.ensureProviderSwitchJournalClearedLocked(); err != nil {
		return CatalogProjection{}, fmt.Errorf("%w: resolve prior provider switch: %v", ErrInvalid, err)
	}
	profile = normalizeProfile(profile)
	if err := ValidateProfile(profile); err != nil {
		return CatalogProjection{}, err
	}
	if !isAccountConnection(profile) {
		if _, err := AuthorizeProfileContract(profile, ContractAuth{Verifier: o.verifier}); err != nil {
			return CatalogProjection{}, err
		}
	}
	var err error
	if create {
		_, err = o.store.Create(profile, expectedRevision)
	} else {
		_, err = o.store.Update(profile, expectedRevision)
	}
	if err != nil && !errors.Is(err, ErrPersistDirSync) {
		return CatalogProjection{}, err
	}
	catalog, views := o.store.Projection()
	return CatalogProjection{Catalog: catalog, Views: views}, err
}

// DeleteProfile removes a profile. Rejects defaults and in-use Session bindings.
// The in-use check and Store.Delete run under Owner.mu so PrepareLaunch /
// ActivateSession / Commit / Transfer / Release cannot bind a deleted Profile.
func (o *Owner) DeleteProfile(id string, expectedRevision int64) (CatalogProjection, error) {
	if o == nil || o.store == nil {
		return CatalogProjection{}, fmt.Errorf("%w: owner not started", ErrInvalid)
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if err := o.ensureProviderSwitchJournalClearedLocked(); err != nil {
		return CatalogProjection{}, fmt.Errorf("%w: resolve prior provider switch: %v", ErrInvalid, err)
	}
	if users := o.table.SessionsUsingProfile(id); len(users) > 0 {
		return CatalogProjection{}, fmt.Errorf("%w: profile %s is bound to %d session(s)", ErrProfileInUse, normalizeID(id), len(users))
	}
	_, err := o.store.Delete(id, expectedRevision)
	if err != nil && !errors.Is(err, ErrPersistDirSync) {
		return CatalogProjection{}, err
	}
	catalog, views := o.store.Projection()
	return CatalogProjection{Catalog: catalog, Views: views}, err
}

// SetDefault sets or clears the default profile for an executor under Owner.mu
// so PrepareLaunch cannot observe a torn catalog revision.
func (o *Owner) SetDefault(executorID, profileID string, expectedRevision int64) (CatalogProjection, error) {
	if o == nil || o.store == nil {
		return CatalogProjection{}, fmt.Errorf("%w: owner not started", ErrInvalid)
	}
	o.mu.Lock()
	if err := o.ensureProviderSwitchJournalClearedLocked(); err != nil {
		o.mu.Unlock()
		return CatalogProjection{}, fmt.Errorf("%w: resolve prior provider switch: %v", ErrInvalid, err)
	}
	_, err := o.store.SetDefault(executorID, profileID, expectedRevision)
	o.mu.Unlock()
	if err != nil && !errors.Is(err, ErrPersistDirSync) {
		return CatalogProjection{}, err
	}
	o.refreshGatewayUpstream(executorID)
	catalog, views := o.store.Projection()
	return CatalogProjection{Catalog: catalog, Views: views}, err
}

// reauthorizeCatalogProfiles fail-closes StartOwner when durable TOML profiles
// do not pass the configured verifier via AuthorizeProfileContract.
func reauthorizeCatalogProfiles(store *Store, verifier ProfileContractVerifier) error {
	if store == nil {
		return nil
	}
	for _, profile := range store.Catalog().Profiles {
		if isAccountConnection(profile) {
			// Account connections are authorized when compiled per client.
			if err := validateAccountConnection(profile); err != nil {
				return fmt.Errorf("%w: catalog connection %q: %v", ErrContractUnverified, profile.ID, err)
			}
			continue
		}
		if _, err := AuthorizeProfileContract(profile, ContractAuth{Verifier: verifier}); err != nil {
			return fmt.Errorf("%w: catalog profile %q: %v", ErrContractUnverified, profile.ID, err)
		}
	}
	return nil
}

// PersistResult mirrors auth.PersistenceResult / control PersistenceOutcome:
// Applied means the durable named file reflects the mutation; Durable means
// directory sync confirmed. Applied && !Durable is success-with-warning.
type PersistResult struct {
	Applied bool
	Durable bool
}

// WirePersistFields projects PersistResult onto control PersistenceOutcome fields.
func WirePersistFields(p PersistResult) (outcome string, durable *bool) {
	if !p.Applied {
		return "", nil
	}
	d := p.Durable
	return string(controlPersistenceApplied), &d
}

// PersistResultFromError maps Store/Route persist errors onto PersistResult.
// nil => applied+durable; ErrPersistDirSync => applied+!durable; else not-applied.
func PersistResultFromError(err error) PersistResult {
	switch {
	case err == nil:
		return PersistResult{Applied: true, Durable: true}
	case errors.Is(err, ErrPersistDirSync):
		return PersistResult{Applied: true, Durable: false}
	default:
		return PersistResult{Applied: false, Durable: false}
	}
}

// CombinePersistResults merges independent applied mutations. If either side is
// applied with uncertain durability, the result is applied+!durable.
func CombinePersistResults(a, b PersistResult) PersistResult {
	if !a.Applied {
		return a
	}
	if !b.Applied {
		return b
	}
	return PersistResult{Applied: true, Durable: a.Durable && b.Durable}
}

// combinePersistResults is the internal alias used by Owner.
func combinePersistResults(a, b PersistResult) PersistResult {
	return CombinePersistResults(a, b)
}

// Keep wire strings aligned with control.PersistenceApplied without importing
// control into this package (avoid cycles with cmd/mewla).
const controlPersistenceApplied = "applied"

// mutateAndPersistLocked runs mut under Owner.mu, then persists a clone of the
// new table. Pre-rename persist failures roll memory back (not applied).
// Rename-committed durability uncertainty keeps memory at `after` and returns
// Applied=true, Durable=false with ErrPersistDirSync.
func (o *Owner) mutateAndPersistLocked(mut func() error) (PersistResult, error) {
	if err := o.ensureProviderSwitchJournalClearedLocked(); err != nil {
		return PersistResult{}, fmt.Errorf("%w: resolve prior provider switch: %v", ErrInvalid, err)
	}
	before := o.table.Snapshot()
	if err := mut(); err != nil {
		o.table.ReplaceSnapshot(before)
		return PersistResult{}, err
	}
	after := o.table.Snapshot()
	if err := o.persistStatesLocked(after); err != nil {
		if errors.Is(err, ErrPersistDirSync) {
			return PersistResult{Applied: true, Durable: false}, err
		}
		o.table.ReplaceSnapshot(before)
		return PersistResult{Applied: false, Durable: false}, err
	}
	return PersistResult{Applied: true, Durable: true}, nil
}

func (o *Owner) persistStatesLocked(states []SessionRouteState) error {
	if o == nil || o.routes == nil {
		return nil
	}
	return o.routes.SaveStates(states)
}

// PrepareLaunch resolves profile override/default, binds a provisional route, and
// compiles a secret-free command/env plan. Raw/custom/unsupported commands bypass.
func (o *Owner) PrepareLaunch(executorID, profileID, baseCommand string) (SessionLaunchPlan, error) {
	return o.PrepareLaunchModel(executorID, profileID, "", baseCommand)
}

// PrepareLaunchModel is PrepareLaunch with an explicit Agent/Session model
// override (create_session's connection_id + model_id). An empty override
// inherits the Agent's local model configuration.
func (o *Owner) PrepareLaunchModel(executorID, profileID, modelOverride, baseCommand string) (SessionLaunchPlan, error) {
	if o == nil || !o.started {
		return SessionLaunchPlan{}, fmt.Errorf("%w: owner not started", ErrInvalid)
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if err := o.ensureProviderSwitchJournalClearedLocked(); err != nil {
		return SessionLaunchPlan{}, fmt.Errorf("%w: resolve prior provider switch: %v", ErrInvalid, err)
	}

	baseCommand = strings.TrimSpace(baseCommand)
	executorID = normalizeID(executorID)
	if executorID == "" {
		executorID = inferExecutorFromCommand(baseCommand)
	}
	if shouldBypassProfiles(executorID, profileID, baseCommand) {
		return SessionLaunchPlan{Bypass: true, Command: baseCommand}, nil
	}
	// Machine-level gateway takeover: new managed Codex launches use the
	// canonical stable gateway through the CLI's native config projection
	// instead of per-Session loopback injection. Provider routing no longer
	// depends on Session creation through Mewla or app-server control.
	if normalizeID(executorID) == ExecutorCodex && o.gatewayBypass != nil && o.gatewayBypass() {
		return SessionLaunchPlan{Bypass: true, Command: baseCommand}, nil
	}
	if !SupportsExecutor(executorID) {
		if strings.TrimSpace(profileID) != "" {
			return SessionLaunchPlan{}, fmt.Errorf("%w: %s", ErrUnsupportedExecutor, executorID)
		}
		return SessionLaunchPlan{Bypass: true, Command: baseCommand}, nil
	}

	profile, err := o.store.ResolveProfileWithModel(executorID, profileID, modelOverride)
	if err != nil {
		if errors.Is(err, ErrNotFound) && strings.TrimSpace(profileID) == "" {
			return SessionLaunchPlan{Bypass: true, Command: baseCommand}, nil
		}
		return SessionLaunchPlan{}, err
	}
	// Deterministic per-connection Codex model catalog for this route: known
	// metadata + discovery availability, written before compile so the launch
	// command can reference it. Fail closed when the catalog cannot be written.
	if normalizeID(profile.ExecutorID) == ExecutorCodex && normalizeID(profile.Protocol) != ProtocolOpenAINative {
		if err := o.writeCodexModelCatalogLocked(profile); err != nil {
			return SessionLaunchPlan{}, err
		}
	}
	// Live native control: managed Codex launches with a Mewla route run in
	// app-server live-control mode with a daemon-owned control socket. The
	// socket path is durable on the binding so SetThreadRuntime can reach the
	// native thread after daemon restarts.
	controlSocket := ""
	if normalizeID(profile.ExecutorID) == ExecutorCodex && normalizeID(profile.Protocol) == ProtocolOpenAIResponses && o.codexControlDir != "" {
		controlSocket = platform.SocketPath(filepath.Join(o.codexControlDir, "codex-ctl-"+uuid.NewString()+".sock"))
		if err := platform.EnsureSocketDir(controlSocket); err != nil {
			return SessionLaunchPlan{}, fmt.Errorf("codex control socket: %w", err)
		}
	}

	auth := ContractAuth{Verifier: o.verifier}
	provisional := "pending:" + uuid.NewString()
	var state SessionRouteState
	var launch ResolvedLaunch
	listenPersist := PersistResult{Applied: true, Durable: true}
	startedListener := false
	if routeProto, needsRoute := RouteProtocolForExecutor(profile.ExecutorID, profile.Protocol); needsRoute && routeProto != "" {
		wasListening := o.ln != nil && strings.TrimSpace(o.addr) != ""
		var listenErr error
		listenPersist, listenErr = o.ensureListenerLocked(false)
		if listenErr != nil && !errors.Is(listenErr, ErrPersistDirSync) {
			return SessionLaunchPlan{}, listenErr
		}
		startedListener = !wasListening && o.ln != nil
	}
	persist, err := o.mutateAndPersistLocked(func() error {
		bound, bindErr := o.table.BindLaunch(provisional, profile, o.store.Revision(), auth)
		if bindErr != nil {
			return bindErr
		}
		if controlSocket != "" {
			if err := o.table.SetCodexControlSocket(provisional, controlSocket); err != nil {
				return err
			}
			bound.Binding.CodexControlSocket = controlSocket
		}
		state = bound
		loopbackURL := ""
		if state.Binding.RouteProtocol != "" {
			var urlErr error
			switch normalizeID(profile.ExecutorID) {
			case ExecutorCodex:
				loopbackURL, urlErr = LoopbackCodexBaseURL(o.addr, state.Binding.RouteID)
			case ExecutorClaude:
				loopbackURL, urlErr = LoopbackClaudeRootURL(o.addr, state.Binding.RouteID)
			default:
				urlErr = fmt.Errorf("%w: %s", ErrUnsupportedExecutor, profile.ExecutorID)
			}
			if urlErr != nil {
				return urlErr
			}
		}
		compiled, compileErr := Compile(baseCommand, profile, CompileOptions{
			LoopbackRouteURL:      loopbackURL,
			CatalogRevision:       o.store.Revision(),
			CodexModelCatalogPath: o.CodexModelCatalogPath(profile.ID),
			Lookup:                o.lookup,
			Credentials:           o.creds,
			Verifier:              o.verifier,
			CodexControlSocket:    controlSocket,
			CodexDeveloperNote:    o.codexNote,
			CodexServerWait:       o.codexServerWait,
			ExplicitModelID:       normalizeSpace(modelOverride),
		})
		if compileErr != nil {
			return compileErr
		}
		launch = compiled
		return nil
	})
	if !persist.Applied {
		if startedListener {
			if releaseErr := o.releaseIdleListenerLocked(); releaseErr != nil {
				err = joinErrors(err, fmt.Errorf("listener cleanup: %w", releaseErr))
				if !listenerMetadataApplied(releaseErr) {
					err = joinErrors(err, ErrLaunchCleanupIncomplete)
				}
			}
		}
		return SessionLaunchPlan{}, err
	}
	persist = combinePersistResults(listenPersist, persist)
	if !persist.Durable && err == nil && !listenPersist.Durable {
		err = ErrPersistDirSync
	}
	wire := state.Binding.ToWire()
	return SessionLaunchPlan{
		Applied:            true,
		Command:            launch.Command,
		Env:                launch.Env,
		ProvisionalID:      provisional,
		State:              state,
		Wire:               wire,
		Launch:             launch,
		Persist:            persist,
		CodexControlSocket: launch.CodexControlSocket,
	}, err
}

// CodexControlSocket returns the durable app-server control socket for a
// Session (empty when the Session has no live native control surface).
func (o *Owner) CodexControlSocket(sessionID string) string {
	if o == nil || o.table == nil {
		return ""
	}
	state, ok := o.table.Get(strings.TrimSpace(sessionID))
	if !ok {
		return ""
	}
	return normalizeSpace(state.Binding.CodexControlSocket)
}

// SetNativeSettingsLookup replaces the authoritative native settings source
// (test seam; nil restores the monitor-backed implementation).
// SetNativeThreadSource makes native-settings monitors follow the thread each
// Session's agent announced instead of resolving one by folder.
func (o *Owner) SetNativeThreadSource(source func(sessionID string) string) {
	if o == nil {
		return
	}
	o.nativeMu.Lock()
	o.nativeThread = source
	o.nativeMu.Unlock()
}

func (o *Owner) SetNativeSettingsLookup(lookup func(routeID string) (codexctl.NativeSettings, bool)) {
	if o == nil {
		return
	}
	o.nativeMu.Lock()
	defer o.nativeMu.Unlock()
	o.nativeSettingsLookup = lookup
}

// nativeSettingsForRoute returns the authoritative applied native thread
// settings for a route, maintaining a per-route subscription monitor over the
// Session's app-server control socket. ok=false fails closed: no live-control
// socket, no monitor yet (thread not created / not attached), or a dead
// subscription — the caller must never converge on missing evidence.
func (o *Owner) nativeSettingsForRoute(routeID string) (codexctl.NativeSettings, bool) {
	if o == nil {
		return codexctl.NativeSettings{}, false
	}
	routeID = strings.TrimSpace(routeID)
	o.nativeMu.Lock()
	if o.nativeSettingsLookup != nil {
		lookup := o.nativeSettingsLookup
		o.nativeMu.Unlock()
		return lookup(routeID)
	}
	monitor := o.nativeMonitors[routeID]
	if monitor != nil && !monitor.Alive() {
		monitor.Close()
		delete(o.nativeMonitors, routeID)
		monitor = nil
	}
	if monitor == nil {
		if o.codexControlDir == "" {
			o.nativeMu.Unlock()
			return codexctl.NativeSettings{}, false
		}
		binding, ok := o.table.GetByRouteID(routeID)
		if !ok || normalizeSpace(binding.CodexControlSocket) == "" {
			o.nativeMu.Unlock()
			return codexctl.NativeSettings{}, false
		}
		dialCtx, dialCancel := context.WithTimeout(context.Background(), 6*time.Second)
		var thread func() string
		if source := o.nativeThread; source != nil {
			sessionID := binding.SessionID
			thread = func() string { return source(sessionID) }
		}
		opened, openErr := codexctl.OpenMonitorFor(dialCtx, binding.CodexControlSocket, codexctl.DialOptions{}, thread)
		dialCancel()
		if openErr != nil {
			o.nativeMu.Unlock()
			return codexctl.NativeSettings{}, false
		}
		o.nativeMonitors[routeID] = opened
		o.nativeMu.Unlock()
		// The monitor attaches asynchronously; the first caller must wait for
		// the authoritative snapshot (bounded) so the request is never decided
		// on missing evidence.
		readyCtx, readyCancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer readyCancel()
		return opened.WaitReady(readyCtx)
	}
	o.nativeMu.Unlock()
	return monitor.Settings()
}

// closeNativeMonitors terminates every subscription monitor. Safe to call
// from Close and per-session release paths; the registry stays consistent
// under o.nativeMu.
func (o *Owner) closeNativeMonitors() {
	if o == nil {
		return
	}
	o.nativeMu.Lock()
	monitors := o.nativeMonitors
	o.nativeMonitors = map[string]*codexctl.Monitor{}
	o.nativeMu.Unlock()
	for _, monitor := range monitors {
		monitor.Close()
	}
}

// CommitLaunch rebinds a provisional launch to the real Mewla Session id.
// When Persist.Applied is true the binding is live even if Durable is false.
// The returned WireSessionSnapshot is built under the same Owner.mu transaction.
func (o *Owner) CommitLaunch(provisionalID, sessionID string) (SessionRouteState, WireSessionSnapshot, PersistResult, error) {
	if o == nil || !o.started {
		return SessionRouteState{}, WireSessionSnapshot{}, PersistResult{}, fmt.Errorf("%w: owner not started", ErrInvalid)
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	persist, err := o.mutateAndPersistLocked(func() error {
		return o.table.RebindSession(provisionalID, sessionID)
	})
	if !persist.Applied {
		return SessionRouteState{}, WireSessionSnapshot{}, persist, err
	}
	state, ok := o.table.Get(sessionID)
	if !ok {
		return SessionRouteState{}, WireSessionSnapshot{}, persist, fmt.Errorf("%w: %s", ErrBindingNotFound, sessionID)
	}
	return state, wireSessionSnapshotFromState(state), persist, err
}

// AbortLaunch releases a provisional binding after create failure.
func (o *Owner) AbortLaunch(provisionalID string) (PersistResult, error) {
	if o == nil || provisionalID == "" {
		return PersistResult{Applied: true, Durable: true}, nil
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if !o.started {
		return PersistResult{Applied: true, Durable: true}, nil
	}
	persist, err := o.mutateAndPersistLocked(func() error {
		if err := o.table.Release(provisionalID); err != nil && !errors.Is(err, ErrBindingNotFound) {
			return err
		}
		return nil
	})
	if persist.Applied {
		if releaseErr := o.releaseIdleListenerLocked(); releaseErr != nil {
			cleanup := PersistResultFromError(releaseErr)
			if cleanup.Applied && !cleanup.Durable {
				persist = combinePersistResults(persist, cleanup)
			} else if !cleanup.Applied {
				persist = PersistResult{Applied: persist.Applied, Durable: false}
			} else {
				persist = combinePersistResults(persist, cleanup)
			}
			err = joinErrors(err, fmt.Errorf("listener cleanup: %w", releaseErr))
			if !listenerMetadataApplied(releaseErr) {
				err = joinErrors(err, ErrLaunchCleanupIncomplete)
			}
		}
	} else if err != nil {
		err = joinErrors(err, ErrLaunchCleanupIncomplete)
	}
	return persist, err
}

// ActivateSession atomically activates a profile on an existing routed Session.
// WireSessionSnapshot is projected from the mutated state under the same Owner.mu
// transaction; callers must not unlock then re-read for the mutation reply.
func (o *Owner) ActivateSession(sessionID, profileID string, expectedGeneration int64) (SessionRouteState, WireSessionSnapshot, PersistResult, error) {
	if o == nil || !o.started {
		return SessionRouteState{}, WireSessionSnapshot{}, PersistResult{}, fmt.Errorf("%w: owner not started", ErrInvalid)
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if err := o.ensureProviderSwitchJournalClearedLocked(); err != nil {
		return SessionRouteState{}, WireSessionSnapshot{}, PersistResult{}, fmt.Errorf("%w: resolve prior provider switch: %v", ErrInvalid, err)
	}
	current, ok := o.table.Get(sessionID)
	if !ok {
		return SessionRouteState{}, WireSessionSnapshot{}, PersistResult{}, fmt.Errorf("%w: %s", ErrBindingNotFound, sessionID)
	}
	if !bindingHotSwitchable(current.Binding) && normalizeID(current.Binding.ExecutorID) == ExecutorClaude {
		return SessionRouteState{}, WireSessionSnapshot{}, PersistResult{}, fmt.Errorf("%w: Claude session %s has no native live control", ErrBindingNotRouted, sessionID)
	}
	profile, err := o.store.ResolveProfile(current.Binding.ExecutorID, profileID)
	if err != nil {
		return SessionRouteState{}, WireSessionSnapshot{}, PersistResult{}, err
	}
	return o.activateCompiledProfileLocked(sessionID, profile, expectedGeneration)
}

func (o *Owner) activateCompiledProfileLocked(sessionID string, profile Profile, expectedGeneration int64) (SessionRouteState, WireSessionSnapshot, PersistResult, error) {
	var state SessionRouteState
	persist, err := o.mutateAndPersistLocked(func() error {
		next, actErr := o.table.Activate(sessionID, profile, o.store.Revision(), expectedGeneration, ContractAuth{Verifier: o.verifier})
		if actErr != nil {
			return actErr
		}
		state = next
		return nil
	})
	if !persist.Applied {
		return SessionRouteState{}, WireSessionSnapshot{}, persist, err
	}
	return state, wireSessionSnapshotFromState(state), persist, err
}

// SessionSnapshot returns the App-safe launched/current binding view.
func (o *Owner) SessionSnapshot(sessionID string) (WireSessionSnapshot, bool) {
	if o == nil {
		return WireSessionSnapshot{}, false
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	state, ok := o.table.Get(sessionID)
	if !ok {
		return WireSessionSnapshot{}, false
	}
	return wireSessionSnapshotFromState(state), true
}

// SessionRouteCapabilities is the secret-free authorization fact for App
// Model Profile presentation and active-Session actions. Derived only from the
// route table — never from agent command/name heuristics. Does not expose
// gateway URL, credential env/value, route id, or history.
type SessionRouteCapabilities struct {
	Managed      bool // Session has a managed Model Profile binding
	ActiveSwitch bool // current binding admits ActivateSession (hot switch)
}

// SessionRouteCapabilities reports whether sessionID currently has a managed
// Model Profile binding and whether that binding supports active switching.
// Provisional pending:* IDs are never App-visible managed Sessions.
func (o *Owner) SessionRouteCapabilities(sessionID string) SessionRouteCapabilities {
	if o == nil || o.table == nil {
		return SessionRouteCapabilities{}
	}
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" || isProvisionalSessionID(sessionID) {
		return SessionRouteCapabilities{}
	}
	state, ok := o.table.Get(sessionID)
	if !ok {
		return SessionRouteCapabilities{}
	}
	activeSwitch := strings.TrimSpace(state.Binding.RouteID) != "" &&
		normalizeID(state.Binding.RouteProtocol) != "" &&
		ProfileHotSwitchable(state.Binding.Protocol) &&
		bindingHotSwitchable(state.Binding)
	return SessionRouteCapabilities{Managed: true, ActiveSwitch: activeSwitch}
}

func wireSessionSnapshotFromState(state SessionRouteState) WireSessionSnapshot {
	launched := state.Launched.ToWire()
	current := state.Binding.ToWire()
	return WireSessionSnapshot{
		Launched: &launched,
		Current:  &current,
		Ready:    current.CredentialReady,
	}
}

// TransferSession remaps route ownership when a Mewla Session id changes.
func (o *Owner) TransferSession(fromID, toID string) (PersistResult, error) {
	if o == nil || !o.started {
		return PersistResult{}, fmt.Errorf("%w: owner not started", ErrInvalid)
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.mutateAndPersistLocked(func() error {
		return o.table.RebindSession(fromID, toID)
	})
}

// ResumeLaunch recompiles a secret-free command/env from the immutable
// RouteBinding snapshot only — never from a later-edited catalog profile.
func (o *Owner) ResumeLaunch(sessionID, baseCommand string) (command string, env map[string]string, found bool, err error) {
	if o == nil || !o.started {
		return "", nil, false, fmt.Errorf("%w: owner not started", ErrInvalid)
	}
	state, ok := o.table.Get(sessionID)
	if !ok {
		return "", nil, false, nil
	}
	profile := profileFromBinding(state.Binding)
	if err := ValidateProfile(profile); err != nil {
		return "", nil, false, fmt.Errorf("%w: binding insufficient for resume: %v", ErrInvalid, err)
	}
	baseCommand = strings.TrimSpace(baseCommand)
	if baseCommand == "" {
		baseCommand = state.Binding.ExecutorID
	}
	o.mu.Lock()
	if state.Binding.RouteID != "" && strings.TrimSpace(o.addr) == "" {
		if _, listenErr := o.ensureListenerLocked(true); listenErr != nil && !errors.Is(listenErr, ErrPersistDirSync) {
			o.mu.Unlock()
			return "", nil, false, listenErr
		}
	}
	addr := o.addr
	o.mu.Unlock()
	loopbackURL := ""
	if state.Binding.RouteID != "" {
		switch normalizeID(state.Binding.ExecutorID) {
		case ExecutorCodex:
			loopbackURL, err = LoopbackCodexBaseURL(addr, state.Binding.RouteID)
		case ExecutorClaude:
			loopbackURL, err = LoopbackClaudeRootURL(addr, state.Binding.RouteID)
		default:
			return "", nil, false, fmt.Errorf("%w: %s", ErrUnsupportedExecutor, state.Binding.ExecutorID)
		}
		if err != nil {
			return "", nil, false, err
		}
	}
	codexProvider := state.Binding.CodexProvider
	if codexProvider == "" && normalizeID(state.Binding.ExecutorID) == ExecutorCodex {
		codexProvider = CodexProviderOpenAI // bound before the provider was recorded: its thread is on "openai"
	}
	launch, err := Compile(baseCommand, profile, CompileOptions{
		CodexProvider:           codexProvider,
		LoopbackRouteURL:        loopbackURL,
		CatalogRevision:         state.Binding.CatalogRevision,
		Lookup:                  o.lookup,
		Credentials:             o.creds,
		VerifiedProfileContract: contractFromBinding(state.Binding),
	})
	if err != nil {
		return "", nil, false, err
	}
	return launch.Command, launch.Env, true, nil
}

// ResumeEnv returns secret-free loopback env for an existing binding.
func (o *Owner) ResumeEnv(sessionID string) (map[string]string, bool, error) {
	_, env, found, err := o.ResumeLaunch(sessionID, "")
	return env, found, err
}

// ReleaseSession drops route ownership on Session teardown.
func (o *Owner) ReleaseSession(sessionID string) (PersistResult, error) {
	if o == nil || !o.started {
		return PersistResult{Applied: true, Durable: true}, nil
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	routeID := ""
	persist := PersistResult{Applied: true, Durable: true}
	var err error
	if state, ok := o.table.Get(strings.TrimSpace(sessionID)); ok {
		routeID = state.Binding.RouteID
		persist, err = o.mutateAndPersistLocked(func() error {
			if err := o.table.Release(sessionID); err != nil && !errors.Is(err, ErrBindingNotFound) {
				return err
			}
			return nil
		})
	}
	// A Session with no binding has nothing to release: the table and the
	// durable route file already agree, so there is nothing to rewrite or fsync.
	if persist.Applied && routeID != "" {
		o.nativeMu.Lock()
		if monitor := o.nativeMonitors[routeID]; monitor != nil {
			delete(o.nativeMonitors, routeID)
			monitor.Close()
		}
		o.nativeMu.Unlock()
	}
	if persist.Applied {
		if releaseErr := o.releaseIdleListenerLocked(); releaseErr != nil {
			cleanup := PersistResultFromError(releaseErr)
			persist = PersistResult{Applied: true, Durable: persist.Durable && cleanup.Durable}
			if !cleanup.Applied {
				persist.Durable = false
			}
			err = joinErrors(err, fmt.Errorf("listener cleanup: %w", releaseErr))
			if !listenerMetadataApplied(releaseErr) {
				err = joinErrors(err, ErrLaunchCleanupIncomplete)
			}
		}
	}
	return persist, err
}

// SessionTeardownResult is the coherent kill+release outcome for a Session.
type SessionTeardownResult struct {
	Persist PersistResult
	Err     error
}

// TeardownSession kills a Session then releases its Model Profile route only
// when KillSession returns nil (window gone and any delegated resource cleanup
// completed). A non-nil kill error — including resource-release failure after a
// successful window kill, or ambiguous probe failures — preserves the route and
// is surfaced. probe is consulted only to annotate kill failures; it never
// authorizes release. Applied but non-durable release/listener cleanup is
// surfaced (not silent success).
func TeardownSession(
	sessionID string,
	kill func(string) error,
	probe func(string) (SessionLiveness, error),
	release func(string) (PersistResult, error),
) SessionTeardownResult {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return SessionTeardownResult{Persist: PersistResult{Applied: true, Durable: true}}
	}
	var killErr error
	if kill != nil {
		killErr = kill(sessionID)
	}
	if killErr != nil {
		err := killErr
		if probe != nil {
			live, probeErr := probe(sessionID)
			switch {
			case probeErr != nil:
				err = joinErrors(err, ErrSessionLivenessUnknown)
				err = joinErrors(err, probeErr)
			case live == SessionLivenessUnknown:
				err = joinErrors(err, ErrSessionLivenessUnknown)
			case live == SessionLivenessPresent:
				err = joinErrors(err, fmt.Errorf("Session %s: %w; its model route is kept", sessionID, ErrSessionStillLive))
				// Absent: still do not release — kill/resource cleanup incomplete.
			}
		}
		return SessionTeardownResult{
			Persist: PersistResult{Applied: false, Durable: false},
			Err:     err,
		}
	}
	if release == nil {
		return SessionTeardownResult{Persist: PersistResult{Applied: true, Durable: true}}
	}
	persist, releaseErr := release(sessionID)
	var err error
	if releaseErr != nil {
		err = joinErrors(err, releaseErr)
	}
	if !persist.Applied {
		err = joinErrors(err, fmt.Errorf("%w: release session %s", ErrLaunchCleanupIncomplete, sessionID))
		return SessionTeardownResult{Persist: persist, Err: err}
	}
	if !persist.Durable {
		err = joinErrors(err, ErrPersistDirSync)
	}
	if err != nil {
		return SessionTeardownResult{Persist: persist, Err: err}
	}
	return SessionTeardownResult{Persist: persist}
}

// TeardownSession releases via Owner.ReleaseSession after the kill rule.
func (o *Owner) TeardownSession(sessionID string, kill func(string) error, probe func(string) (SessionLiveness, error)) SessionTeardownResult {
	if o == nil {
		return TeardownSession(sessionID, kill, probe, nil)
	}
	return TeardownSession(sessionID, kill, probe, o.ReleaseSession)
}

func joinErrors(base, extra error) error {
	return errors.Join(base, extra)
}

// LaunchCleanupResult is the typed compensation outcome after a failed
// watcher create or not-applied CommitLaunch.
type LaunchCleanupResult struct {
	Persist PersistResult
	Err     error
}

// LaunchRouteOwner is the Abort/Release surface used by failed-launch compensation.
// *Owner implements it; callers may pass any route lifecycle that owns those ops.
type LaunchRouteOwner interface {
	AbortLaunch(provisionalID string) (PersistResult, error)
	ReleaseSession(sessionID string) (PersistResult, error)
}

// CleanupFailedLaunch compensates a failed create/commit/attach path.
// It kills the Session (or requires KillSession to report idempotent missing)
// before AbortLaunch/ReleaseSession. A non-missing kill error, delegated
// resource cleanup failure, or ambiguous liveness probe preserves the exact
// provisional and/or committed route and surfaces retryable cleanup state.
func CleanupFailedLaunch(
	owner LaunchRouteOwner,
	provisionalID, workerID string,
	kill func(string) error,
	probe func(string) (SessionLiveness, error),
) LaunchCleanupResult {
	persist := PersistResult{Applied: true, Durable: true}
	var err error
	provisionalID = strings.TrimSpace(provisionalID)
	workerID = strings.TrimSpace(workerID)

	if workerID != "" && kill != nil {
		if killErr := kill(workerID); killErr != nil {
			err = joinErrors(killErr, fmt.Errorf("%w: kill session %s", ErrLaunchCleanupIncomplete, workerID))
			if probe != nil {
				live, probeErr := probe(workerID)
				switch {
				case probeErr != nil:
					err = joinErrors(err, ErrSessionLivenessUnknown)
					err = joinErrors(err, probeErr)
				case live == SessionLivenessUnknown:
					err = joinErrors(err, ErrSessionLivenessUnknown)
				case live == SessionLivenessPresent:
					err = joinErrors(err, fmt.Errorf("Session %s: %w; its model route is kept", workerID, ErrSessionStillLive))
				}
			}
			return LaunchCleanupResult{
				Persist: PersistResult{Applied: false, Durable: false},
				Err:     err,
			}
		}
	}

	if owner == nil {
		return LaunchCleanupResult{Persist: persist, Err: err}
	}
	if provisionalID != "" {
		abortPersist, abortErr := owner.AbortLaunch(provisionalID)
		if abortErr != nil {
			err = joinErrors(err, abortErr)
		}
		if !abortPersist.Applied {
			persist = PersistResult{Applied: false, Durable: false}
			// AbortLaunch already joins ErrLaunchCleanupIncomplete when it
			// returns a non-nil error; only add it when Applied=false with nil err.
			if abortErr == nil && !errors.Is(err, ErrLaunchCleanupIncomplete) {
				err = joinErrors(err, fmt.Errorf("%w: abort provisional %s", ErrLaunchCleanupIncomplete, provisionalID))
			}
		} else {
			persist = combinePersistResults(persist, abortPersist)
		}
	}
	if workerID != "" {
		releasePersist, releaseErr := owner.ReleaseSession(workerID)
		if releaseErr != nil {
			err = joinErrors(err, releaseErr)
		}
		if !releasePersist.Applied {
			persist = PersistResult{Applied: false, Durable: false}
			if releaseErr == nil && !errors.Is(err, ErrLaunchCleanupIncomplete) {
				err = joinErrors(err, fmt.Errorf("%w: release session %s", ErrLaunchCleanupIncomplete, workerID))
			}
		} else {
			persist = combinePersistResults(persist, releasePersist)
		}
	}
	return LaunchCleanupResult{Persist: persist, Err: err}
}

// ControlErrorCode maps typed package errors to stable wire codes.
func ControlErrorCode(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, ErrNotFound):
		return CodeProfileNotFound
	case errors.Is(err, ErrConflict):
		return CodeProfileConflict
	case errors.Is(err, ErrProfileInUse):
		return CodeProfileInUse
	case errors.Is(err, ErrDuplicateID):
		return CodeProfileConflict
	case errors.Is(err, ErrInvalid):
		return CodeProfileInvalid
	case errors.Is(err, ErrUnsupportedExecutor), errors.Is(err, ErrUnsupportedProtocol):
		return CodeProfileUnsupported
	case errors.Is(err, ErrCredentialNotReady):
		return CodeCredentialNotReady
	case errors.Is(err, ErrCredentialStoreUnavailable):
		return CodeCredentialStoreUnavailable
	case errors.Is(err, ErrCredentialStoreFailed):
		return CodeCredentialStoreFailed
	case errors.Is(err, ErrBindingNotFound):
		return CodeBindingNotFound
	case errors.Is(err, ErrBindingConflict):
		return CodeBindingConflict
	case errors.Is(err, ErrBindingBusy):
		return CodeBindingBusy
	case errors.Is(err, ErrBindingNotRouted):
		return CodeBindingNotRouted
	case errors.Is(err, ErrBindingProtocolChange),
		errors.Is(err, ErrBindingContractChange),
		errors.Is(err, ErrBindingHistoryDomain),
		errors.Is(err, ErrBindingHistoryState),
		errors.Is(err, ErrBindingExecutorMismatch),
		errors.Is(err, ErrEnvelopeIncompatible):
		return CodeBindingIncompatible
	case errors.Is(err, ErrContractUnverified):
		return CodeContractUnverified
	case errors.Is(err, ErrModelUnsupported):
		return CodeModelUnsupported
	case errors.Is(err, ErrReasoningEffortUnsupported):
		return CodeReasoningEffortUnsupported
	case errors.Is(err, ErrDiscoveryCacheInvalid):
		return CodeDiscoveryCacheInvalid
	case errors.Is(err, ErrRouteSnapshotInvalid):
		return CodeRouteSnapshotInvalid
	case errors.Is(err, ErrListenerFailed), errors.Is(err, ErrLaunchCleanupIncomplete):
		return CodeRouteListenerFailed
	case errors.Is(err, ErrSessionStillLive), errors.Is(err, ErrSessionLivenessUnknown):
		return "close_failed"
	case errors.Is(err, ErrPersistDirSync):
		return CodeRouteSnapshotInvalid
	case errors.Is(err, ErrConnectionTestFailed):
		return CodeConnectionTestFailed
	default:
		return CodeProfilesUnavailable
	}
}

func shouldBypassProfiles(executorID, profileID, baseCommand string) bool {
	if strings.TrimSpace(profileID) != "" {
		return false
	}
	cmd := strings.TrimSpace(baseCommand)
	if cmd == "" {
		return true
	}
	if looksLikeRawOrCustomCommand(cmd) {
		return true
	}
	// A separate sign-in (its own CLAUDE_CONFIG_DIR or CODEX_HOME) keeps its own
	// account: the machine-level Model Provider route would replace that login
	// with a placeholder key. An explicit profile choice above still applies.
	if strings.Contains(cmd, "CLAUDE_CONFIG_DIR=") || strings.Contains(cmd, "CODEX_HOME=") {
		return true
	}
	if executorID == "" || !SupportsExecutor(executorID) {
		return true
	}
	return false
}

func looksLikeRawOrCustomCommand(command string) bool {
	lower := strings.ToLower(strings.TrimSpace(command))
	if strings.ContainsAny(lower, ";|&") || strings.Contains(lower, "&&") || strings.Contains(lower, "||") {
		return true
	}
	fields := strings.Fields(lower)
	if len(fields) == 0 {
		return true
	}
	bin := fields[0]
	if i := strings.LastIndex(bin, "/"); i >= 0 {
		bin = bin[i+1:]
	}
	switch bin {
	case ExecutorCodex, ExecutorClaude:
		return false
	case "env":
		for _, f := range fields[1:] {
			if !strings.Contains(f, "=") {
				name := f
				if j := strings.LastIndex(name, "/"); j >= 0 {
					name = name[j+1:]
				}
				return name != ExecutorCodex && name != ExecutorClaude
			}
		}
		return true
	default:
		return true
	}
}

func inferExecutorFromCommand(command string) string {
	fields := strings.Fields(strings.TrimSpace(command))
	for _, f := range fields {
		if strings.Contains(f, "=") {
			continue
		}
		name := f
		if i := strings.LastIndex(name, "/"); i >= 0 {
			name = name[i+1:]
		}
		switch normalizeID(name) {
		case ExecutorCodex:
			return ExecutorCodex
		case ExecutorClaude:
			return ExecutorClaude
		default:
			if normalizeID(name) == "env" {
				continue
			}
			return ""
		}
	}
	return ""
}

func contractFromBinding(b RouteBinding) VerifiedProfileContract {
	upstreamModel := b.UpstreamModel
	if b.RequestModelRouting {
		// The route has no fixed upstream identity; re-verification uses the
		// admitted client contract as the placeholder identity only.
		upstreamModel = b.ClientModel
	}
	return VerifiedProfileContract{
		Provenance:       b.ClientModelProvenance,
		ClientModelID:    b.ClientModel,
		UpstreamModelID:  upstreamModel,
		ExecutorID:       b.ExecutorID,
		Protocol:         b.Protocol,
		RouteProtocol:    b.RouteProtocol,
		ProviderID:       b.ProviderID,
		ClientEnvelope:   b.ClientEnvelope,
		UpstreamEnvelope: b.UpstreamEnvelope,
		HistoryDomain:    b.HistoryDomain,
	}
}
