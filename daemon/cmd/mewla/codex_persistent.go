package main

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"time"

	"github.com/daoleno/mewla/daemon/agentevents"
	"github.com/daoleno/mewla/daemon/agentevents/codex"
	"github.com/daoleno/mewla/daemon/applog"
	"github.com/daoleno/mewla/daemon/codexctl"
	"github.com/daoleno/mewla/daemon/watcher"
)

// codexPersistentEffort is Codex's mode in which a turn goes on by itself for
// hours, sleeping between looks (docs/executors.md, "Persistent"). It is a
// setting of the thread, not of a turn: it outlives the turn that met the
// goal, and the next word to the thread would start another such turn. So a
// delegated Worker's mode ends with its work.
const codexPersistentEffort = codex.PersistentEffort

// endPersistentTimeout bounds putting a thread back on its ordinary level.
const endPersistentTimeout = 20 * time.Second

// reportedDone says a delegated Worker reported its work done and has been
// told nothing since.
func (c *codexEvents) reportedDone(workerID string) bool {
	if c.doneAt == nil {
		return false
	}
	at, done := c.doneAt(workerID)
	if !done {
		return false
	}
	state, ok := c.hub.State(workerID)
	return ok && (state.Admission == nil || state.Admission.At.Before(at))
}

// delegatedDoneAt is when a delegated Worker's latest turn was reported done.
func delegatedDoneAt(turn func(sessionID string) (watcher.TurnSnapshot, bool, error)) func(string) (time.Time, bool) {
	return func(sessionID string) (time.Time, bool) {
		snapshot, ok, err := turn(sessionID)
		if err != nil || !ok || !snapshot.SignalProtocol || snapshot.Status != watcher.TurnDone || snapshot.SettledAt == nil {
			return time.Time{}, false
		}
		return *snapshot.SettledAt, true
	}
}

// persistentStep follows a thread's messages for the two moments its mode must
// end at: its turn over with the work reported done, and a sleep begun after
// that, which would keep the agent going beyond its brief.
func (s *codexSession) persistentStep(ctx context.Context, method string, params json.RawMessage) {
	switch method {
	case "turn/completed":
		s.endPersistentIfDone(ctx)
	case "item/started":
		var p struct {
			Item struct {
				Type string `json:"type"`
			} `json:"item"`
		}
		if json.Unmarshal(params, &p) != nil || p.Item.Type != "sleep" {
			return
		}
		state, ok := s.owner.hub.State(s.workerID)
		if !ok || state.Current == nil || state.Current.Status != agentevents.TurnRunning || state.Current.Sleep == nil || !state.Current.Sleep.Persistent {
			return // another thread's, or a short wait in ordinary work
		}
		if s.owner.reportedDone(s.workerID) {
			go s.endTurnAfterDone(state.Current.ID)
		}
	}
}

// endPersistentIfDone ends the mode of a thread between turns whose work is
// reported done.
func (s *codexSession) endPersistentIfDone(ctx context.Context) {
	if s.mapper.Turn() == "" && s.owner.reportedDone(s.workerID) {
		go s.endPersistent(ctx)
	}
}

// endTurnAfterDone stops a turn that went to sleep after its work was reported
// done. When it cannot, the agent goes on beyond its brief: the Session says so.
func (s *codexSession) endTurnAfterDone(turnID string) {
	handled, err := s.owner.interrupt(s.workerID)
	if err == nil && !handled {
		err = errors.New("Mewla is not connected to this Codex")
	}
	if err != nil {
		eventsLogger.Warn("a Codex Worker went to sleep after reporting its work done, and its turn could not be ended", applog.Err(err), applog.Session(s.workerID))
		s.fail(turnID, "The work is done, but its Persistent turn could not be ended and goes on: "+err.Error())
		return
	}
	eventsLogger.Info("a Codex Worker went to sleep after reporting its work done; its turn was ended", applog.Session(s.workerID))
}

// fail says in the Session's thread what Mewla could not do.
func (s *codexSession) fail(turnID, line string) {
	s.publish(agentevents.Event{WorkerID: s.workerID, Kind: agentevents.KindMewlaFailed, At: s.owner.now().UTC(), TurnID: turnID, Failure: line})
}

// endPersistent puts a thread in Persistent mode back on the level an ordinary
// launch gets: the one Codex's own configuration names, else its model's
// default.
func (s *codexSession) endPersistent(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, endPersistentTimeout)
	defer cancel()
	_, thread := s.connection()
	if thread == "" {
		return
	}
	if s.owner.later.of(s.workerID) != nil {
		return // the person picked a model or level during the turn: theirs stands
	}
	err := func() error {
		client, err := codexctl.Open(ctx, s.socket, codexctl.DialOptions{ClientName: "mewla-persistent"})
		if err != nil {
			return err
		}
		defer client.Close()
		settings, err := client.ResumeThread(ctx, thread)
		if err != nil || settings.Effort != codexPersistentEffort {
			return err
		}
		models, err := client.ListModels(ctx)
		if err != nil {
			return err
		}
		configured := ""
		if status, err := client.ReadStatus(ctx, thread, s.cwd); err == nil && status.Config != nil {
			configured = status.Config.Effort
		}
		var level *string
		for _, model := range models {
			if model.ID != settings.Model {
				continue
			}
			for _, choice := range []string{configured, model.DefaultEffort} {
				if choice != codexPersistentEffort && slices.Contains(model.Efforts, choice) {
					level = &choice
					break
				}
			}
		}
		if _, err := client.ApplySettings(ctx, thread, settings.Model, level, codexctl.Settings{}, codexctl.DefaultAckTimeout); err != nil {
			return err
		}
		eventsLogger.Info("Persistent mode ended with the Worker's work", applog.Session(s.workerID), slog.String("thread", thread))
		return nil
	}()
	if err != nil {
		eventsLogger.Warn("Persistent mode could not be ended", applog.Err(err), applog.Session(s.workerID))
		s.fail("", "Persistent mode is still on, so the next message starts another long turn: "+err.Error())
	}
}
