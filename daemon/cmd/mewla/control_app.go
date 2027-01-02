package main

import (
	"context"
	"errors"
	"fmt"
	"github.com/daoleno/mewla/daemon/genui"
	"log/slog"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/daoleno/mewla/daemon/actor"
	"github.com/daoleno/mewla/daemon/agentuse"
	"github.com/daoleno/mewla/daemon/applog"
	"github.com/daoleno/mewla/daemon/auth"
	"github.com/daoleno/mewla/daemon/brain"
	"github.com/daoleno/mewla/daemon/browser"
	"github.com/daoleno/mewla/daemon/calendar"
	"github.com/daoleno/mewla/daemon/classifier"
	"github.com/daoleno/mewla/daemon/computers"
	"github.com/daoleno/mewla/daemon/connections"
	"github.com/daoleno/mewla/daemon/control"
	"github.com/daoleno/mewla/daemon/doctor"
	"github.com/daoleno/mewla/daemon/enrollment"
	"github.com/daoleno/mewla/daemon/gc"
	"github.com/daoleno/mewla/daemon/hostdeps"
	"github.com/daoleno/mewla/daemon/lifecycle"
	"github.com/daoleno/mewla/daemon/modelprofiles"
	"github.com/daoleno/mewla/daemon/outsideagents"
	"github.com/daoleno/mewla/daemon/phone"
	"github.com/daoleno/mewla/daemon/screen"
	"github.com/daoleno/mewla/daemon/stills"
	"github.com/daoleno/mewla/daemon/trigger"
	"github.com/daoleno/mewla/daemon/vdisplay"
	"github.com/daoleno/mewla/daemon/watch"
	"github.com/daoleno/mewla/daemon/watcher"
	"github.com/daoleno/mewla/daemon/whatsnew"
	"github.com/daoleno/mewla/daemon/work"
	"github.com/google/uuid"
)

type controlWatcher interface {
	Workers() []*classifier.Worker
	GetWorker(id string) *classifier.Worker
	HasSession(target string) bool
	// SessionIdleAtPrompt: nothing runs in the Session (watcher/session_idle.go).
	SessionIdleAtPrompt(sessionID string) bool
	ScreenAtEmptyPrompt(sessionID string) (bool, error)
	ProbeSession(target string) (watcher.SessionPresence, error)
	ResolveDelegatedAbsence(target string) (bool, error)
	CreateSession(preferredTarget string, opts watcher.CreateSessionOptions) (string, error)
	UpdateWorkerProgress(id string, progress classifier.WorkerProgress) (*classifier.Worker, error)
	ReportWorkerProgress(id string, progress classifier.WorkerProgress) (*classifier.Worker, string, error)
	RebindDelegatedTurnProjection(id string) (*classifier.Worker, error)
	SendInput(sessionID, text string) error
	SendInputWithReceiptResult(sessionID, text, receipt string) (watcher.InputResult, error)
	SendInputWithReceiptWhenReadyResult(sessionID, command, payload string, receiptFor watcher.InputReceiptForGeneration) (watcher.InputResult, watcher.OwnedGeneration, error)
	InputReceiptResult(sessionID, receipt string) (watcher.InputResult, bool, error)
	SendInputWhenReady(sessionID, command, text string) error
	SubmitDelegatedInput(sessionID, payload, turnID string, acceptedAt time.Time) (watcher.InputResult, error)
	SubmitDelegatedInputWhenReady(sessionID, command, payload, workID, turnID string, acceptedAt time.Time) (watcher.InputResult, error)
	SubmitDelegatedInputWhenReadyBudgeted(sessionID, command, payload, workID, turnID string, acceptedAt time.Time, budget time.Duration) (watcher.InputResult, error)
	SubmitDelegatedWorkInput(sessionID, payload, workID, turnID, purpose, purposeID string, acceptedAt time.Time) (watcher.InputResult, error)
	SubmitBrainHostInput(sessionID, payload, claimToken, workID, providerTurnID string, acceptedAt time.Time) (watcher.InputResult, error)
	KillSession(sessionID string) error
	KillCompletedSession(sessionID, turnID string) error
	CapturePaneContent(sessionID string) (string, error)
	ProbeProviderEvidence(sessionID string) (watcher.ProviderActivityObservation, bool, error)
	ProbeProviderTranscript(sessionID string) (watcher.ProviderActivityObservation, bool)
	ResolveOwnedGeneration(sessionID string) (watcher.OwnedGeneration, error)
	ResolveBrainHostGeneration(sessionID string) (watcher.OwnedGeneration, error)
	ResolveDelegatedControl(sessionID string) (watcher.OwnedGeneration, error)
}

type controlApp struct {
	// cardsEveryTurn says whether a Worker's launch tells its agent of UI
	// cards on every turn (everyTurnTellerFor); nil: none does.
	cardsEveryTurn func(executorID, command string) bool
	// executorOffers fills in the models and reasoning levels each executor's
	// installed agent takes; nil leaves them out.
	executorOffers func([]control.Executor)
	// settleModels makes a model pick held during a Worker's turn before
	// Brain's next message to it is sent.
	settleModels    func(workerID string)
	macLAN          *macLANControl
	agentEvents     *agentEventService
	browsers        *browser.Manager
	connections     *connections.Manager
	computers       *computers.Manager
	outsideAgents   *outsideagents.Manager
	resourceSampler *watcher.ResourceSampler
	auth            *auth.Manager
	enrollments     *enrollment.Manager
	// deviceAdded tells every app a device was paired (server.DeviceAdded).
	deviceAdded func(*auth.TrustedDevice, auth.PairedFrom)
	watcher     controlWatcher
	execs       *work.ExecutorConfig
	brainStore  *brain.Store
	// spawned hands a sub-Worker's result to the Worker that started it.
	spawned           *spawnerResults
	brainService      *brain.Service
	calendarStore     *calendar.Store
	calendarScheduler *calendar.Scheduler
	triggers          *trigger.Engine
	screen            *screen.Service
	quickScreen       *quickScreen // Screen in Quick Chat on a Mac; nil elsewhere
	displays          *vdisplay.Service
	stills            *stills.Book         // the small pictures of agents' screens a chat shows
	agentWindows      *screen.AgentWindows // a Mac's agents' browser windows on the agent display; nil elsewhere
	feed              *personsFeed         // the person's daily cards; nil when it did not start
	comics            *comicMaker          // comics of moments in Chat; nil when they did not start
	phone             *phone.Agent
	iphone            *phone.Agent
	agentUse          *agentuse.Service
	// toolWindows, in tests, stands for agentUse's bridge to the Workers' browser windows.
	toolWindows toolWindows
	restartKeep
	whatsNew         *whatsnew.Store
	profiles         *modelprofiles.Owner
	threadRuntimeSet func(string, modelprofiles.ThreadRuntimeChoice) (modelprofiles.WireSessionSnapshot, modelprofiles.PersistResult, error)
	stateDir         string
	watch            *watch.Collector
	// addr is the address the daemon serves HTTP on (daemon_status).
	addr      string
	restarter *inPlaceRestarter
}

const delegatedInitialReadinessBudget = 45 * time.Second

func (a *controlApp) HandleControlRequest(req control.Request) control.Response {
	req, refusedID := a.expandWorkerID(req)
	if refusedID != nil {
		return *refusedID
	}
	if refused := refuseManagedCaller(req); refused != nil {
		return *refused
	}
	if by := a.callerActor(req); req.Force && !by.IsZero() {
		// A Session took over a Session that is not its own: kept in the daemon log with who.
		logger.Info("a Session used -force", slog.String("session", by.Session), slog.String("name", by.Name), slog.String("request", strings.TrimSpace(req.Type)), slog.String("worker", strings.TrimSpace(req.WorkerID)))
	}
	switch strings.TrimSpace(req.Type) {
	case "mac_lan":
		return a.macLAN.set(req.Operation)
	case "browser":
		return a.handleBrowserControl(req)
	case "connections":
		if req.ConnectionRequest == nil {
			return control.ErrorResponse("invalid_request", "Plugin request is required")
		}
		q := *req.ConnectionRequest
		if session := callerSession(req); session != "" && a.brainService != nil {
			q.Brain = session == a.brainService.CurrentHostSessionID()
		}
		result, err := a.connections.Handle(context.Background(), q)
		if err != nil {
			return control.ErrorResponse("plugin_request_failed", err.Error())
		}
		return control.Response{OK: true, Connections: &result}
	case "comic":
		return a.handleComic(req)
	case "feed":
		return a.handleFeed(req)
	case "computer":
		return a.handleComputerControl(req)
	case "display":
		return a.handleDisplayControl(req)
	case "screen_list":
		// What Screen lists now, for Brain and Workers to say "it's on Screen" only when it is.
		var list []vdisplay.Info
		if a.agentWindows != nil {
			list = a.agentWindows.List()
		} else if a.displays != nil {
			list = a.displays.List()
		}
		if list == nil {
			list = []vdisplay.Info{}
		}
		return control.Response{OK: true, ScreenList: list}
	case "phone":
		return a.handlePhoneControl(req)
	case "iphone":
		return a.handleIPhoneControl(req)
	case "executor_check":
		// The agents as the daemon sees them: its own PATH and environment,
		// which are what Brain's host launches with, not the terminal's.
		return control.Response{OK: true, Context: doctor.CheckExecutors(doctor.Options{LookPath: hostdeps.LookPath})}
	case "agent_use":
		if a.agentUse == nil {
			return control.ErrorResponse("agent_use_unavailable", "Agent use is not running")
		}
		if fix, ok := strings.CutPrefix(req.Name, "fix"); ok {
			fix = strings.TrimPrefix(fix, ":")
			if fix == "" {
				fix = a.agentUse.Refresh().Browser.Fix
			}
			if fix != "" {
				status, err := agentUseFix(a.agentUse, fix)
				if err != nil {
					return control.ErrorResponse("agent_use_fix", err.Error())
				}
				return control.Response{OK: true, AgentUse: &status}
			}
		}
		status := a.agentUse.Refresh()
		return control.Response{OK: true, AgentUse: &status}
	case "computers":
		if req.ComputersRequest == nil {
			return control.ErrorResponse("invalid_request", "Computers request is required")
		}
		if a.computers == nil {
			return control.ErrorResponse("computers_unavailable", "Computers are not running")
		}
		asked := *req.ComputersRequest
		asked.By = a.callerActor(req)
		asked.Asker = "this computer's shell"
		if caller := strings.TrimSpace(req.CallerSession); caller != "" {
			asked.Asker = "Session " + caller
		}
		ctx := context.Background()
		switch asked.Action {
		case "run", "read", "ls":
			// Of no use to anyone once the command that asked is gone.
			if req.Gone != nil {
				ctx = req.Gone
			}
		}
		result, err := a.computers.Handle(ctx, asked)
		if err != nil {
			return control.ErrorResponse("computers_failed", err.Error())
		}
		return control.Response{OK: true, Computers: &result}
	case "agents":
		if req.AgentsRequest == nil {
			return control.ErrorResponse("invalid_request", "Agents request is required")
		}
		if a.outsideAgents == nil {
			return control.ErrorResponse("agents_unavailable", "Outside agents are not running")
		}
		asked := *req.AgentsRequest
		asked.By = a.callerActor(req)
		result, err := a.outsideAgents.Handle(asked)
		if err != nil {
			return control.ErrorResponse("agents_failed", err.Error())
		}
		return control.Response{OK: true, Agents: &result}
	case "watch":
		if req.WatchRequest == nil {
			return control.ErrorResponse("invalid_request", "Watch request is required")
		}
		if a.watch == nil {
			return control.ErrorResponse("watch_unavailable", "Watch is not running")
		}
		result, err := a.watch.Handle(context.Background(), *req.WatchRequest)
		if err != nil {
			return control.ErrorResponse("watch_request_failed", err.Error())
		}
		return control.Response{OK: true, Watch: &result}
	case "daemon_status":
		executable, err := os.Executable()
		if err != nil {
			return control.ErrorResponse("daemon_status_unavailable", err.Error())
		}
		return control.Response{OK: true, Daemon: &control.DaemonStatus{PID: os.Getpid(), Executable: executable, Version: Version, Addr: a.addr, Started: daemonStartup.Started}}
	case "daemon_upgrade":
		if a.restarter == nil {
			return control.ErrorResponse("upgrade_unavailable", "Mewla is still starting")
		}
		return a.restarter.handle(req.Version)
	case "resource_telemetry":
		if a.resourceSampler == nil {
			return control.ErrorResponse("resource_telemetry_unavailable", "Resource sampler not ready")
		}
		snap := a.resourceSampler.Snapshot()
		if a.brainService != nil {
			if consumers, _, _, err := a.brainService.ResourceWorkContext(snap.Consumers); err == nil {
				snap.Consumers = consumers
			}
		}
		return control.Response{OK: true, ResourceTelemetry: &snap}
	case "agent_event":
		if req.AgentEvent == nil || a.agentEvents == nil {
			return control.ErrorResponse("invalid_request", "Agent event request is required")
		}
		return a.agentEvents.Handle(context.Background(), *req.AgentEvent)
	case "worker_approvals":
		if a.computers != nil {
			var held []control.Approval
			if remote, err := a.computers.ApprovalsRemote(strings.TrimSpace(req.WorkerID), &held); remote {
				if err != nil {
					return control.ErrorResponse("computer_unreachable", err.Error())
				}
				return control.Response{OK: true, Approvals: held}
			}
		}
		if a.agentEvents == nil {
			return control.ErrorResponse("agent_events_unavailable", "Agent events are not running.")
		}
		return control.Response{OK: true, Approvals: a.agentEvents.approvals(strings.TrimSpace(req.WorkerID), false)}
	case "worker_approve":
		if refused := a.refuseLentWorker(req); refused != nil {
			return *refused
		}
		if a.computers != nil {
			// A Worker of this computer elsewhere: its held action is
			// answered there, as this computer's Brain decided.
			if remote, err := a.computers.DecideRemote(strings.TrimSpace(req.WorkerID), strings.TrimSpace(req.ApprovalID), strings.TrimSpace(req.OptionID), req.ApprovalBasis); remote {
				if err != nil {
					return control.ErrorResponse("approval_failed", err.Error())
				}
				// The Work is this computer's, so its phone is the one to tell.
				if strings.TrimSpace(req.OptionID) == "escalate" {
					a.handOverPrompt(strings.TrimSpace(req.WorkerID), req.ApprovalBasis)
				}
				return control.Response{OK: true}
			}
		}
		if a.agentEvents == nil {
			return control.ErrorResponse("agent_events_unavailable", "Agent events are not running.")
		}
		return a.agentEvents.decide(strings.TrimSpace(req.WorkerID), strings.TrimSpace(req.ApprovalID), strings.TrimSpace(req.OptionID), answeredByOperator, req.ApprovalBasis)
	case "worker_answer":
		if refused := a.refuseLentWorker(req); refused != nil {
			return *refused
		}
		return a.handleWorkerAnswer(req)
	case "worker_list":
		return a.handleWorkerList()
	case "worker_spawn":
		resp := a.handleWorkerSpawn(req)
		if resp.OK && resp.BrainWork != nil && a.spawned != nil {
			a.spawned.note(resp.BrainWork.ID, spawnerOf(req))
		}
		return resp
	case "worker_send":
		if refused := a.refuseLentWorker(req); refused != nil {
			return *refused
		}
		return a.handleWorkerSend(req)
	case "worker_capture":
		return a.handleWorkerCapture(req)
	case "worker_status":
		return a.handleWorkerStatus(req)
	case "worker_receipt":
		if refused := a.refuseLentWorker(req); refused != nil {
			return *refused
		}
		return a.handleWorkerReceipt(req)
	case "worker_progress":
		return a.handleWorkerProgress(req)
	case "worker_release":
		if refused := a.refuseLentWorker(req); refused != nil {
			return *refused
		}
		releaser, ok := a.watcher.(interface {
			ReleaseProcess(string, int, string) error
		})
		if !ok {
			return control.ErrorResponse("resource_release_unavailable", "Worker process ownership is unavailable")
		}
		if err := releaser.ReleaseProcess(req.WorkerID, req.ProcessID, req.ProcessStart); err != nil {
			return control.ErrorResponse("resource_release_failed", err.Error())
		}
		return control.Response{OK: true}
	case "worker_close":
		if refused := a.refuseLentWorker(req); refused != nil {
			return *refused
		}
		return a.handleWorkerClose(req)
	case "gc_why":
		return a.handleGCWhy(req)
	case "service_tunnel":
		return a.handleServiceTunnel(req)
	case "service_list":
		return a.handleServiceList()
	case "service_register":
		return a.handleServiceRegister(req)
	case "service_unregister":
		return a.handleServiceUnregister(req)
	case "brain_executors":
		resp := a.handleBrainExecutors()
		if a.executorOffers != nil {
			a.executorOffers(resp.Executors)
		}
		return resp
	case "brain_host":
		if a == nil || a.brainService == nil {
			return control.ErrorResponse("brain_unavailable", "Brain is not running.")
		}
		state := a.brainService.HostState()
		return control.Response{OK: true, BrainHost: &state}
	case "brain_context":
		return a.handleBrainContext()
	case "brain_playbooks":
		return a.handleBrainPlaybooks()
	case "brain_gc":
		return a.handleBrainGC()
	case "brain_claim_echo":
		return a.handleBrainClaimEcho(req)
	case "brain_backfill_head":
		return a.handleBrainBackfillHead(req)
	case "memory_search", "memory_show":
		return a.handleMemory(req)
	case "brain_work_list":
		return a.handleBrainWorkList(req)
	case "brain_work_create":
		return a.handleBrainWorkCreate(req)
	case "brain_work_update":
		return a.handleBrainWorkUpdate(req)
	case "brain_work_close":
		return a.handleBrainWorkClose(req)
	case "brain_work_shown_set":
		return a.handleBrainWorkShownSet(req)
	case "agent_use_need":
		return a.handleAgentUseNeed(req)
	case "brain_work_event":
		return a.handleBrainWorkEvent(req)
	case "brain_work_event_resolve":
		return a.handleBrainWorkEventResolve(req)
	case "brain_work_resolve":
		return a.handleBrainWorkResolve(req)
	case "brain_set_executor":
		return a.handleBrainSetExecutor(req)
	case "whats_new_replay":
		return a.handleWhatsNewReplay()
	case "brain_thing_list", "brain_thing_move", "brain_thing_rename", "brain_thing_close":
		return a.handleBrainThing(req)
	case "brain_workspace":
		if a == nil || a.brainStore == nil {
			return control.ErrorResponse("brain_unavailable", "Brain workspace is not configured.")
		}
		return control.Response{OK: true, Workspace: a.brainStore.WorkspacePath()}
	case "screen_capability":
		if a == nil || a.screen == nil {
			return control.ErrorResponse("screen_unavailable", "Screen is not running.")
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		capability := a.screen.Capability(ctx)
		return control.Response{OK: true, ScreenCapability: &capability}
	case "trigger_list", "trigger_get", "trigger_create", "trigger_messages", "trigger_pause", "trigger_resume", "trigger_check", "trigger_delete":
		return a.handleTrigger(req)
	case "calendar_list":
		if a == nil || a.calendarStore == nil {
			return control.ErrorResponse("calendar_unavailable", "Calendar is not configured.")
		}
		items := a.calendarStore.List()
		for index := range items {
			items[index] = calendar.WithoutStaleFailure(a.calendarRunsFollowWork(items[index]))
		}
		return control.Response{OK: true, CalendarItems: items}
	case "calendar_get":
		return a.handleCalendarGet(req)
	case "calendar_create":
		return a.handleCalendarCreate(req)
	case "calendar_update":
		return a.handleCalendarUpdate(req)
	case "calendar_cancel":
		return a.handleCalendarCancel(req)
	case "calendar_run":
		return a.handleCalendarRun(req)
	case "calendar_snooze":
		return a.handleCalendarSnooze(req)
	case "calendar_done":
		return a.handleCalendarDone(req)
	case "device_list":
		return a.handleDeviceList()
	case "device_revoke":
		return a.handleDeviceRevoke(req)
	case "pair":
		return a.handlePair(req)
	case "enrollment_list", "enrollment_window", "enrollment_approve":
		return a.handleEnrollment(req)
	case "provider_list":
		return a.handleProviderList()
	case "provider_upsert":
		return a.handleProviderUpsert(req)
	case "provider_delete":
		return a.handleProviderDelete(req)
	case "provider_set_connection":
		return a.handleProviderSetConnection(req)
	case "provider_switch":
		return a.handleProviderSwitch(req)
	case "provider_set_models":
		return a.handleProviderSetModels(req)
	case "provider_set_fallback":
		if a == nil || a.profiles == nil {
			return control.ErrorResponse(modelprofiles.CodeProfilesUnavailable, "Providers are not available.")
		}
		proj, err := a.profiles.SetProviderFallback(req.ConnectionID, req.FallbackConnectionID)
		return a.providersMutationResponse(proj, err)
	case "provider_detect_local":
		if a == nil || a.profiles == nil {
			return control.ErrorResponse(modelprofiles.CodeProfilesUnavailable, "Providers are not available.")
		}
		return control.Response{OK: true, LocalProviders: a.profiles.DetectLocalProviders(context.Background())}
	case "provider_usage":
		if a == nil || a.profiles == nil {
			return control.ErrorResponse(modelprofiles.CodeProfilesUnavailable, "Providers are not available.")
		}
		usage, err := a.profiles.ProviderUsage(req.ConnectionID)
		if err != nil {
			return control.ErrorResponse(modelprofiles.CodeProfileInvalid, err.Error())
		}
		return control.Response{OK: true, ProviderUsage: &usage}
	case "provider_set_image_model":
		return a.handleProviderSetImageModel(req)
	case "provider_discover":
		return a.handleProviderDiscover(req)
	case "thread_runtime_get":
		return a.handleThreadRuntimeGet(req)
	case "thread_runtime_set":
		return a.handleThreadRuntimeSet(req)
	case "model_profile_list", "model_profile_get", "model_profile_upsert",
		"model_profile_delete", "model_profile_set_default",
		"session_route_get", "session_route_activate":
		return control.ErrorResponse(modelprofiles.CodeProfileInvalid, "profile wire removed; use provider connection APIs")
	default:
		return control.ErrorResponse("unknown_request", fmt.Sprintf("Unknown control request: %s", req.Type))
	}
}

func (a *controlApp) handleBrainWorkResolve(req control.Request) control.Response {
	if a == nil || a.brainService == nil || req.BrainWorkDisposition == nil {
		return control.ErrorResponse("brain_unavailable", "Brain Work disposition is not configured.")
	}
	event, item, err := a.brainService.ResolveWorkReview(*req.BrainWorkDisposition)
	if err != nil {
		if errors.Is(err, brain.ErrWorkCleanupPending) {
			response := brainWorkControlError(err)
			response.BrainWork, response.BrainWorkEvent = &item, &event
			return response
		}
		return brainWorkControlError(err)
	}
	return control.Response{OK: true, BrainWork: &item, BrainWorkEvent: &event}
}

// callerSession is the Session a request comes from (MEWLA_WORKER_ID), or "".
func callerSession(req control.Request) string {
	if session := strings.TrimSpace(req.CallerSession); session != "" {
		return session
	}
	return strings.TrimPrefix(strings.TrimSpace(req.Caller), control.SessionCallerPrefix)
}

// callerActor names the Session a request comes from, as the Session is called
// now; the zero Actor when the person's shell or the app asked.
func (a *controlApp) callerActor(req control.Request) actor.Actor {
	session := callerSession(req)
	if session == "" || strings.HasPrefix(session, control.PeerCallerPrefix) {
		return actor.Actor{}
	}
	by := actor.Actor{Session: session}
	if a != nil && a.watcher != nil {
		if worker := a.watcher.GetWorker(session); worker != nil {
			by.Name = strings.TrimSpace(worker.Window)
		}
	}
	return by
}

func (a *controlApp) handleDeviceList() control.Response {
	if a == nil || a.auth == nil {
		return control.ErrorResponse("auth_unavailable", "Device authentication is not configured.")
	}
	return control.Response{
		OK:             true,
		Devices:        a.auth.ListDevices(),
		RemovedDevices: a.auth.RemovedDevices(),
	}
}

func (a *controlApp) handleDeviceRevoke(req control.Request) control.Response {
	if a == nil || a.auth == nil {
		return control.ErrorResponse("auth_unavailable", "Device authentication is not configured.")
	}
	deviceID := strings.TrimSpace(req.ID)
	if deviceID == "" {
		return control.ErrorResponse("invalid_device", "A device ID is required.")
	}
	return revokeDeviceControlResponse(a.auth, deviceID, a.callerActor(req))
}

func revokeDeviceControlResponse(
	manager *auth.Manager,
	deviceID string,
	by actor.Actor,
) control.Response {
	persistence, err := manager.RevokeDeviceBy(deviceID, by)
	return deviceRevokeControlResponseFromResult(
		deviceID,
		persistence,
		err,
	)
}

func deviceRevokeControlResponseFromResult(
	deviceID string,
	persistence auth.PersistenceResult,
	err error,
) control.Response {
	if !persistence.Applied {
		if errors.Is(err, auth.ErrUnknownDevice) {
			durable := false
			response := control.ErrorResponse(
				"device_not_found",
				"The paired device was not found.",
			)
			response.PersistenceOutcome =
				control.PersistenceVerifiedAbsent
			response.PersistenceDurable = &durable
			return response
		}
		if err == nil {
			err = errors.New("trusted-device persistence did not apply")
		}
		return control.ErrorResponse("device_revoke_failed", err.Error())
	}
	durable := persistence.Durable
	confirmation := "Revoked device " + deviceID + "."
	if err != nil {
		logger.Warn("revoked device but directory durability is uncertain", applog.Err(err), slog.String("device", deviceID))
		confirmation = "Revoked device " + deviceID +
			"; persistence was applied but directory durability is uncertain."
	}
	return control.Response{
		OK:                 true,
		PersistenceOutcome: control.PersistenceApplied,
		PersistenceDurable: &durable,
		Confirmation:       confirmation,
	}
}

func (a *controlApp) handlePair(req control.Request) control.Response {
	if a == nil || a.auth == nil {
		return control.ErrorResponse("auth_unavailable", "Device authentication is not configured.")
	}
	response := issuePairingControlResponse(a.auth, a.callerActor(req))
	if response.Pairing != nil && a.macLAN != nil {
		response.Pairing.MacLAN = &a.macLAN.enabled
	}
	return response
}

func issuePairingControlResponse(manager *auth.Manager, by actor.Actor) control.Response {
	pairing, err := manager.IssuePairingTokenBy(auth.DefaultPairingTTL, by)
	if err != nil {
		return control.ErrorResponse("pair_failed", err.Error())
	}
	return control.Response{
		OK: true,
		Pairing: &control.PairingInfo{
			Token:           pairing.Value,
			ExpiresAt:       pairing.ExpiresAt,
			DaemonID:        manager.DaemonID(),
			DaemonPublicKey: manager.PublicKeyHex(),
			ShortLinks:      true,
		},
	}
}

func (a *controlApp) handleCalendarGet(req control.Request) control.Response {
	if a == nil || a.calendarStore == nil {
		return control.ErrorResponse("calendar_unavailable", "Calendar is not configured.")
	}
	item, err := a.calendarStore.Get(strings.TrimSpace(req.ID))
	if err != nil {
		return calendarControlError(err)
	}
	return calendarControlResponse(calendar.WithoutStaleFailure(a.calendarRunsFollowWork(item)), "Found")
}
func (a *controlApp) handleCalendarCreate(req control.Request) control.Response {
	if a == nil || a.calendarStore == nil || req.CalendarItem == nil {
		return control.ErrorResponse("invalid_calendar_item", "A calendar item is required.")
	}
	item, err := a.calendarStore.Create(*req.CalendarItem)
	if err != nil {
		return calendarControlError(err)
	}
	return calendarControlResponse(item, "Created")
}
func (a *controlApp) handleCalendarUpdate(req control.Request) control.Response {
	if a == nil || a.calendarStore == nil || req.CalendarItem == nil {
		return control.ErrorResponse("invalid_calendar_item", "A calendar item is required.")
	}
	item, err := a.calendarStore.Update(*req.CalendarItem, req.Revision)
	if err != nil {
		return calendarControlError(err)
	}
	return calendarControlResponse(item, "Updated")
}
func (a *controlApp) handleCalendarCancel(req control.Request) control.Response {
	if a == nil || a.calendarStore == nil {
		return control.ErrorResponse("calendar_unavailable", "Calendar is not configured.")
	}
	cancel := a.calendarStore.Cancel
	if a.calendarScheduler != nil {
		cancel = a.calendarScheduler.Cancel // stops a running action's agent too
	}
	item, err := cancel(strings.TrimSpace(req.ID), req.Revision)
	if err != nil {
		return calendarControlError(err)
	}
	return calendarControlResponse(item, "Cancelled")
}
func (a *controlApp) handleCalendarSnooze(req control.Request) control.Response {
	if a == nil || a.calendarStore == nil {
		return control.ErrorResponse("calendar_unavailable", "Calendar is not configured.")
	}
	if req.Minutes < 1 || req.Minutes > 24*60 {
		return control.ErrorResponse("invalid_snooze", "Snooze minutes must be between 1 and 1440.")
	}
	item, err := a.calendarStore.Snooze(strings.TrimSpace(req.ID), time.Now().Add(time.Duration(req.Minutes)*time.Minute))
	if err != nil {
		return calendarControlError(err)
	}
	return control.Response{OK: true, CalendarItem: &item, Confirmation: fmt.Sprintf("Snoozed %s for %d min.", item.Kind, req.Minutes)}
}
func (a *controlApp) handleCalendarDone(req control.Request) control.Response {
	if a == nil || a.calendarStore == nil {
		return control.ErrorResponse("calendar_unavailable", "Calendar is not configured.")
	}
	item, err := a.calendarStore.Done(strings.TrimSpace(req.ID))
	if err != nil {
		return calendarControlError(err)
	}
	return control.Response{OK: true, CalendarItem: &item, Confirmation: fmt.Sprintf("Marked %s done.", item.Kind)}
}
func (a *controlApp) handleCalendarRun(req control.Request) control.Response {
	if a == nil || a.calendarScheduler == nil {
		return control.ErrorResponse("calendar_unavailable", "Calendar scheduler is not configured.")
	}
	item, err := a.calendarScheduler.RunNow(context.Background(), strings.TrimSpace(req.ID))
	if err != nil {
		return calendarControlError(err)
	}
	return calendarRunControlResponse(item)
}

// calendarRunsFollowWork is an item as a person reads it: a run that needs them
// reads that only while its Work is open (calendar.WithRunsFollowingWork).
func (a *controlApp) calendarRunsFollowWork(item calendar.Item) calendar.Item {
	if a == nil || a.brainService == nil {
		return item
	}
	return calendar.WithRunsFollowingWork(item, a.brainService.CalendarRunWorkOpen)
}

func calendarControlResponse(item calendar.Item, verb string) control.Response {
	loc, _ := time.LoadLocation(item.Timezone)
	local := item.TriggerAt().In(loc).Format("2006-01-02 15:04:05 MST")
	action := "Mewla will show it in Calendar"
	if verb == "Cancelled" {
		action = "Mewla will keep it visible as cancelled and will not act on it"
	} else if item.Quiet {
		action = "It never rings: Mewla brings it with a message the person writes near that time"
	} else {
		switch item.Kind {
		case calendar.KindReminder:
			action = "Mewla will notify you"
		case calendar.KindDeadline:
			action = "Mewla will keep the deadline visible"
		case calendar.KindScheduledAction:
			action = "Mewla will launch visible Work when the daemon is online"
			if item.Results == calendar.ResultsFeed {
				action += "; its results are read in the feed while that is on"
			}
		case calendar.KindEvent:
			action = "Mewla will reserve the start/end time"
		}
	}
	confirmation := fmt.Sprintf("%s %s for %s (%s). %s.", verb, item.Kind, local, item.Timezone, action)
	return control.Response{OK: true, CalendarItem: &item, Confirmation: confirmation}
}
func calendarRunControlResponse(item calendar.Item) control.Response {
	startedAt := time.Now()
	if len(item.Runs) > 0 {
		startedAt = item.Runs[len(item.Runs)-1].StartedAt
	}
	loc, _ := time.LoadLocation(item.Timezone)
	local := startedAt.In(loc).Format("2006-01-02 15:04:05 MST")
	confirmation := fmt.Sprintf("Started scheduled_action at %s (%s). Mewla launched visible Work and will reconcile it to completed or failed.", local, item.Timezone)
	if item.Status == calendar.StatusFailed {
		confirmation = fmt.Sprintf("Could not start scheduled_action at %s (%s). No execution is running: %s", local, item.Timezone, item.FailureReason)
	}
	return control.Response{OK: true, CalendarItem: &item, Confirmation: confirmation}
}
func calendarControlError(err error) control.Response {
	code := "calendar_request_failed"
	switch {
	case errors.Is(err, calendar.ErrNotFound):
		code = "calendar_not_found"
	case errors.Is(err, calendar.ErrConflict):
		code = "conflict"
	case errors.Is(err, calendar.ErrClaimed):
		code = "already_running"
	}
	return control.ErrorResponse(code, err.Error())
}

func (a *controlApp) handleWorkerList() control.Response {
	if a == nil || a.watcher == nil {
		return control.ErrorResponse("watcher_unavailable", "Worker watcher is not running.")
	}
	var remote []string
	for _, worker := range a.watcher.Workers() {
		if worker == nil || worker.Hidden {
			continue
		}
		if computers.IsRemoteWorkerID(worker.ID) {
			remote = append(remote, worker.ID)
			continue
		}
		_, _ = a.resolveOwnedWorker(worker.ID)
	}
	a.refreshRemoteWorkers(remote)
	workers := visibleControlWorkers(a.watcher.Workers())
	sort.Slice(workers, func(i, j int) bool {
		return workers[i].UpdatedAt.After(workers[j].UpdatedAt)
	})
	return control.Response{OK: true, Workers: workers}
}

// workerTargetTypes are the requests whose WorkerID names the Worker they
// act on, which may be given by the start of its id.
var workerTargetTypes = map[string]bool{
	"worker_answer": true, "worker_send": true, "worker_capture": true,
	"worker_status": true, "worker_receipt": true, "worker_close": true,
}

// Full Worker ids: mh- and 24 hex digits here, rw- and 18 for one on
// another computer.
const (
	localWorkerIDLen  = 27
	remoteWorkerIDLen = 21
)

// expandWorkerID lets a Worker be named by the start of its id, as work list
// -id takes the start of a Work's: one that names exactly one Worker becomes
// its full id; one that names several, or none, says so instead of reaching
// the Session checks as an id Mewla does not own.
func (a *controlApp) expandWorkerID(req control.Request) (control.Request, *control.Response) {
	id := strings.TrimSpace(req.WorkerID)
	if a == nil || a.watcher == nil || !workerTargetTypes[strings.TrimSpace(req.Type)] || len(id) < 7 {
		return req, nil
	}
	full := localWorkerIDLen
	switch {
	case strings.HasPrefix(id, "rw-"):
		full = remoteWorkerIDLen
	case !strings.HasPrefix(id, "mh-"):
		return req, nil
	}
	if len(id) >= full || a.watcher.GetWorker(id) != nil {
		return req, nil
	}
	var matches []string
	for _, worker := range a.watcher.Workers() {
		if worker != nil && strings.HasPrefix(worker.ID, id) {
			matches = append(matches, worker.ID)
		}
	}
	switch len(matches) {
	case 1:
		req.WorkerID = matches[0]
		return req, nil
	case 0:
		resp := control.ErrorResponse("worker_not_found", fmt.Sprintf("No Worker id starts with %s; mewla worker list shows them.", id))
		return req, &resp
	}
	sort.Strings(matches)
	resp := control.ErrorResponse("ambiguous_worker_id", fmt.Sprintf("%s is the start of %d Worker ids (%s); give more of it or the full id.", id, len(matches), strings.Join(matches, ", ")))
	return req, &resp
}

// workerListRemoteWait is how long a list waits for the computers its
// Workers run on. Asking one is a call over the network, bounded at 20s each;
// asked one after another, one slow computer held the whole list past the
// CLI's 30s. They are asked together, and a computer that has not answered
// in time shows what it last said.
var workerListRemoteWait = 5 * time.Second

const workerListRemoteAtOnce = 8

func (a *controlApp) refreshRemoteWorkers(ids []string) {
	if len(ids) == 0 {
		return
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		slots := make(chan struct{}, workerListRemoteAtOnce)
		var asked sync.WaitGroup
		for _, id := range ids {
			slots <- struct{}{}
			asked.Add(1)
			go func(id string) {
				defer asked.Done()
				defer func() { <-slots }()
				_, _ = a.resolveOwnedWorker(id)
			}(id)
		}
		asked.Wait()
	}()
	select {
	case <-done:
	case <-time.After(workerListRemoteWait):
	}
}

func (a *controlApp) handleWorkerSpawn(req control.Request) control.Response {
	if a == nil || a.watcher == nil {
		return control.ErrorResponse("watcher_unavailable", "Worker watcher is not running.")
	}
	// A Work stays on its computer: a continuation or retry goes where its
	// Worker ran, never silently elsewhere.
	if workID := strings.TrimSpace(req.WorkID); workID != "" && a.brainStore != nil {
		if workComputer, workComputerID, err := a.brainStore.WorkComputerOf(workID); err == nil && workComputer != "" {
			asked := strings.TrimSpace(req.Computer)
			sameAsked := strings.EqualFold(asked, workComputer) || (workComputerID != "" && len(asked) >= 6 && strings.HasPrefix(workComputerID, strings.ToLower(asked)))
			if asked == "" || sameAsked {
				// Back by its pinned id, never by a name another computer
				// could carry now (review fix 4).
				req.Computer = workComputer
				if workComputerID != "" {
					req.Computer = workComputerID
				}
			} else {
				return control.ErrorResponse("work_on_other_computer", fmt.Sprintf(
					"Work %s runs on %s; continue it there (-computer %s) or start a new Work for %s.", workID, workComputer, workComputer, asked))
			}
		}
	}
	if computer := strings.TrimSpace(req.Computer); computer != "" {
		return a.handleRemoteWorkerSpawn(req, computer)
	}

	command, err := a.resolveSpawnCommand(req)
	if err != nil {
		return control.ErrorResponse("invalid_executor", err.Error())
	}
	if reason := executorNotReady(command); reason != "" {
		return control.ErrorResponse("executor_not_ready", reason)
	}

	cwd := strings.TrimSpace(req.Cwd)
	if cwd == "" {
		return control.ErrorResponse("missing_cwd", "Worker spawn requires an explicit working directory.")
	}

	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = defaultWorkerName(req.Executor, command)
	}

	prompt, err := spawnPrompt(req)
	if err != nil {
		return control.ErrorResponse("prompt_failed", err.Error())
	}
	// UI cards (Labs): told only while this computer's switch is on. Claude
	// (its prompt hook) and Codex (its developer instructions) are told on
	// every turn when their launch carries it; another agent, a launch that
	// does not, or a hidden Worker, only in its first prompt.
	if genui.Enabled(a.stateDir) && (req.Hidden || a.cardsEveryTurn == nil || !a.cardsEveryTurn(a.spawnExecutorID(req), command)) {
		prompt = strings.TrimSpace(prompt + "\n" + genui.ProtocolLine)
	}

	var ownedWork brain.Work
	if !req.Hidden {
		ownedWork, err = a.prepareSpawnWork(req, name, prompt)
		if err != nil {
			return brainWorkControlError(err)
		}
	}
	autoCreatedWork := ownedWork.ID != "" && strings.TrimSpace(req.WorkID) == ""

	createOpts := watcher.CreateSessionOptions{
		Cwd:              cwd,
		Command:          command,
		Name:             name,
		Detached:         true,
		Hidden:           req.Hidden,
		ProgressEnv:      true,
		PrepareWorkspace: work.PrepareDelegatedWorkspace,
		Delegated:        !req.Hidden,
		Env:              progressEnvForStateDir(a.stateDir),
		ExecutorID:       a.spawnExecutorID(req),
	}
	var routeSnap *modelprofiles.WireSessionSnapshot
	var routePersist modelprofiles.PersistResult
	workerID := ""
	connectionID := strings.TrimSpace(req.ConnectionID)
	if connectionID == "" {
		connectionID = strings.TrimSpace(req.ProfileID)
	}
	if a.profiles != nil {
		profileModel := ""
		if req.Hidden {
			profileModel = strings.TrimSpace(req.ModelID)
		}
		plan, planErr := a.profiles.PrepareLaunchModel(a.spawnProfileClientHint(req, command), connectionID, profileModel, command)
		if planErr != nil && !plan.Persist.Applied && !plan.Bypass {
			a.recordSpawnWorkFailure(ownedWork, planErr, autoCreatedWork)
			return control.ErrorResponse(modelprofiles.ControlErrorCode(planErr), planErr.Error())
		}
		if plan.Applied && !plan.Bypass {
			createOpts.Command = plan.Command
			createOpts.Env = mergeControlEnv(createOpts.Env, plan.Env)
			workerID, err = a.watcher.CreateSession("", createOpts)
			if err != nil {
				abortPersist, abortErr := a.profiles.AbortLaunch(plan.ProvisionalID)
				a.recordSpawnWorkFailure(ownedWork, err, autoCreatedWork)
				joined := errors.Join(err, abortErr)
				if abortErr != nil || !abortPersist.Applied {
					return control.ErrorResponse(modelprofiles.ControlErrorCode(errors.Join(joined, modelprofiles.ErrLaunchCleanupIncomplete)), joined.Error())
				}
				return control.ErrorResponse("spawn_failed", joined.Error())
			}
			_, snap, persist, commitErr := a.profiles.CommitLaunch(plan.ProvisionalID, workerID)
			if !persist.Applied {
				cleanup := modelprofiles.CleanupFailedLaunch(a.profiles, plan.ProvisionalID, workerID, a.watcher.KillSession, a.sessionLivenessProbe)
				a.recordSpawnWorkFailure(ownedWork, commitErr, autoCreatedWork)
				joined := errors.Join(commitErr, cleanup.Err)
				code := modelprofiles.ControlErrorCode(joined)
				if code == "" || code == modelprofiles.CodeProfilesUnavailable {
					code = modelprofiles.ControlErrorCode(commitErr)
				}
				if code == "" {
					code = "spawn_failed"
				}
				return control.ErrorResponse(code, joined.Error())
			}
			routePersist = modelprofiles.CombinePersistResults(plan.Persist, persist)
			routeSnap = &snap
			if commitErr != nil || !routePersist.Durable {
				if commitErr == nil {
					commitErr = modelprofiles.ErrPersistDirSync
				}
				logger.Warn("model profile launch applied with uncertain durability", applog.Err(commitErr))
			}
		}
	}
	launchedAt := time.Now()
	if workerID == "" {
		workerID, err = a.watcher.CreateSession("", createOpts)
		if err != nil {
			a.recordSpawnWorkFailure(ownedWork, err, autoCreatedWork)
			return control.ErrorResponse("spawn_failed", err.Error())
		}
	}
	admissionPending := false
	if !req.Hidden && a.computers != nil {
		// Every Worker started here gets this computer's own rules.
		prompt = computers.WithRules(prompt, a.computers.Rules(), a.computers.RulesBy(), a.computers.Name())
	}
	if prompt != "" {
		_, sendErr := a.submitWorkerHandoff(workerID, createOpts.Command, prompt, ownedWork.ID, true)
		if sendErr != nil {
			// The prompt could not land because the agent is gone: say why.
			if exit, exited := a.spawnedAgentExit(workerID, launchedAt); exited {
				launchErr := spawnExitError(workerID, createOpts.Command, exit)
				a.recordSpawnWorkFailure(ownedWork, launchErr, autoCreatedWork)
				return control.ErrorResponse("agent_exited", launchErr.Error())
			}
			sendErr = a.withBlockedCause(workerID, createOpts.Command, sendErr)
		}
		if sendErr != nil && !a.keepSpawnAdmissionPending(workerID, sendErr) {
			if errors.Is(sendErr, brain.ErrWorkAttemptConflict) {
				var cleanup modelprofiles.LaunchCleanupResult
				if a.profiles != nil && routeSnap != nil {
					cleanup = modelprofiles.CleanupFailedLaunch(a.profiles, "", workerID, a.watcher.KillSession, a.sessionLivenessProbe)
				} else {
					cleanup.Err = a.watcher.KillSession(workerID)
				}
				joined := errors.Join(sendErr, cleanup.Err)
				if cleanup.Err != nil || (routeSnap != nil && !cleanup.Persist.Applied) {
					return control.ErrorResponse("spawn_failed", joined.Error())
				}
				return brainWorkControlError(sendErr)
			}
			if watcher.InputOutcomeFromError(sendErr) == watcher.InputNotSubmitted && ownedWork.ID != "" {
				var cleanupErr error
				if a.profiles != nil && routeSnap != nil {
					cleanup := modelprofiles.CleanupFailedLaunch(a.profiles, "", workerID, a.watcher.KillSession, a.sessionLivenessProbe)
					cleanupErr = cleanup.Err
					if cleanupErr == nil && !cleanup.Persist.Applied {
						cleanupErr = modelprofiles.ErrLaunchCleanupIncomplete
					}
				} else {
					cleanupErr = a.watcher.KillSession(workerID)
				}
				a.recordSpawnWorkFailure(ownedWork, sendErr, strings.TrimSpace(req.WorkID) == "" && cleanupErr == nil)
				return control.ErrorResponse(
					"send_prompt_failed",
					errors.Join(sendErr, cleanupErr).Error(),
				)
			}
			a.recordSpawnWorkFailure(ownedWork, sendErr, autoCreatedWork)
			return control.ErrorResponse("send_prompt_failed", sendErr.Error())
		}
		if sendErr != nil {
			admissionPending = true
			workLogger.Warn("delegated Session remains pending after an ambiguous initial submission", applog.Err(sendErr), applog.Session(workerID))
		}
		if ownedWork.ID != "" {
			ownedWork, err = a.brainStore.Work(ownedWork.ID)
			if err != nil {
				return brainWorkControlError(err)
			}
			a.recordSpawnWorkWorker(ownedWork.ID, workerID, name, cwd, a.spawnExecutorID(req), command)
		}
	} else if ownedWork.ID != "" {
		a.recordSpawnWorkWorker(ownedWork.ID, workerID, name, cwd, a.spawnExecutorID(req), command)
	}

	// A successful paste is not proof that the provider survived startup.
	if exit, exited := a.spawnedAgentExit(workerID, launchedAt); exited {
		// Not ambiguous: the agent is gone, so the Work spawn made ends with why.
		launchErr := spawnExitError(workerID, createOpts.Command, exit)
		a.recordSpawnWorkFailure(ownedWork, launchErr, autoCreatedWork)
		return control.ErrorResponse("agent_exited", launchErr.Error())
	}
	presence, probeErr := a.watcher.ProbeSession(workerID)
	if probeErr != nil || presence != watcher.SessionPresencePresent {
		launchErr := errors.Join(fmt.Errorf("provider Session disappeared before spawn completed"), probeErr)
		a.recordSpawnWorkFailure(ownedWork, launchErr, false)
		return control.ErrorResponse("spawn_failed", launchErr.Error())
	}
	worker := a.watcher.GetWorker(workerID)
	if worker == nil {
		response := control.Response{
			OK:           true,
			Confirmation: spawnAdmissionConfirmation(admissionPending),
			Worker: &control.Worker{
				ID:        workerID,
				Name:      name,
				Status:    string(classifier.StateRunning),
				Cwd:       cwd,
				Command:   createOpts.Command,
				Hidden:    req.Hidden,
				Delegated: !req.Hidden,
			},
			SessionRoute: routeSnap,
		}
		if routeSnap != nil {
			if outcome, durable := modelprofiles.WirePersistFields(routePersist); outcome != "" {
				response.PersistenceOutcome = control.PersistenceOutcome(outcome)
				response.PersistenceDurable = durable
			}
		}
		if ownedWork.ID != "" {
			response.BrainWork = &ownedWork
		}
		return response
	}
	out := controlWorker(worker)
	response := control.Response{
		OK:           true,
		Worker:       &out,
		SessionRoute: routeSnap,
		Confirmation: spawnAdmissionConfirmation(admissionPending),
	}
	if routeSnap != nil {
		if outcome, durable := modelprofiles.WirePersistFields(routePersist); outcome != "" {
			response.PersistenceOutcome = control.PersistenceOutcome(outcome)
			response.PersistenceDurable = durable
		}
	}
	if ownedWork.ID != "" {
		response.BrainWork = &ownedWork
	}
	return response
}

// recordSpawnWorkWorker keeps the name and executor a Work's new Worker was
// spawned with, so the Work names it after its pane is gone, and its launch
// command (before any Model Profile route), so an agent that ends is started
// again the same way in its conversation.
func (a *controlApp) recordSpawnWorkWorker(workID, sessionID, name, cwd, executorID, launch string) {
	a.recordSpawnWorkWorkerOn(workID, sessionID, name, cwd, executorID, launch, "")
}

// recordSpawnWorkWorkerOn is recordSpawnWorkWorker for a Worker on another
// computer (computer names it).
func (a *controlApp) recordSpawnWorkWorkerOn(workID, sessionID, name, cwd, executorID, launch, computer string, computerID ...string) {
	if a == nil || a.brainStore == nil {
		return
	}
	provider := ""
	if a.execs != nil {
		if executor, ok := a.execs.WorkerExecutor(executorID); ok {
			provider = executor.Provider
		}
	}
	if _, err := a.brainStore.RecordWorkWorker(brain.WorkWorkerRecord{
		WorkID: workID, SessionID: sessionID, Name: name, ExecutorID: executorID, Provider: provider, Cwd: cwd,
		LaunchCommand: launch, Computer: computer, ComputerID: firstNonEmptyString(computerID...),
	}); err != nil {
		workLogger.Error("could not record the Session on its Work", applog.Err(err), applog.Work(workID), applog.Session(sessionID))
	}
}

func spawnAdmissionConfirmation(pending bool) string {
	if !pending {
		return ""
	}
	return "Delegated Session created; prompt submission is awaiting exact turn-scoped admission."
}

// keepSpawnAdmissionPending owns only the initial spawn response boundary.
// Once the non-replayable input owner reports an ambiguous mutation, a live
// Mewla-owned Session means the canonical pending submission is still the
// truthful result. Exact turn-scoped progress or the existing provider/liveness
// reconciliation paths will settle that transaction; this owner must neither
// report a definitive launch failure nor replay the prompt. Proved absence and
// probe failure retain the existing failure path.
func (a *controlApp) keepSpawnAdmissionPending(workerID string, sendErr error) bool {
	if a == nil || a.watcher == nil || watcher.InputOutcomeFromError(sendErr) != watcher.InputAmbiguous {
		return false
	}
	presence, err := a.watcher.ProbeSession(workerID)
	if err != nil {
		workLogger.Warn("liveness probe failed after an ambiguous initial submission", applog.Err(err), applog.Session(workerID))
		return false
	}
	return presence == watcher.SessionPresencePresent
}

func (a *controlApp) prepareSpawnWork(req control.Request, name, prompt string) (brain.Work, error) {
	if a == nil || a.brainStore == nil {
		return brain.Work{}, fmt.Errorf("Brain Work store is not configured")
	}
	if workID := strings.TrimSpace(req.WorkID); workID != "" {
		if req.Thing != (brain.ThingRef{}) {
			return brain.Work{}, fmt.Errorf("%w: leave out -thing and -new-thing, or move it first: mewla brain thing move -work %s -to <thing id>", brain.ErrThingKept, workID)
		}
		if a.watcher != nil {
			if _, err := a.brainStore.ReconcileAbsentPreparedAdmissions(workID, a.watcher.ResolveDelegatedAbsence); err != nil {
				return brain.Work{}, err
			}
		}
		item, err := a.brainStore.Work(workID)
		if err != nil {
			return brain.Work{}, err
		}
		if item.Status == brain.WorkDone || item.Status == brain.WorkCancelled {
			return brain.Work{}, fmt.Errorf("Brain Work %s is already %s", item.ID, item.Status)
		}
		if err := a.brainStore.RefuseStandingWorker(item.ID); err != nil {
			return brain.Work{}, err
		}
		inFlight, inFlightErr := a.brainStore.WorkHasDeliveredReview(item.ID)
		if inFlightErr != nil {
			return brain.Work{}, inFlightErr
		}
		owned := strings.TrimSpace(item.AttemptSessionID) != ""
		if owned || inFlight {
			if !inFlight || strings.TrimSpace(prompt) == "" {
				return brain.Work{}, fmt.Errorf(
					"%w: Work %s is owned by %s",
					brain.ErrWorkAttemptConflict,
					item.ID,
					item.AttemptSessionID,
				)
			}
		}
		return item, nil
	}
	policy := brain.CompletionBounded
	doneCriteria := ""
	contextRef := ""
	if req.BrainWork != nil {
		if req.BrainWork.CompletionPolicy != "" {
			policy = req.BrainWork.CompletionPolicy
		}
		doneCriteria = req.BrainWork.DoneCriteriaRef
		contextRef = req.BrainWork.ContextRef
	}
	objective := strings.TrimSpace(prompt)
	if objective == "" {
		objective = "Complete " + strings.TrimSpace(name) + "."
	}
	return a.brainStore.CreateWorkIn(brain.Work{
		Title:            name,
		Objective:        objective,
		Status:           brain.WorkOpen,
		CompletionPolicy: policy,
		DoneCriteriaRef:  doneCriteria,
		ContextRef:       contextRef,
	}, req.Thing)
}

func (a *controlApp) recordSpawnWorkFailure(item brain.Work, spawnErr error, autoCreated bool) {
	if a == nil || a.brainStore == nil || item.ID == "" {
		return
	}
	next := "Resolve the delegated Session launch failure."
	if watcher.InputOutcomeFromError(spawnErr) == watcher.InputAmbiguous {
		next = "Delivery is unknown; decide whether to reconcile or submit another attempt."
		if _, err := a.brainStore.FSM().OpenFailureReview(lifecycle.WorkID(item.ID), "submission_ambiguous", spawnErr.Error()); err != nil {
			workLogger.Error("could not open a review for the launch failure", applog.Err(err), applog.Work(item.ID))
			return
		}
		if _, err := a.brainStore.FSM().Amend(lifecycle.WorkID(item.ID), 0, lifecycle.AmendedPayload{NextAction: &next}); err != nil {
			workLogger.Error("could not amend the Work after the launch failure", applog.Err(err), applog.Work(item.ID))
			return
		}
		if err := a.brainStore.SyncWorkProjection(item.ID); err != nil {
			workLogger.Error("could not sync the Work projection after the launch failure", applog.Err(err), applog.Work(item.ID))
		}
		return
	}
	if autoCreated {
		status := brain.WorkCancelled
		next = "Delegated launch ended before a usable Session was created."
		// An agent that exited: the Work says why it ended, not only that it did.
		var exited *agentExitedError
		if errors.As(spawnErr, &exited) {
			if _, _, err := a.brainStore.AppendWorkEvent(brain.WorkEvent{
				WorkID: item.ID, Kind: "launch_failed", DedupeKey: "launch-failed:" + item.ID,
				SourceName: "worker spawn", Summary: spawnErr.Error(),
			}); err != nil {
				workLogger.Error("could not record the launch failure event on the Work", applog.Err(err), applog.Work(item.ID))
			}
		}
		if _, err := a.brainStore.UpdateWork(item.ID, brain.WorkUpdate{Status: &status, NextAction: &next}); err != nil {
			workLogger.Error("could not update the Work after the launch failure", applog.Err(err), applog.Work(item.ID))
		}
		return
	}
	if _, err := a.brainStore.FSM().OpenFailureReview(lifecycle.WorkID(item.ID), "submission_failed", spawnErr.Error()); err != nil {
		workLogger.Error("could not open a review for the launch failure", applog.Err(err), applog.Work(item.ID))
		return
	}
	if _, err := a.brainStore.FSM().Amend(lifecycle.WorkID(item.ID), 0, lifecycle.AmendedPayload{NextAction: &next}); err != nil {
		workLogger.Error("could not amend the Work after the launch failure", applog.Err(err), applog.Work(item.ID))
		return
	}
	if err := a.brainStore.SyncWorkProjection(item.ID); err != nil {
		workLogger.Error("could not sync the Work projection after the launch failure", applog.Err(err), applog.Work(item.ID))
	}
}

func (a *controlApp) handleBrainWorkList(req control.Request) control.Response {
	if a == nil || a.brainStore == nil {
		return control.ErrorResponse("brain_unavailable", "Brain Work is not configured.")
	}
	if workID := strings.TrimSpace(req.WorkID); workID != "" {
		item, err := a.brainStore.Work(workID)
		if err != nil {
			return brainWorkControlError(err)
		}
		events, err := a.brainStore.ListWorkEvents(workID)
		if err != nil {
			return brainWorkControlError(err)
		}
		transcripts, err := a.brainStore.WorkTranscripts(workID)
		if err != nil {
			return brainWorkControlError(err)
		}
		return control.Response{OK: true, BrainWork: &item, BrainWorkEvents: events, BrainWorkTranscripts: transcripts}
	}
	items, err := a.brainStore.ListWork()
	if err != nil {
		return brainWorkControlError(err)
	}
	if opts := req.BrainWorkList; opts != nil {
		items = compactBrainWorkList(items, opts.All, opts.Full)
	}
	return control.Response{OK: true, BrainWorks: items}
}

func (a *controlApp) handleBrainWorkCreate(req control.Request) control.Response {
	if a == nil || a.brainStore == nil || req.BrainWork == nil {
		return control.ErrorResponse("invalid_brain_work", "Brain Work is required.")
	}
	item, err := a.brainStore.CreateWorkIn(*req.BrainWork, req.Thing)
	if err != nil {
		return brainWorkControlError(err)
	}
	return control.Response{OK: true, BrainWork: &item}
}

func (a *controlApp) handleBrainWorkUpdate(req control.Request) control.Response {
	if a == nil || a.brainStore == nil || req.BrainWork == nil {
		return control.ErrorResponse("invalid_brain_work", "Brain Work update is required.")
	}
	source := req.BrainWork
	update := brain.WorkUpdate{}
	for _, field := range req.WorkFields {
		switch strings.TrimSpace(field) {
		case "title":
			update.Title = &source.Title
		case "objective":
			update.Objective = &source.Objective
		case "status":
			update.Status = &source.Status
		case "attempt_session_id":
			update.AttemptSessionID = &source.AttemptSessionID
		case "completion_policy":
			update.CompletionPolicy = &source.CompletionPolicy
		case "done_criteria_ref":
			update.DoneCriteriaRef = &source.DoneCriteriaRef
		case "next_action":
			update.NextAction = &source.NextAction
		case "wait_for":
			update.WaitFor = &source.WaitFor
		case "wait_until":
			if req.WorkWaitUntil == nil {
				return control.ErrorResponse("invalid_brain_work", "wait_until needs a time.")
			}
			until := *req.WorkWaitUntil
			update.WaitUntil = &until
		case "context_ref":
			update.ContextRef = &source.ContextRef
		case "question":
			update.Question = &source.Question
		case "choices":
			update.Choices = &source.Choices
		case "recommended":
			update.Recommended = &source.Recommended
		default:
			return control.ErrorResponse("invalid_brain_work", "Unknown Brain Work field: "+field)
		}
	}
	if len(req.WorkFields) == 0 {
		return control.ErrorResponse("invalid_brain_work", "At least one Brain Work field is required.")
	}
	if a.brainService == nil {
		return control.ErrorResponse("brain_unavailable", "Brain Work decision service is not configured.")
	}
	item, err := a.brainService.BrainUpdateWork(strings.TrimSpace(req.WorkID), update)
	if err != nil {
		if errors.Is(err, brain.ErrWorkCleanupPending) {
			response := brainWorkControlError(err)
			response.BrainWork = &item
			return response
		}
		return brainWorkControlError(err)
	}
	response := control.Response{OK: true, BrainWork: &item}
	if notice := firstNonEmpty(waitNothingAskedNotice(item, update), a.thingLeftNotice(item)); notice != "" {
		response.Context = map[string]string{"notice": notice}
	}
	return response
}

// waitNothingAskedNotice tells Brain, as it parks a Work with nothing asked
// and nothing named to wait on, that the person is not asked: only a question reaches Needs
// you (owner 2026-11-19), so the Work shows as a quiet wait.
func waitNothingAskedNotice(item brain.Work, update brain.WorkUpdate) string {
	if update.Status == nil && update.WaitFor == nil {
		return ""
	}
	if item.Status == brain.WorkDone || item.Status == brain.WorkCancelled || strings.TrimSpace(item.Question) != "" {
		return ""
	}
	if item.Wake == nil || item.Wake.Kind != brain.WorkWakeNamed {
		return ""
	}
	// A wait Brain names (-wait-for a Mac, a PR head) is its own: nothing to say.
	if ref := strings.TrimSpace(item.Wake.Ref); ref != "" && ref != "operator:"+item.ID {
		return ""
	}
	return fmt.Sprintf("The person is not asked anything: this Work shows as Waiting, never Needs you. To ask them, run mewla brain work update -id %s -question \"<one line>\" -choice \"<a>\" -choice \"<b>\" -recommend \"<your pick>\".", item.ID)
}

func (a *controlApp) handleBrainWorkClose(req control.Request) control.Response {
	if a == nil || a.brainService == nil {
		return control.ErrorResponse("brain_unavailable", "Brain Work terminalization is not configured.")
	}
	// Brain closes what it just checked: no revision means the current one.
	revision := uint64(0)
	if req.Revision > 0 {
		revision = uint64(req.Revision)
	} else if a.brainStore != nil {
		current, err := a.brainStore.Work(strings.TrimSpace(req.WorkID))
		if err != nil {
			return brainWorkControlError(err)
		}
		revision = current.Revision
	}
	if revision == 0 {
		return control.ErrorResponse("invalid_brain_work", "A positive expected Work revision is required.")
	}
	item, err := a.brainService.CloseWork(brain.WorkCloseRequest{
		WorkID: strings.TrimSpace(req.WorkID), ExpectedRevision: revision,
		Status: brain.WorkStatus(strings.TrimSpace(req.Status)),
		Actor:  strings.TrimSpace(req.Actor), Reason: strings.TrimSpace(req.Reason),
	})
	if err != nil {
		if errors.Is(err, brain.ErrWorkCleanupPending) {
			response := brainWorkControlError(err)
			response.BrainWork = &item
			return response
		}
		return brainWorkControlError(err)
	}
	response := control.Response{OK: true, BrainWork: &item, Confirmation: "Brain Work closed under audited operator authority."}
	if notice := a.thingLeftNotice(item); notice != "" {
		response.Context = map[string]string{"notice": notice}
	}
	return response
}

// thingLeftNotice tells Brain, as it closes the last open Work of a thing of
// several, that the thing itself is still open.
func (a *controlApp) thingLeftNotice(item brain.Work) string {
	if a.brainStore == nil || item.Status != brain.WorkDone && item.Status != brain.WorkCancelled {
		return ""
	}
	thing, ok := a.brainStore.ThingLeftOpenBy(item.ID)
	if !ok {
		return ""
	}
	return fmt.Sprintf("That was the last open Work of %q (%s). Finished: mewla brain thing close -id %s. Not yet: spawn its next Work with -thing %s.", thing.Name, thing.ID, thing.ID, thing.ID)
}

// handleBrainWorkShownSet sets the person's title, project or thing for a
// Work's row (Name is the field, Text the value; empty hands it back).
func (a *controlApp) handleBrainWorkShownSet(req control.Request) control.Response {
	if a == nil || a.brainService == nil {
		return control.ErrorResponse("brain_unavailable", "Brain is not configured.")
	}
	item, err := a.brainService.SetWorkShown(req.WorkID, brain.ShownField(strings.TrimSpace(req.Name)), req.Text)
	if err != nil {
		if errors.Is(err, brain.ErrShownField) {
			return control.ErrorResponse("invalid_brain_work_shown", err.Error())
		}
		return brainWorkControlError(err)
	}
	return control.Response{OK: true, BrainWork: &item, Confirmation: "Set as the person's own: the judge keeps it."}
}

func (a *controlApp) handleBrainWorkEvent(req control.Request) control.Response {
	if a == nil || a.brainService == nil || req.BrainWorkEvent == nil {
		return control.ErrorResponse("brain_unavailable", "Brain Work event routing is not configured.")
	}
	if req.BrainWorkEvent.Actionable {
		// Actionable means delivered: the event opens its Work's Review and
		// wakes Brain, or the request fails and says why. A plain append
		// would be recorded and never delivered.
		event, err := a.brainService.DeliverWorkEvent(*req.BrainWorkEvent)
		if err != nil {
			response := brainWorkControlError(err)
			if event.ID != "" {
				response.BrainWorkEvent = &event
			}
			return response
		}
		return control.Response{OK: true, BrainWorkEvent: &event, Confirmation: "Delivered: Brain is woken for this Work with the event."}
	}
	event, created, err := a.brainService.AppendWorkEvent(*req.BrainWorkEvent)
	if err != nil {
		return brainWorkControlError(err)
	}
	response := control.Response{OK: true, BrainWorkEvent: &event, Confirmation: "Recorded as history; Brain is not woken (pass -actionable to deliver it)."}
	if !created {
		response.Confirmation = "Duplicate event already recorded."
	}
	return response
}

// handleBrainWorkEventResolve closes held review leases explicitly and
// actor-recorded (C.2.6, Work-scoped): mark_delivered, discard, or
// user-authorized replay. Automatic or time-based resolution is prohibited.
func (a *controlApp) handleBrainWorkEventResolve(req control.Request) control.Response {
	if a == nil || a.brainStore == nil {
		return control.ErrorResponse("brain_unavailable", "Brain Work is not configured.")
	}
	workID := strings.TrimSpace(req.WorkID)
	action := strings.TrimSpace(req.Operation)
	actor := strings.TrimSpace(req.Actor)
	reason := strings.TrimSpace(req.Reason)
	if workID == "" {
		return control.ErrorResponse("invalid_brain_work_event_resolution", "work_id is required")
	}
	switch action {
	case "mark_delivered":
		if _, _, err := a.brainStore.ResolveReviewLease(workID, brain.ReviewLeaseMarkDelivered, actor, reason); err != nil {
			return brainWorkControlError(err)
		}
		return control.Response{OK: true, Confirmation: "Held review lease marked delivered."}
	case "discard":
		if _, _, err := a.brainStore.ResolveReviewLease(workID, brain.ReviewLeaseDiscard, actor, reason); err != nil {
			return brainWorkControlError(err)
		}
		return control.Response{OK: true, Confirmation: "Held review lease discarded."}
	case "replay":
		_, _, err := a.brainStore.ResolveReviewLease(workID, brain.ReviewLeaseReplay, actor, reason)
		if err != nil {
			return brainWorkControlError(err)
		}
		return control.Response{OK: true, Confirmation: "Review lease replayed under the same audited action identity."}
	default:
		return control.ErrorResponse("invalid_brain_work_event_resolution",
			"resolution action must be mark_delivered, discard, or replay")
	}
}

func brainWorkControlError(err error) control.Response {
	code := "brain_work_failed"
	switch {
	case errors.Is(err, brain.ErrWorkCleanupPending):
		code = "brain_work_cleanup_pending"
	case errors.Is(err, brain.ErrWorkNotFound):
		code = "brain_work_not_found"
	case errors.Is(err, brain.ErrWorkConflict):
		code = "conflict"
	case errors.Is(err, brain.ErrWorkAttemptConflict):
		code = "conflict"
	case errors.Is(err, brain.ErrThingRequired):
		code = "thing_required"
	case errors.Is(err, brain.ErrThingKept):
		code = "thing_kept"
	case errors.Is(err, brain.ErrThingNotFound):
		code = "thing_not_found"
	case errors.Is(err, brain.ErrThingByPerson):
		code = "thing_set_by_person"
	case errors.Is(err, brain.ErrThingOpen):
		code = "thing_open"
	case errors.Is(err, brain.ErrStandingWork):
		code = "trigger_work"
	case errors.Is(err, brain.ErrWorkRevisionConflict):
		code = "brain_work_revision_conflict"
	case errors.Is(err, brain.ErrWorkCloseConflict):
		code = "brain_work_close_conflict"
	case errors.Is(err, brain.ErrEventHandled):
		code = "brain_work_event_handled"
	case errors.Is(err, brain.ErrEventClaim):
		code = "brain_work_event_claim_conflict"
	case errors.Is(err, brain.ErrWorkEventNotDelivered):
		code = "brain_work_event_not_delivered"
	}
	return control.ErrorResponse(code, err.Error())
}

// inputConfirmation labels an accepted input as "submitted" unless the
// submission was correlated with an exact provider-native admission. Delegated
// transport success never claims provider confirmation it did not observe.
func inputConfirmation(result watcher.InputResult) string {
	if result.Outcome == watcher.InputAccepted && !result.ProviderConfirmed {
		return "submitted"
	}
	return string(result.Outcome)
}

func (a *controlApp) handleWorkerSend(req control.Request) control.Response {
	if a == nil || a.watcher == nil {
		return control.ErrorResponse("watcher_unavailable", "Worker watcher is not running.")
	}
	workerID := strings.TrimSpace(req.WorkerID)
	if workerID == "" {
		return control.ErrorResponse("missing_worker_id", "Worker id is required.")
	}
	worker, ownershipErr := a.resolveOwnedWorker(workerID)
	if ownershipErr != nil {
		return control.ErrorResponse(workerOwnershipErrorCode(ownershipErr), ownershipErr.Error())
	}
	if worker != nil && !worker.Delegated && !worker.Hidden && !req.Force {
		return control.ErrorResponse("worker_not_delegated", "Refusing to send input to a session that was not created as a Brain delegated Mewla Worker. Use --force only when you intentionally want to control this external session.")
	}
	if command := strings.TrimSpace(req.ProviderCommand); command != "" {
		return a.sendProviderCommand(workerID, worker, command, req)
	}
	payload := req.Text
	if strings.TrimSpace(payload) == "" && !req.Submit {
		return control.ErrorResponse("missing_text", "Text is required.")
	}
	if worker != nil && !a.watcher.HasSession(workerID) {
		return control.ErrorResponse("worker_session_unavailable", "Worker is listed but its Session is no longer available. Refresh the worker list and spawn a new session if needed.")
	}
	if open := a.openPrompt(workerID, worker); open != nil {
		return control.ErrorResponse("prompt_open", fmt.Sprintf("%s is waiting on prompt %s; answer it with: %s", workerID, open.ID, watcher.AnswerCommand(workerID, open)))
	}
	if a.settleModels != nil && req.Submit {
		a.settleModels(workerID)
	}
	if strings.TrimSpace(req.WorkID) != "" {
		if !req.Submit || strings.TrimSpace(payload) == "" {
			return control.ErrorResponse("missing_text", "Work input requires submitted prompt text.")
		}
		turnID := "turn:" + uuid.NewString()
		result, err := a.watcher.SubmitDelegatedWorkInput(workerID, watcher.DelegatedLifecyclePayload(payload, turnID), req.WorkID, turnID, "", "", time.Now().UTC())
		if err != nil {
			return control.ErrorResponse("send_failed", err.Error())
		}
		return control.Response{OK: result.Outcome == watcher.InputAccepted, TurnID: turnID, Confirmation: inputConfirmation(result)}
	}
	var sendErr error
	if req.Submit && worker != nil && payload != "" {
		_, sendErr = a.submitWorkerHandoff(workerID, worker.Command, payload, "", false)
	} else {
		if req.Submit {
			payload = ensureTrailingNewline(payload)
		}
		sendErr = a.watcher.SendInput(workerID, payload)
	}
	if sendErr != nil {
		return control.ErrorResponse("send_failed", sendErr.Error())
	}
	worker = a.watcher.GetWorker(workerID)
	if worker == nil {
		return control.Response{OK: true}
	}
	out := controlWorker(worker)
	return control.Response{OK: true, Worker: &out}
}

// openPrompt is the prompt a Worker's pane shows right now, if any. Text typed
// into it would answer it by accident, so input waits for an answer.
func (a *controlApp) openPrompt(workerID string, worker *classifier.Worker) *classifier.Prompt {
	if worker != nil && worker.Prompt != nil {
		return worker.Prompt
	}
	reader, ok := a.watcher.(interface {
		CurrentPrompt(string) (*classifier.Prompt, error)
	})
	if !ok {
		return nil
	}
	prompt, err := reader.CurrentPrompt(workerID)
	if err != nil {
		return nil
	}
	return prompt
}

// submitWorkerHandoff is the single control-plane owner for initial delegated
// prompts and confirmed follow-ups for every interactive provider. The watcher owns the
// paste-once/Enter-once provider transaction and the canonical Admitted
// ledger record (persisted before the submit queue runs); this owner rebinds
// the Session projection from the canonical turn. A new command may retry an
// unknown outcome with a new receipt.
func (a *controlApp) submitWorkerHandoff(workerID, command, payload, workID string, initial bool) (string, error) {
	handoffStartedAt := time.Now().UTC()
	turnID := "turn:" + uuid.NewString()
	// One prompt, one aggregate identity. Provider adapters may implement a
	// follow-up as in-place steering, but that transport detail cannot replace
	// the newly prepared Turn token with a previous prompt's identity.
	payload = watcher.DelegatedLifecyclePayload(payload, turnID)
	var result watcher.InputResult
	var err error
	if initial {
		result, err = a.watcher.SubmitDelegatedInputWhenReadyBudgeted(
			workerID, command, payload, workID, turnID, handoffStartedAt, delegatedInitialReadinessBudget,
		)
	} else {
		result, err = a.watcher.SubmitDelegatedInput(
			workerID, payload, turnID, handoffStartedAt,
		)
	}
	if err != nil {
		if initial {
			a.recordSubmissionFailure(workerID, err.Error(), watcher.InputOutcomeFromError(err))
		}
		return turnID, err
	}
	if result.Outcome != watcher.InputAccepted {
		return turnID, fmt.Errorf("delegated input was not authoritatively accepted")
	}
	if strings.TrimSpace(result.TurnID) != turnID {
		return turnID, fmt.Errorf(
			"delegated input accepted non-exact turn identity %q (want %q)",
			strings.TrimSpace(result.TurnID), turnID,
		)
	}
	if result.Duplicate {
		return turnID, nil
	}
	// Rebind the Session projection to the canonical turn: a reused Session
	// never inherits the previous turn's done state while its new provider
	// turn is live or admitted (the live OpenCode incident). A rebind failure is
	// non-fatal for the send (the watcher poll re-projects within one poll
	// interval) but must not be swallowed silently.
	if _, rebindErr := a.watcher.RebindDelegatedTurnProjection(workerID); rebindErr != nil {
		workLogger.Warn("projection rebind failed after accepted input", applog.Err(rebindErr), applog.Session(workerID))
	}
	return turnID, nil
}

// recordSubmissionFailure rebinds the Session projection from the canonical
// turn after an initial handoff failure. An ambiguous outcome fails closed
// against replay but never falsely terminalizes a still-live provider
// Session: the canonical turn stays Admitted and the projection stays
// running until provider correlation or liveness rules reconcile it (C.6).
func (a *controlApp) recordSubmissionFailure(workerID, summary string, outcome watcher.InputOutcome) {
	if a == nil || a.watcher == nil {
		return
	}
	_ = summary
	_ = outcome
	if _, rebindErr := a.watcher.RebindDelegatedTurnProjection(workerID); rebindErr != nil {
		workLogger.Warn("projection rebind failed after a submission failure", applog.Err(rebindErr), applog.Session(workerID))
	}
}

func (a *controlApp) handleWorkerCapture(req control.Request) control.Response {
	if a == nil || a.watcher == nil {
		return control.ErrorResponse("watcher_unavailable", "Worker watcher is not running.")
	}
	workerID := strings.TrimSpace(req.WorkerID)
	if workerID == "" {
		return control.ErrorResponse("missing_worker_id", "Worker id is required.")
	}
	if _, ownershipErr := a.resolveOwnedWorker(workerID); ownershipErr != nil {
		return control.ErrorResponse(workerOwnershipErrorCode(ownershipErr), ownershipErr.Error())
	}
	if worker := a.watcher.GetWorker(workerID); worker != nil && !a.watcher.HasSession(workerID) {
		return control.ErrorResponse("worker_session_unavailable", "Worker is listed but its Session is no longer available. Refresh the worker list and spawn a new session if needed.")
	}
	text, err := a.watcher.CapturePaneContent(workerID)
	if err != nil {
		return control.ErrorResponse("capture_failed", err.Error())
	}
	text = work.CleanCodexDisplayText(text)
	worker := a.watcher.GetWorker(workerID)
	if worker == nil {
		return control.Response{OK: true, Text: text}
	}
	out := controlWorker(worker)
	return control.Response{OK: true, Text: text, Worker: &out}
}

func (a *controlApp) handleWorkerStatus(req control.Request) control.Response {
	if a == nil || a.watcher == nil {
		return control.ErrorResponse("watcher_unavailable", "Worker watcher is not running.")
	}
	workerID := strings.TrimSpace(req.WorkerID)
	if workerID == "" {
		return control.ErrorResponse("missing_worker_id", "Worker id is required.")
	}
	worker, ownershipErr := a.resolveOwnedWorker(workerID)
	if worker == nil && ownershipErr == nil && a.awaitInventory() {
		worker, ownershipErr = a.resolveOwnedWorker(workerID)
	}
	if ownershipErr != nil {
		// ResolveOwnedGeneration has already durably deprojected a live
		// canonical turn before this rejection. Re-read the named recoverable
		// projection so status never reports the cached Running state.
		if projected := a.watcher.GetWorker(workerID); projected != nil {
			out := controlWorker(projected)
			return control.Response{OK: true, Worker: &out, Confirmation: ownershipErr.Error()}
		}
		return control.ErrorResponse(workerOwnershipErrorCode(ownershipErr), ownershipErr.Error())
	}
	if worker == nil {
		return control.ErrorResponse("worker_not_found", "Worker session was not found.")
	}
	out := controlWorker(worker)
	return control.Response{OK: true, Worker: &out}
}

func workerOwnershipErrorCode(err error) string {
	if errors.Is(err, watcher.ErrOwnershipProbeUnavailable) {
		return "worker_control_unavailable"
	}
	if errors.Is(err, watcher.ErrSessionReclaimed) {
		return "worker_session_reclaimed"
	}
	return "worker_ownership_lost"
}

func (a *controlApp) resolveOwnedWorker(workerID string) (*classifier.Worker, error) {
	if a == nil || a.watcher == nil {
		return nil, fmt.Errorf("Worker watcher is not running")
	}
	worker := a.watcher.GetWorker(workerID)
	if worker == nil {
		// A Session Mewla closed after its Work was completed is no longer
		// listed; say that, instead of letting raw input fail on it.
		if reclaimed, ok := a.watcher.(interface{ SessionReclaimed(string) bool }); ok && reclaimed.SessionReclaimed(workerID) {
			return nil, fmt.Errorf("%w: %s", watcher.ErrSessionReclaimed, workerID)
		}
		return nil, nil
	}
	if _, err := a.watcher.ResolveDelegatedControl(workerID); err != nil {
		return a.watcher.GetWorker(workerID), err
	}
	return a.watcher.GetWorker(workerID), nil
}

func (a *controlApp) handleWorkerProgress(req control.Request) control.Response {
	if a == nil || a.watcher == nil {
		return control.ErrorResponse("watcher_unavailable", "Worker watcher is not running.")
	}
	workerID := strings.TrimSpace(req.WorkerID)
	if workerID == "" {
		return control.ErrorResponse("missing_worker_id", "Worker id is required.")
	}
	if worker := a.watcher.GetWorker(workerID); worker == nil && (!a.awaitInventory() || a.watcher.GetWorker(workerID) == nil) {
		return control.ErrorResponse("worker_not_found", "Worker session was not found.")
	}
	progress, err := classifier.ValidateProgress(classifier.WorkerProgress{
		TurnID:          req.TurnID,
		Status:          req.Status,
		Phase:           req.Phase,
		Attention:       req.Attention,
		Summary:         req.Summary,
		TaskClass:       req.TaskClass,
		EventKind:       req.EventKind,
		DetailsJSON:     req.DetailsJSON,
		LeaseSeconds:    req.LeaseSeconds,
		ProgressEventID: req.ProgressEventID,
	})
	if err != nil {
		return control.ErrorResponse("invalid_progress", err.Error())
	}
	worker, notice, err := a.watcher.ReportWorkerProgress(workerID, progress)
	if err != nil {
		return control.ErrorResponse("progress_failed", err.Error())
	}
	out := controlWorker(worker)
	return control.Response{OK: true, Worker: &out, Confirmation: notice, LeaseCapped: progress.LeaseCapped}
}

func (a *controlApp) handleWorkerClose(req control.Request) control.Response {
	if a == nil || a.watcher == nil {
		return control.ErrorResponse("watcher_unavailable", "Worker watcher is not running.")
	}
	workerID := strings.TrimSpace(req.WorkerID)
	if workerID == "" {
		return control.ErrorResponse("missing_worker_id", "Worker id is required.")
	}
	worker := a.watcher.GetWorker(workerID)
	if worker != nil && !worker.Delegated && !worker.Hidden && !req.Force {
		return control.ErrorResponse("worker_not_delegated", "Refusing to close a session that was not created as a Brain delegated Mewla Worker. Use --force only when you intentionally want to close this external session.")
	}
	requiresForce := worker != nil && !req.Force && closeRequiresForce(worker)
	if worker != nil && !req.Force && a.brainStore != nil {
		if turn, hasTurn, turnErr := a.brainStore.Turn(workerID); turnErr == nil && hasTurn {
			requiresForce = canonicalCloseAdmission(turn, hasTurn)
		}
	}
	// A Session sitting idle at its prompt has nothing running, whatever its
	// last report said (a Worker that stopped without one, or a scheduled run
	// whose lease lapsed to unknown): closing it interrupts nothing.
	if requiresForce && a.watcher.SessionIdleAtPrompt(workerID) {
		requiresForce = false
	}
	// Nor does a Session its computer no longer has: a Worker on another
	// computer whose end was lost in a link drop stays listed as unknown, and
	// only a person's -force took it off the list (12-11: nine on Manjaro whose
	// Sessions on the Mac were long gone).
	if requiresForce {
		if presence, err := a.watcher.ProbeSession(workerID); err == nil && presence == watcher.SessionPresenceAbsent {
			requiresForce = false
		}
	}
	if requiresForce {
		return control.ErrorResponse("worker_running_requires_force", "Worker is still running or unresolved. Send it a cancellation request first, wait for done/failed/blocked, or close with force.")
	}
	var release func(string) (modelprofiles.PersistResult, error)
	if a.profiles != nil {
		release = a.profiles.ReleaseSession
	}
	teardown := modelprofiles.TeardownSession(workerID, a.watcher.KillSession, a.sessionLivenessProbe, release)
	if teardown.Err != nil {
		code := modelprofiles.ControlErrorCode(teardown.Err)
		if code == "" || code == modelprofiles.CodeProfilesUnavailable {
			code = "close_failed"
		}
		resp := control.ErrorResponse(code, teardown.Err.Error())
		if teardown.Persist.Applied {
			outcome, durable := modelprofiles.WirePersistFields(teardown.Persist)
			resp.PersistenceOutcome = control.PersistenceOutcome(outcome)
			resp.PersistenceDurable = durable
		}
		return resp
	}
	if a.brainStore != nil {
		if _, err := a.brainStore.ReconcileAbsentPreparedAdmissions("", func(id string) (bool, error) { return id == workerID, nil }); err != nil {
			return control.ErrorResponse("close_failed", fmt.Sprintf("Session closed but prepared admission release failed: %v", err))
		}
		if _, err := a.brainStore.ReleaseSessionAttempt(workerID, "session_closed"); err != nil {
			return control.ErrorResponse("close_failed", fmt.Sprintf("Session closed but Work owner release failed: %v", err))
		}
	}
	if worker == nil {
		return control.Response{OK: true}
	}
	out := controlWorker(worker)
	out.Status = string(classifier.StateRemoved)
	return control.Response{OK: true, Worker: &out}
}

func (a *controlApp) sessionLivenessProbe(sessionID string) (modelprofiles.SessionLiveness, error) {
	if a == nil || a.watcher == nil {
		return modelprofiles.SessionLivenessUnknown, fmt.Errorf("watcher unavailable")
	}
	presence, err := a.watcher.ProbeSession(sessionID)
	return mapWatcherSessionPresence(presence, err)
}

func mapWatcherSessionPresence(presence watcher.SessionPresence, err error) (modelprofiles.SessionLiveness, error) {
	if err != nil {
		return modelprofiles.SessionLivenessUnknown, err
	}
	switch presence {
	case watcher.SessionPresencePresent:
		return modelprofiles.SessionLivenessPresent, nil
	case watcher.SessionPresenceAbsent:
		return modelprofiles.SessionLivenessAbsent, nil
	default:
		return modelprofiles.SessionLivenessUnknown, nil
	}
}

func (a *controlApp) handleBrainExecutors() control.Response {
	executor, executors, resp := a.brainExecutorSnapshot()
	if !resp.OK || resp.Error != nil {
		return resp
	}
	return control.Response{
		OK:        true,
		Executor:  executor,
		Executors: executors,
	}
}

func (a *controlApp) handleBrainContext() control.Response {
	if a == nil || a.brainStore == nil {
		return control.ErrorResponse("brain_unavailable", "Brain workspace is not configured.")
	}
	// The daemon's own Service, which knows what only it was told (Watch's last 24 hours); a fresh one without it.
	service := a.brainService
	if service == nil {
		service = brain.NewService(a.brainStore, a.watcher, a.execs)
	}
	context, err := service.Context()
	if err != nil {
		return control.ErrorResponse("brain_context_failed", err.Error())
	}
	return control.Response{
		OK:      true,
		Context: context,
	}
}

func (a *controlApp) handleBrainPlaybooks() control.Response {
	if a == nil || a.brainStore == nil {
		return control.ErrorResponse("brain_unavailable", "Brain workspace is not configured.")
	}
	service := brain.NewService(a.brainStore, a.watcher, a.execs)
	catalog, err := service.PlaybookCatalog()
	if err != nil {
		return control.ErrorResponse("brain_playbooks_failed", err.Error())
	}
	return control.Response{
		OK:        true,
		Playbooks: catalog,
	}
}

func (a *controlApp) handleBrainGC() control.Response {
	if a == nil || a.brainStore == nil {
		return control.ErrorResponse("brain_unavailable", "Brain workspace is not configured.")
	}
	service := brain.NewService(a.brainStore, a.watcher, a.execs)
	report, err := service.Housekeeping()
	if err != nil {
		return control.ErrorResponse("brain_gc_failed", err.Error())
	}
	return control.Response{
		OK:           true,
		Housekeeping: report,
	}
}

// handleBrainBackfillHead plans, or applies by its plan id, the head repair
// of the current chat (mewla brain backfill-head). An apply that writes
// nothing is an error, with the reason.
func (a *controlApp) handleBrainBackfillHead(req control.Request) control.Response {
	if a == nil || a.brainService == nil {
		return control.ErrorResponse("brain_unavailable", "Brain workspace is not configured.")
	}
	ctx, cancel := context.WithTimeout(context.Background(), brainBackfillHeadTimeout)
	defer cancel()
	repair, err := a.brainService.RepairTranscriptHead(ctx, req.ID, req.Plan, req.Apply)
	if err != nil {
		return control.ErrorResponse("brain_backfill_head_failed", err.Error())
	}
	if req.Apply && !repair.Applied {
		return control.ErrorResponse("brain_backfill_head_refused", repair.Outcome)
	}
	return control.Response{OK: true, HeadRepair: &repair}
}

// brainBackfillHeadTimeout bounds one head read (32 MiB at most).
const brainBackfillHeadTimeout = 60 * time.Second

// handleBrainClaimEcho has a Brain admission claim one named stored echo row
// (mewla brain claim-echo): a dry run unless Apply.
func (a *controlApp) handleBrainClaimEcho(req control.Request) control.Response {
	if a == nil || a.brainStore == nil {
		return control.ErrorResponse("brain_unavailable", "Brain workspace is not configured.")
	}
	repair, err := a.brainStore.RepairStoredEcho(req.ID, req.EchoID, req.Apply)
	if err != nil {
		return control.ErrorResponse("brain_claim_echo_refused", err.Error())
	}
	return control.Response{OK: true, EchoRepair: &repair}
}

// handleBrainThing answers `mewla brain thing`: list, move, rename, close.
func (a *controlApp) handleBrainThing(req control.Request) control.Response {
	if a == nil || a.brainStore == nil {
		return control.ErrorResponse("brain_unavailable", "Brain workspace is not configured.")
	}
	var out any
	var err error
	switch req.Type {
	case "brain_thing_move":
		out, err = a.brainStore.MoveWork(req.WorkID, req.Thing, false)
	case "brain_thing_rename":
		out, err = a.brainStore.RenameThing(req.Thing.ID, req.Thing.Name, false)
	case "brain_thing_close":
		out, err = a.brainStore.CloseThing(req.Thing.ID)
	default:
		out, err = a.brainStore.ThingList()
	}
	if err != nil {
		return brainWorkControlError(err)
	}
	return control.Response{OK: true, Context: out}
}

func (a *controlApp) handleBrainSetExecutor(req control.Request) control.Response {
	if a == nil || a.brainStore == nil {
		return control.ErrorResponse("brain_unavailable", "Brain workspace is not configured.")
	}
	executorID := strings.TrimSpace(req.ExecutorID)
	if executorID == "" {
		return control.ErrorResponse("missing_executor", "Brain host executor is required.")
	}
	if locked := brainHostExecutorOverride(); locked != "" && locked != executorID {
		return control.ErrorResponse("brain_executor_locked_by_env", "A Brain host executor environment override is set; unset it before changing the host executor through mewla.")
	}
	if a.execs == nil {
		return control.ErrorResponse("executors_unavailable", "Executor config is not available.")
	}
	executor, ok := a.execs.WorkerExecutor(executorID)
	if !ok {
		return control.ErrorResponse("invalid_executor", fmt.Sprintf("Brain host executor %q is not configured.", executorID))
	}
	if a.watcher != nil {
		// The daemon's own Brain service: how a start failed is kept there,
		// and Chat shows it from there.
		service := a.brainService
		if service == nil {
			service = brain.NewService(a.brainStore, a.watcher, a.execs)
		}
		if err := setBrainHostExecutor(service, executor.ID, brainUseStartWait); err != nil {
			return control.ErrorResponse("set_executor_failed", err.Error())
		}
	} else {
		if err := a.brainStore.SetHostExecutorID(executor.ID); err != nil {
			return control.ErrorResponse("set_executor_failed", err.Error())
		}
	}
	return a.handleBrainExecutors()
}

// brainUseStartWait is how long `mewla brain use` waits for the new Host to
// answer, inside the CLI's 30-second control timeout: an agent takes seconds
// to open, and a Host still opening is not a failure.
var brainUseStartWait = 25 * time.Second

// setBrainHostExecutor moves Brain to executorID and waits for its Host to
// take its first message. An agent that ended at start fails, with how it
// ended; one still opening when the wait ends keeps opening in the daemon,
// as it does when a client chooses it.
func setBrainHostExecutor(service *brain.Service, executorID string, wait time.Duration) error {
	done := make(chan error, 1)
	go func() {
		deadline := time.Now().Add(wait)
		_, err := service.SetHostExecutor(executorID)
		for err != nil && !brain.HostExitedAtStart(err) && brainHostStartTransient(err) && time.Now().Add(2*time.Second).Before(deadline) {
			time.Sleep(2 * time.Second)
			// The daemon's own path: it reuses the Host just started and, if
			// its program ended, reports how instead of starting another.
			_, err = service.ReconcileHostContinuity()
		}
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil && !brain.HostExitedAtStart(err) && brainHostStartTransient(err) {
			brainLogger.Warn("the agent has not answered yet", applog.Err(err), slog.String("executor", executorID))
			return nil
		}
		return err
	case <-time.After(wait):
		brainLogger.Info("the agent is still opening", slog.String("executor", executorID), slog.Duration("waited", wait))
		return nil
	}
}

// brainHostStartTransient is an error a Host gives while its agent is still
// opening: input not ready, its process not yet the agent, a receipt from the
// try before.
func brainHostStartTransient(err error) bool {
	if errors.Is(err, watcher.ErrWorkerInputNotReady) || errors.Is(err, watcher.ErrOwnershipProbeUnavailable) || errors.Is(err, watcher.ErrUnownedSession) {
		return true
	}
	text := err.Error()
	for _, transient := range []string{"target provider process identity changed", "receipt already belongs to different input", "target provider could not be proven", "agent input not ready"} {
		if strings.Contains(text, transient) {
			return true
		}
	}
	return false
}

func (a *controlApp) brainExecutorSnapshot() (*control.Executor, []control.Executor, control.Response) {
	if a == nil || a.brainStore == nil {
		return nil, nil, control.ErrorResponse("brain_unavailable", "Brain workspace is not configured.")
	}
	if a.execs == nil {
		return nil, nil, control.ErrorResponse("executors_unavailable", "Executor config is not available.")
	}
	current, ok := a.currentBrainExecutor()
	if !ok {
		return nil, nil, control.ErrorResponse("executor_unavailable", "No Brain host executors are configured.")
	}
	executors := a.execs.WorkerExecutors()
	out := make([]control.Executor, 0, len(executors))
	for _, executor := range executors {
		executor.Host = executor.ID == current.ID
		out = append(out, controlExecutor(executor))
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Host != out[j].Host {
			return out[i].Host
		}
		return out[i].ID < out[j].ID
	})
	current.Host = true
	converted := controlExecutor(current)
	return &converted, out, control.Response{OK: true}
}

func (a *controlApp) currentBrainExecutor() (work.WorkerExecutor, bool) {
	if a == nil || a.execs == nil {
		return work.WorkerExecutor{}, false
	}
	if preferred := brainHostExecutorOverride(); preferred != "" {
		return a.execs.WorkerExecutor(preferred)
	}
	if a.brainStore != nil {
		if hostSession, err := a.brainStore.HostSession(); err == nil {
			if executorID := strings.TrimSpace(hostSession.ExecutorID); executorID != "" {
				return a.execs.WorkerExecutor(executorID)
			}
		}
	}
	return a.execs.WorkerExecutor("codex")
}

// spawnProfileClientHint derives the canonical Model Profiles client executor
// (codex|claude) from the configured CLI identity. req.Executor remains the
// process/executor selection; aliases must not be passed as PrepareLaunch IDs.
func (a *controlApp) spawnProfileClientHint(req control.Request, command string) string {
	name := strings.TrimSpace(req.ExecutorID)
	if name == "" {
		name = strings.TrimSpace(req.Executor)
	}
	if a != nil && a.execs != nil && name != "" {
		if ae, ok := a.execs.WorkerExecutor(name); ok {
			return ae.ProfileClientExecutor()
		}
	}
	return work.ProfileClientExecutor(name, command)
}

// spawnExecutorID is the catalog executor a spawn names, if it names one.
func (a *controlApp) spawnExecutorID(req control.Request) string {
	if a == nil || a.execs == nil {
		return ""
	}
	for _, name := range []string{req.ExecutorID, req.Executor} {
		if name = strings.TrimSpace(name); name != "" {
			if _, ok := a.execs.ByName[name]; ok {
				return name
			}
		}
	}
	return ""
}

func (a *controlApp) resolveSpawnCommand(req control.Request) (string, error) {
	if a == nil || a.execs == nil {
		if req.Command != "" {
			if req.Hidden {
				return req.Command, nil
			}
			return work.PrepareDelegatedCommand(work.InferWorkerProvider(req.Command), req.Command)
		}
		name := strings.TrimSpace(req.Executor)
		if name == "" {
			name = "codex"
		}
		if req.Hidden {
			return name, nil
		}
		return work.PrepareDelegatedCommand(work.InferWorkerProvider(name), name)
	}
	executor := strings.TrimSpace(req.Executor)
	if executor == "" && strings.TrimSpace(req.Command) == "" {
		// Brain names the executor for every delegated launch. Other callers
		// get the executor the user runs Brain on, never a configured default.
		host, ok := a.currentBrainExecutor()
		if !ok {
			return "", fmt.Errorf("%w: pass -executor", work.ErrUnknownExecutor)
		}
		executor = host.ID
	}
	return a.execs.ResolveWorkerCommand(executor, req.Command, req.ModelID, req.ReasoningEffort, !req.Hidden)
}

func brainHostExecutorOverride() string { return brain.HostExecutorOverride() }

func visibleControlWorkers(workers []*classifier.Worker) []control.Worker {
	out := make([]control.Worker, 0, len(workers))
	for _, worker := range workers {
		if worker == nil || worker.Hidden {
			continue
		}
		out = append(out, controlWorker(worker))
	}
	return out
}

func controlWorker(worker *classifier.Worker) control.Worker {
	if worker == nil {
		return control.Worker{}
	}
	var lastSeenAt *time.Time
	if !worker.LastSeenAt.IsZero() {
		value := worker.LastSeenAt
		lastSeenAt = &value
	}
	promptID := ""
	if worker.Prompt != nil {
		promptID = worker.Prompt.ID
	}
	return control.Worker{
		PromptID:            promptID,
		PromptUnidentified:  worker.PromptUnidentified,
		ID:                  worker.ID,
		Name:                worker.Name,
		Status:              string(worker.State),
		Summary:             worker.BrainSummary(),
		Phase:               worker.Phase,
		Attention:           worker.Attention,
		TaskClass:           worker.TaskClass,
		EventKind:           worker.EventKind,
		DetailsJSON:         worker.DetailsJSON,
		NeedsAttention:      worker.NeedsAttention,
		LastProgressAt:      worker.LastProgressAt,
		ExpectedNextCheckAt: worker.ExpectedNextCheckAt,
		AsleepUntil:         worker.AsleepUntil,
		Handed:              worker.Handed,
		LeaseSeconds:        worker.LeaseSeconds,
		Cwd:                 worker.Cwd,
		Command:             work.ShownCommand(worker.Command),
		ExecutorID:          worker.ExecutorID,
		UpdatedAt:           worker.UpdatedAt,
		LastSeenAt:          lastSeenAt,
		Hidden:              worker.Hidden,
		Delegated:           worker.Delegated,
		Computer:            worker.Computer,
		LentTo:              worker.LentTo,
		ComputerQuietSince:  worker.ComputerQuietSince,
		ComputerID:          worker.ComputerID,
		LentID:              worker.LentID,
	}
}

func controlExecutor(executor work.WorkerExecutor) control.Executor {
	return control.Executor{
		ID:       executor.ID,
		Name:     executor.Name,
		Provider: executor.Provider,
		Command:  executor.Command,
		Capabilities: control.ExecutorCapabilities{
			InteractiveTTY:   executor.Capabilities.InteractiveTTY,
			StructuredEvents: executor.Capabilities.StructuredEvents,
		},
		Host: executor.Host,
	}
}

func spawnPrompt(req control.Request) (string, error) {
	prompt := strings.TrimSpace(req.Prompt)
	promptFile := strings.TrimSpace(req.PromptFile)
	if promptFile != "" {
		raw, err := os.ReadFile(promptFile)
		if err != nil {
			return "", fmt.Errorf("read prompt file: %w", err)
		}
		filePrompt := strings.TrimSpace(string(raw))
		switch {
		case prompt == "":
			prompt = filePrompt
		case filePrompt != "":
			prompt = strings.TrimSpace(prompt + "\n\n" + filePrompt)
		}
	}
	protocol := lifecycleProtocol(req.Profile)
	if strings.TrimSpace(req.ReasoningEffort) == codexPersistentEffort {
		protocol += "\n" + persistentProtocol
	}
	if prompt == "" {
		return protocol, nil
	}
	return strings.TrimSpace(prompt + "\n\n" + protocol), nil
}

func progressEnvForStateDir(stateDir string) map[string]string {
	env := map[string]string{
		"MEWLA_WORKER_PROGRESS_CMD": watcher.ExecutablePath(),
	}
	if worktreeRoot, err := work.DefaultWorktreeRoot(); err == nil {
		env["MEWLA_WORKTREE_ROOT"] = worktreeRoot
	}
	if stateDir = strings.TrimSpace(stateDir); stateDir != "" {
		env["MEWLA_STATE_DIR"] = stateDir
	}
	return env
}

func closeRequiresForce(worker *classifier.Worker) bool {
	if worker == nil || !worker.Delegated || worker.Hidden {
		return false
	}
	switch worker.State {
	case classifier.StateDone, classifier.StateFailed, classifier.StateBlocked:
		return false
	default:
		return true
	}
}

// canonicalCloseAdmission implements C.2.5 for canonical-turn sessions: close
// is admitted when the canonical ledger status is terminal (Done/Failed/
// Unknown); force is required otherwise. This is the same canonical row that
// capture and list project, so the lifecycle-close split (capture=done vs
// close=requires_force) cannot recur.
func canonicalCloseAdmission(turn watcher.TurnSnapshot, hasTurn bool) bool {
	if !hasTurn {
		return true
	}
	switch turn.Status {
	case watcher.TurnDone, watcher.TurnFailed, watcher.TurnUnknown:
		return false
	default:
		return true
	}
}

// persistentProtocol is what a Worker in Codex's Persistent mode is told
// beside the lifecycle: nobody starts its next step, so where it stops is the
// brief's to say and its own to keep.
const persistentProtocol = `Persistent mode: you go on by yourself, sleeping between looks, until the brief's end condition is met or one of its limits is reached; without either in the brief, ask Brain for them first. Do nothing beyond the brief without a word to Brain. Report progress when something really changed, not at every look; sleep as long as you need, a quiet Worker is healthy. When the end condition is met, report done and end the turn: Mewla takes you out of Persistent mode then.`

func lifecycleProtocol(profile string) string {
	return strings.TrimSpace(fmt.Sprintf(brain.WorkerProtocolHeading+`
Profile: %s.
You are the delegated Worker: execute the assigned work directly. Brain workspace role/delegation instructions apply to Brain, not this Worker Session.
Complete the objective and acceptance criteria. Ask Brain only for a material decision or missing authority; otherwise keep going.
Edit the supplied repository and cwd directly; preserve unrelated changes. Use a worktree under $MEWLA_WORKTREE_ROOT only for an explicit request, concrete conflicting edits or a necessary isolation reason, and state the reason; concurrent Workers do not necessarily conflict. Worktree work is delivered only once integrated into the owning repository as requested; a branch or passing tests alone are not delivery.
Scratch goes in TMPDIR; it and all this Session starts end with it. Shared caches: $MEWLA_CACHE_DIR; to keep a path: mewla gc keep PATH --until DATE --why WHY. Reuse named resources, report resource limits rather than bypassing them, and stop children you no longer need; what this Session holds: mewla gc status.
Return the report in the Worker result. Persist it only where the brief names a path; Brain reports go in the Brain worklog/, never in the project repository.
A file path named in a reply opens in Mewla with one tap, on the phone too, from any computer (HTML as a page, images, PDF, text, a folder's index.html): name its full path; nothing needs sending elsewhere.
Run risk-proportionate checks and the required repository gates; rerun only after edits, failures or open concerns, and report what stays unverified.
Shared tools: mewla connections --help; your own email address: mewla mail --help.
Progress: run "$MEWLA_WORKER_PROGRESS_CMD" worker progress with the turn contract's --turn-id at phase changes, long steps, blockers and completion; MEWLA_WORKER_ID identifies this Session. It is a check-in: continue without waiting for a reply.
  --status running|done|failed|blocked --phase starting|reading|planning|working|verifying|reporting --attention none|done|blocked|failed|user_input|stale --summary "<result>"
  optional: --event-kind progress|invariant|artifact|risk|needs_judgment|verification|done --details-json '<evidence>' --lease <seconds> (running status lapses to unknown after the lease; renew it during long quiet steps)
Use --attention user_input only for a decision for Brain, and --status done --attention done only after acceptance and feasible verification. A refusal that blocks you is blocked, not done.`, normalizeWorkerProfile(profile)))
}

func normalizeWorkerProfile(profile string) string {
	switch strings.TrimSpace(profile) {
	case "quick", "research", "implementation", "long_running":
		return strings.TrimSpace(profile)
	default:
		return "implementation"
	}
}

func defaultWorkerName(executor, command string) string {
	if executor := strings.TrimSpace(executor); executor != "" {
		return executor
	}
	fields := strings.Fields(strings.TrimSpace(command))
	if len(fields) == 0 {
		return "Worker"
	}
	return fields[0]
}

func ensureTrailingNewline(value string) string {
	if strings.HasSuffix(value, "\n") || strings.HasSuffix(value, "\r") {
		return value
	}
	return value + "\n"
}

func mergeControlEnv(base, overlay map[string]string) map[string]string {
	if len(overlay) == 0 {
		return base
	}
	out := map[string]string{}
	for k, v := range base {
		out[k] = v
	}
	for k, v := range overlay {
		out[k] = v
	}
	return out
}

func (a *controlApp) handleProviderList() control.Response {
	if a == nil || a.profiles == nil {
		return control.ErrorResponse(modelprofiles.CodeProfilesUnavailable, "Providers are not available.")
	}
	proj, err := a.profiles.ProjectProviders()
	if err != nil {
		return control.ErrorResponse(modelprofiles.ControlErrorCode(err), err.Error())
	}
	return control.Response{OK: true, Providers: &proj}
}

func (a *controlApp) handleProviderUpsert(req control.Request) control.Response {
	if a == nil || a.profiles == nil {
		return control.ErrorResponse(modelprofiles.CodeProfilesUnavailable, "Providers are not available.")
	}
	if req.ProviderConnection == nil {
		return control.ErrorResponse(modelprofiles.CodeProfileInvalid, "provider_connection is required")
	}
	create := strings.EqualFold(strings.TrimSpace(req.Operation), "create")
	if !create && req.ProviderConnection.ID != "" {
		if _, err := a.profiles.GetProfile(req.ProviderConnection.ID); errors.Is(err, modelprofiles.ErrNotFound) {
			create = true
		}
	}
	apiKey := strings.TrimSpace(req.Credential)
	req.Credential = ""
	proj, err := a.profiles.UpsertProviderConnection(*req.ProviderConnection, apiKey, req.Revision, create)
	apiKey = ""
	return a.providersMutationResponse(proj, err)
}

func (a *controlApp) handleProviderDelete(req control.Request) control.Response {
	if a == nil || a.profiles == nil {
		return control.ErrorResponse(modelprofiles.CodeProfilesUnavailable, "Providers are not available.")
	}
	id := strings.TrimSpace(req.ConnectionID)
	if id == "" {
		id = strings.TrimSpace(req.ProfileID)
	}
	if id == "" {
		id = strings.TrimSpace(req.ID)
	}
	proj, err := a.profiles.DeleteProviderConnection(id, req.Revision)
	return a.providersMutationResponse(proj, err)
}

func (a *controlApp) handleProviderSetConnection(req control.Request) control.Response {
	if a == nil || a.profiles == nil {
		return control.ErrorResponse(modelprofiles.CodeProfilesUnavailable, "Providers are not available.")
	}
	executorID := strings.TrimSpace(req.Client)
	if executorID == "" {
		executorID = strings.TrimSpace(req.ExecutorID)
	}
	if executorID == "" {
		executorID = strings.TrimSpace(req.Executor)
	}
	if executorID == "" {
		executorID = strings.TrimSpace(req.Executor)
	}
	connectionID := strings.TrimSpace(req.ConnectionID)
	if connectionID == "" {
		connectionID = strings.TrimSpace(req.ProfileID)
	}
	if strings.TrimSpace(req.ModelID) != "" {
		return control.ErrorResponse(modelprofiles.CodeProfileInvalid, "connection selection payload must not include a model")
	}
	proj, err := a.profiles.SetProviderConnection(executorID, connectionID, req.Revision)
	return a.providersMutationResponse(proj, err)
}

func (a *controlApp) handleProviderSwitch(req control.Request) control.Response {
	if a == nil || a.profiles == nil {
		return control.ErrorResponse(modelprofiles.CodeProfilesUnavailable, "Providers are not available.")
	}
	executorID := strings.TrimSpace(req.Client)
	if executorID == "" {
		executorID = strings.TrimSpace(req.ExecutorID)
	}
	if executorID == "" {
		executorID = strings.TrimSpace(req.Executor)
	}
	connectionID := strings.TrimSpace(req.ConnectionID)
	if connectionID == "" {
		connectionID = strings.TrimSpace(req.ProfileID)
	}
	proj, err := a.profiles.SwitchProvider(executorID, connectionID, req.Revision)
	return a.providersMutationResponse(proj, err)
}

// handleProviderSetModels persists the client-side model support allowlist of
// one connection (provider_set_models). The gateway never owns a default
// model: this write only decides which discovered models the client exposes.
func (a *controlApp) handleProviderSetModels(req control.Request) control.Response {
	if a == nil || a.profiles == nil {
		return control.ErrorResponse(modelprofiles.CodeProfilesUnavailable, "Providers are not available.")
	}
	id := strings.TrimSpace(req.ConnectionID)
	if id == "" {
		id = strings.TrimSpace(req.ProfileID)
	}
	if id == "" {
		return control.ErrorResponse(modelprofiles.CodeProfileInvalid, "connection_id is required")
	}
	proj, persist, err := a.profiles.SetProviderModelSupport(id, req.ModelIDs)
	if !persist.Applied {
		return control.ErrorResponse(modelprofiles.ControlErrorCode(err), err.Error())
	}
	response := control.Response{OK: true, Providers: &proj}
	if outcome, durable := modelprofiles.WirePersistFields(persist); outcome != "" {
		response.PersistenceOutcome = control.PersistenceOutcome(outcome)
		response.PersistenceDurable = durable
	}
	if err != nil {
		logger.Warn("provider model support applied with uncertain durability", applog.Err(err))
		response.Confirmation = "Model support updated; persistence was applied but directory durability is uncertain."
	}
	return response
}

// handleProviderSetImageModel sets (model_id) or clears (empty model_id) the
// image_model of a Codex connection; an empty connection_id means the selected
// Codex connection.
func (a *controlApp) handleProviderSetImageModel(req control.Request) control.Response {
	if a == nil || a.profiles == nil {
		return control.ErrorResponse(modelprofiles.CodeProfilesUnavailable, "Providers are not available.")
	}
	proj, err := a.profiles.SetProviderImageModel(req.ConnectionID, req.ModelID)
	return a.providersMutationResponse(proj, err)
}

func (a *controlApp) handleProviderDiscover(req control.Request) control.Response {
	if a == nil || a.profiles == nil {
		return control.ErrorResponse(modelprofiles.CodeProfilesUnavailable, "Providers are not available.")
	}
	id := strings.TrimSpace(req.ConnectionID)
	if id == "" {
		id = strings.TrimSpace(req.ProfileID)
	}
	if id == "" {
		id = strings.TrimSpace(req.ID)
	}
	entries, err := a.profiles.DiscoverProviderModels(id, true)
	if err != nil && len(entries) == 0 {
		return control.ErrorResponse(modelprofiles.ControlErrorCode(err), err.Error())
	}
	proj, _ := a.profiles.ProjectProviders()
	proj.Models[id] = entries
	return control.Response{OK: true, Providers: &proj}
}

func (a *controlApp) providersMutationResponse(proj modelprofiles.ProviderCatalogProjection, err error) control.Response {
	persist := modelprofiles.PersistResultFromError(err)
	if !persist.Applied {
		return control.ErrorResponse(modelprofiles.ControlErrorCode(err), err.Error())
	}
	response := control.Response{OK: true, Providers: &proj}
	if outcome, durable := modelprofiles.WirePersistFields(persist); outcome != "" {
		response.PersistenceOutcome = control.PersistenceOutcome(outcome)
		response.PersistenceDurable = durable
	}
	if err != nil {
		logger.Warn("provider catalog mutation applied with uncertain durability", applog.Err(err))
		response.Confirmation = "Provider catalog updated; persistence was applied but directory durability is uncertain."
	}
	return response
}

func (a *controlApp) handleThreadRuntimeGet(req control.Request) control.Response {
	if a == nil || a.profiles == nil {
		return control.ErrorResponse(modelprofiles.CodeProfilesUnavailable, "Providers are not available.")
	}
	sessionID := strings.TrimSpace(req.WorkerID)
	if sessionID == "" {
		sessionID = strings.TrimSpace(req.ID)
	}
	sel, ok := a.profiles.ThreadRuntime(sessionID)
	if !ok {
		return control.ErrorResponse(modelprofiles.CodeBindingNotFound, "thread runtime not found")
	}
	snap, _ := a.profiles.SessionSnapshot(sessionID)
	return control.Response{OK: true, ThreadRuntime: &sel, SessionRoute: &snap}
}

func (a *controlApp) handleThreadRuntimeSet(req control.Request) control.Response {
	if a == nil || a.profiles == nil {
		return control.ErrorResponse(modelprofiles.CodeProfilesUnavailable, "Providers are not available.")
	}
	sessionID := strings.TrimSpace(req.WorkerID)
	if sessionID == "" {
		sessionID = strings.TrimSpace(req.ID)
	}
	if req.Runtime == nil {
		return control.ErrorResponse(modelprofiles.CodeProfileInvalid, "runtime is required")
	}
	if a.threadRuntimeSet == nil {
		return control.ErrorResponse(modelprofiles.CodeProfilesUnavailable, "Thread runtime service is not available.")
	}
	snap, persist, err := a.threadRuntimeSet(sessionID, *req.Runtime)
	if !persist.Applied {
		return control.ErrorResponse(modelprofiles.ControlErrorCode(err), err.Error())
	}
	if snap.Current == nil {
		return control.ErrorResponse(modelprofiles.CodeBindingNotFound, "thread runtime not found after switch")
	}
	binding := *snap.Current
	sel := modelprofiles.ThreadRuntimeSelection{
		SessionID:              binding.SessionID,
		Client:                 binding.Client,
		ConnectionID:           binding.ConnectionID,
		ConnectionName:         binding.ConnectionName,
		ProviderLabel:          binding.ProviderLabel,
		ModelID:                binding.ModelID,
		ReasoningEffort:        binding.ReasoningEffort,
		ReasoningEffortDefault: binding.ReasoningEffortDefault,
		ReasoningEfforts:       append([]string(nil), binding.ReasoningEfforts...),
		CredentialReady:        binding.CredentialReady,
		HotSwitchable:          binding.HotSwitchable,
	}
	response := control.Response{OK: true, ThreadRuntime: &sel, SessionRoute: &snap, Binding: &binding}
	if outcome, durable := modelprofiles.WirePersistFields(persist); outcome != "" {
		response.PersistenceOutcome = control.PersistenceOutcome(outcome)
		response.PersistenceDurable = durable
	}
	if err != nil {
		logger.Warn("thread runtime switch applied with uncertain durability", applog.Err(err))
	}
	return response
}

// inventoryWait bounds how long a Worker command waits for the first
// Session inventory of a daemon that has just started.
const inventoryWait = 15 * time.Second

type inventoryWaiter interface {
	SnapshotReady() bool
	WaitForSnapshot(context.Context) error
}

// awaitInventory is called when a Worker lookup found nothing. Right after a
// restart every Worker is "not found" until the daemon's first Session
// inventory is in, and a Worker's own progress report would be refused: it
// waits for that inventory and reports whether looking again can help.
func (a *controlApp) awaitInventory() bool {
	waiter, ok := a.watcher.(inventoryWaiter)
	if !ok || waiter.SnapshotReady() {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), inventoryWait)
	defer cancel()
	return waiter.WaitForSnapshot(ctx) == nil
}

// sendProviderCommand types one of the agent's own commands (/compact) into a
// Worker's Session outside any Turn: no Work has to own the Session and the
// command is not wrapped in the turn contract. Text is refused alongside it, so
// a follow-up goes in its own send with -work-id once the command is done.
func (a *controlApp) sendProviderCommand(workerID string, worker *classifier.Worker, command string, req control.Request) control.Response {
	if strings.TrimSpace(req.Text) != "" || strings.TrimSpace(req.WorkID) != "" {
		return control.ErrorResponse("provider_command_alone", "Send a provider command on its own, without -text or -work-id.")
	}
	if worker == nil && a.awaitInventory() {
		worker = a.watcher.GetWorker(workerID)
	}
	if worker == nil || !a.watcher.HasSession(workerID) {
		return control.ErrorResponse("worker_session_unavailable", "Worker session is not available.")
	}
	sender, ok := a.watcher.(interface {
		SendProviderCommand(sessionID, text string) error
	})
	if !ok {
		return control.ErrorResponse("provider_command_unavailable", "This Mewla cannot send provider commands.")
	}
	if open := a.openPrompt(workerID, worker); open != nil {
		return control.ErrorResponse("prompt_open", fmt.Sprintf("%s is waiting on prompt %s; answer it with: %s", workerID, open.ID, watcher.AnswerCommand(workerID, open)))
	}
	if err := sender.SendProviderCommand(workerID, command); err != nil {
		code := "send_failed"
		if errors.Is(err, watcher.ErrProviderCommandRefused) {
			code = "provider_command_refused"
		}
		return control.ErrorResponse(code, err.Error())
	}
	return control.Response{OK: true, Confirmation: "sent " + command}
}

// handleGCWhy answers mewla gc why from this daemon's records: its state
// root, its live Sessions and their Work.
func (a *controlApp) handleGCWhy(req control.Request) control.Response {
	finder, ok := a.watcher.(interface{ GCWhyLookup() (gc.WhyLookup, bool) })
	if !ok {
		return control.ErrorResponse("gc_why_unavailable", "Sessions are not running.")
	}
	lookup, ok := finder.GCWhyLookup()
	if !ok {
		return control.ErrorResponse("gc_why_unavailable", "Mewla is still starting")
	}
	if a.brainService != nil {
		lookup.Work = a.brainService.SessionWork
	}
	var why gc.Why
	var err error
	if req.ProcessID > 0 {
		why, err = gc.WhyProcess(lookup, req.ProcessID)
	} else {
		why, err = gc.WhyPath(lookup, req.Path)
	}
	if err != nil {
		return control.ErrorResponse("gc_why_failed", err.Error())
	}
	return control.Response{OK: true, Why: &why}
}

// agentUseFix is a fix asked through the control socket: "open_settings:<permission>"
// opens that permission's list (what the app's step after a restart that left
// it waiting does over /agent-use); any other, the status's own fix.
func agentUseFix(service *agentuse.Service, fix string) (agentuse.Status, error) {
	if permission, ok := strings.CutPrefix(fix, agentuse.FixOpenSettings+":"); ok && permission != "" {
		return service.OpenSettingsFor(permission)
	}
	return service.Fix(fix)
}

// handleEnrollment is "Add a browser" from this computer's terminal: open or
// close the window, list who waits (no codes), and let in the browser whose
// code the person typed.
func (a *controlApp) handleEnrollment(req control.Request) control.Response {
	if a.enrollments == nil {
		return control.ErrorResponse("enrollment_unavailable", "Enrollment is unavailable.")
	}
	by := a.callerActor(req)
	who := "host-cli"
	if !by.IsZero() {
		who = "Session " + by.Label()
	}
	window := func() control.Response {
		resp := control.Response{OK: true, Enrollments: a.enrollments.Pending()}
		if open, ok := a.enrollments.Current(); ok {
			resp.EnrollmentWindow = &open
		}
		return resp
	}
	switch req.Type {
	case "enrollment_window":
		if req.EnrollmentOpen == nil {
			return control.ErrorResponse("enrollment_failed", "Say whether to open or close Add a browser.")
		}
		if *req.EnrollmentOpen {
			if _, err := a.enrollments.Open(who); err != nil {
				return control.ErrorResponse("enrollment_failed", err.Error())
			}
		} else {
			a.enrollments.Close(who)
		}
		return window()
	case "enrollment_approve":
		item, err := a.enrollments.Approve(req.EnrollmentCode, who)
		if err != nil {
			return control.ErrorResponse("enrollment_failed", err.Error())
		}
		token, err := a.auth.IssuePairingTokenBy(auth.DefaultPairingTTL, by)
		if err != nil {
			return control.ErrorResponse("enrollment_failed", err.Error())
		}
		device, err := a.auth.EnrollDevice(token.Value, a.auth.DaemonID(), a.auth.PublicKeyHex(), item.DeviceID, item.DeviceName, item.DevicePublicKey)
		if err != nil {
			return control.ErrorResponse("enrollment_failed", err.Error())
		}
		from := auth.PairedFrom{IP: item.IP, Via: item.Via, UserAgent: item.UserAgent}
		_ = a.auth.SetPairedFrom(device.ID, from)
		if a.deviceAdded != nil {
			a.deviceAdded(device, from)
		}
		return control.Response{OK: true, Enrollments: []enrollment.Request{item}}
	}
	return window()
}
