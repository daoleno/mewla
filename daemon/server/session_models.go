package server

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/daoleno/mewla/daemon/classifier"
	"github.com/daoleno/mewla/daemon/work"
)

// AgentModel is one model an agent offers a Session, in the agent's own
// words: its id, its name and the reasoning levels it takes.
type AgentModel struct {
	ID            string
	Name          string
	Efforts       []string
	DefaultEffort string
	// EffortRequired is set when the agent always runs one of Efforts and
	// has no "model's default" to go back to (Pi): no Default is offered.
	EffortRequired bool
}

// AgentChoice is a model and effort the person picked that the agent takes
// at its next possible moment (the end of the turn it is working on).
type AgentChoice struct {
	Model  string
	Effort string
}

// AgentModels is an agent's own model menu for one Session: what the agent
// can use with the person's sign-in, and what the Session runs on now.
type AgentModels struct {
	// Label names where the models come from ("Codex", a DSH provider).
	Label string
	// Current is the id of the model the Session runs on; never empty.
	Current string
	// Effort is the Session's reasoning level ("" = the model's default).
	Effort string
	Models []AgentModel
	// Pending is a choice the agent takes at its next possible moment;
	// Current and Effort stay what it runs on until then.
	Pending *AgentChoice
	// Failed is a choice held for the end of a turn that the agent did not
	// take then, with its reason; it stays until the next choice.
	Failed *AgentFailure
}

// AgentFailure is a held choice the agent did not take, and the agent's reason.
type AgentFailure struct {
	Model  string
	Effort string
	Reason string
}

// SessionModels reaches the agent of a Session for its own models. Each agent
// that can list and change its models has one (cmd/mewla installs them); a
// Session on a Provider connection keeps the Provider path.
type SessionModels interface {
	Models(ctx context.Context, worker *classifier.Worker) (AgentModels, error)
	// SetModel switches the Session the agent's own way and answers the menu
	// after it. A refusal carries the agent's reason.
	SetModel(ctx context.Context, worker *classifier.Worker, model, effort string) (AgentModels, error)
}

// SessionModelsAvailability is implemented by an agent whose menu a Session
// may not have (yet): a Codex whose thread is not loaded, an OpenCode before
// its service has the session, a Pi before its extension links up, an agent
// that is not signed in. Such a Session offers no model choice until it has.
type SessionModelsAvailability interface {
	ModelsAvailable(worker *classifier.Worker) bool
}

// SessionModelsSettle is implemented by an agent that holds a pick for the
// end of a turn: Settle makes a held pick now when the turn is over.
type SessionModelsSettle interface {
	Settle(ctx context.Context, worker *classifier.Worker) error
}

// SettleSessionModels makes a held pick before a message is sent to the
// Session (from the app, or Brain's `worker send`), so the message's turn
// runs on it.
func (s *Server) SettleSessionModels(workerID string) {
	worker := s.lookupWorker(workerID)
	_, models := s.sessionModelsProvider(worker)
	settle, ok := models.(SessionModelsSettle)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	_ = settle.Settle(ctx, worker)
}

// sessionModelsAvailable reports whether the Session can be offered its
// agent's menu now.
func sessionModelsAvailable(models SessionModels, worker *classifier.Worker) bool {
	if gate, ok := models.(SessionModelsAvailability); ok {
		return gate.ModelsAvailable(worker)
	}
	return true
}

// SetSessionModels installs the model menu of one agent (a work.WorkerProvider*).
func (s *Server) SetSessionModels(provider string, models SessionModels) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.sessionModels == nil {
		s.sessionModels = map[string]SessionModels{}
	}
	if models == nil {
		delete(s.sessionModels, provider)
		return
	}
	s.sessionModels[provider] = models
}

// SessionModelsAvailabilityChanged refreshes capability projections for a
// Session whose agent model menu just became available or unavailable (for
// example, once a Codex Session's app-server connects and announces its
// thread). Hidden Brain hosts refresh brain_snapshot without calling
// ensureHostWorker; visible Sessions publish worker_session_updated.
func (s *Server) SessionModelsAvailabilityChanged(workerID string) {
	if s == nil {
		return
	}
	worker := s.lookupWorker(workerID)
	if worker == nil {
		return
	}
	if worker.Hidden {
		if s.brain != nil && strings.TrimSpace(s.brain.CurrentHostSessionID()) == worker.ID {
			s.broadcastBrainHostCapabilityRefresh()
		}
		return
	}
	s.publishWorkerSessionChange(worker)
	s.lentChanged(worker)
}

// sessionModelsProvider is the agent whose own model menu serves a Session:
// "" when its agent has none, or when the Session runs on a Provider route.
func (s *Server) sessionModelsProvider(worker *classifier.Worker) (string, SessionModels) {
	// One on another computer is asked there (remoteModels).
	if worker == nil || worker.Computer != "" {
		return "", nil
	}
	provider := ""
	switch {
	case work.IsAntigravitySessionCommand(worker.Command):
		provider = work.WorkerProviderAntigravity
	case work.DSHSessionID(worker.Command) != "":
		provider = work.WorkerProviderDSH
	default:
		if _, provider = s.workerExecutor(worker); provider == "" {
			provider = work.InferWorkerProvider(worker.Command)
		}
	}
	s.mu.Lock()
	models := s.sessionModels[provider]
	s.mu.Unlock()
	if models == nil {
		return "", nil
	}
	// A Session on a Provider route keeps the Provider path, except Claude:
	// its route passes the model Claude asks for through, so Claude's own
	// picker switches it, and the Provider path has no way to (it cannot
	// reach the running Claude).
	if owner := s.modelProfiles(); owner != nil && provider != work.WorkerProviderClaude {
		if _, routed := owner.ThreadRuntime(worker.ID); routed {
			return "", nil
		}
	}
	return provider, models
}

// sessionModelsBudget bounds a read of a Session's menu. A switch has less:
// its answer, or the agent's reason it failed, must reach the Model sheet
// before the app's own 20 s wait for it ends (11-25: a slow pick ended as
// "not acknowledged" with no reason).
const (
	sessionModelsBudget   = 30 * time.Second
	sessionModelSetBudget = 16 * time.Second
)

// handleSessionModels answers the Model sheet of a Session from its agent:
// the models the agent offers, each with its reasoning levels, the current
// one checked. It reports false when the Session is not served this way.
func (s *Server) handleSessionModels(raw clientMessage, mutation bool, answer func(any)) bool {
	workerID := raw.WorkerID
	if workerID == "" {
		workerID = raw.SessionID
	}
	worker := s.lookupWorker(workerID)
	provider, source := s.sessionModelsProvider(worker)
	if source == nil {
		return false
	}
	budget := sessionModelsBudget
	if mutation {
		budget = sessionModelSetBudget
		if s.modelSetBudget > 0 {
			budget = s.modelSetBudget
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), budget)
	defer cancel()
	var (
		models AgentModels
		err    error
	)
	if mutation {
		if raw.Runtime == nil || strings.TrimSpace(raw.Runtime.ModelID) == "" {
			answer(errorMessage(raw.RequestID, "profile_invalid", "runtime is required"))
			return true
		}
		effort := ""
		if !raw.Runtime.UseDefaultEffect {
			effort = strings.TrimSpace(raw.Runtime.Effect)
		}
		models, err = source.SetModel(ctx, worker, strings.TrimSpace(raw.Runtime.ModelID), effort)
		if err != nil {
			answer(errorMessage(raw.RequestID, "runtime_switch_failed", err.Error()))
			return true
		}
	} else if models, err = source.Models(ctx, worker); err != nil {
		answer(errorMessage(raw.RequestID, "binding_not_found", err.Error()))
		return true
	}
	if strings.TrimSpace(models.Current) == "" {
		answer(errorMessage(raw.RequestID, "binding_not_found", errNoCurrentModel.Error()))
		return true
	}
	messageType := "thread_runtime"
	if mutation {
		messageType = "thread_runtime_set"
	}
	payload := map[string]any{"type": messageType, "request_id": raw.RequestID, "worker_id": workerID, "runtime": agentRuntimeSelection(workerID, provider, models)}
	if mutation {
		// The agent took the choice (now, or at its next possible moment,
		// which the runtime's pending fields say).
		payload["persistence_outcome"] = "applied"
		payload["persistence_durable"] = true
	}
	answer(payload)
	return true
}

var errNoCurrentModel = errors.New("the agent did not say which model this Session runs on")

// agentRuntimeSelection is the thread_runtime wire of an agent's own menu:
// one connection (the agent), its models as native_models.
func agentRuntimeSelection(workerID, provider string, models AgentModels) map[string]any {
	label := strings.TrimSpace(models.Label)
	if label == "" {
		label = work.AgentProductName(provider, "")
	}
	if label == "" {
		label = provider
	}
	choices := []map[string]any{}
	efforts, defaultEffort := []string{}, ""
	for _, model := range models.Models {
		choice := map[string]any{"id": model.ID, "available": true, "source": provider + "_native", "reasoning_efforts": nonNilStrings(model.Efforts)}
		if model.EffortRequired {
			choice["reasoning_effort_required"] = true
		}
		if name := strings.TrimSpace(model.Name); name != "" {
			choice["display_name"] = name
		}
		if model.DefaultEffort != "" {
			choice["reasoning_effort_default"] = model.DefaultEffort
		}
		choices = append(choices, choice)
		if model.ID == models.Current {
			efforts, defaultEffort = nonNilStrings(model.Efforts), model.DefaultEffort
		}
	}
	runtime := map[string]any{
		"session_id": workerID, "client": provider, "connection_id": provider, "connection_name": label,
		"provider_label": label, "model_id": models.Current, "reasoning_effort": models.Effort,
		"reasoning_efforts": efforts, "reasoning_effort_default": defaultEffort,
		"credential_ready": true, "hot_switchable": true, "native_models": choices,
	}
	if models.Pending != nil {
		runtime["pending_model_id"] = models.Pending.Model
		runtime["pending_reasoning_effort"] = models.Pending.Effort
	}
	if models.Failed != nil {
		runtime["failed_model_id"] = models.Failed.Model
		runtime["failed_reasoning_effort"] = models.Failed.Effort
		runtime["failed_reason"] = models.Failed.Reason
	}
	return runtime
}

func nonNilStrings(values []string) []string {
	if values == nil {
		return []string{}
	}
	return values
}
