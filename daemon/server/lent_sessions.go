package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/daoleno/mewla/daemon/classifier"
	"github.com/daoleno/mewla/daemon/computers"
	"github.com/daoleno/mewla/daemon/sharedthread"
	"github.com/daoleno/mewla/daemon/work"
)

// The running side of a Worker lent to another computer's Brain: what this
// computer's own apps see of the Session (its thread, its terminal, what its
// agent offers) is given to the computer that started it, over their channel
// (computers/lent.go, which lets nobody else ask). The other side is
// remote_sessions.go.

const (
	// lentThreadWait is the longest a thread request waits here for news.
	lentThreadWait = 20 * time.Second
	// lentThreadKeep is how long a thread nobody asks for is kept.
	lentThreadKeep = 10 * time.Minute
)

// remoteSessionView is what a Session's own computer says of it beyond the
// watcher's projection: the parts of its wire that only that computer knows.
type remoteSessionView struct {
	ExecutorID      string                        `json:"executor_id,omitempty"`
	Command         string                        `json:"command,omitempty"`
	Provider        string                        `json:"provider,omitempty"`
	Approvals       []ApprovalWire                `json:"approvals,omitempty"`
	Asking          string                        `json:"asking,omitempty"`
	Activity        string                        `json:"activity,omitempty"`
	ActivityTool    string                        `json:"activity_tool,omitempty"`
	ActivitySummary string                        `json:"activity_summary,omitempty"`
	Capabilities    workerSessionWireCapabilities `json:"capabilities"`
}

// serveLent registers what this computer gives the owners of the Sessions it
// runs for them.
func (s *Server) serveLent(manager *computers.Manager) {
	manager.HandleLent(computers.MethodThread, s.serveLentThread)
	manager.HandleLent(computers.MethodTerminal, s.serveLentTerminal)
	manager.HandleLent(computers.MethodTerminalRead, s.serveLentTerminalRead)
	manager.HandleLent(computers.MethodModels, s.serveLentModels)
	manager.HandleLent(computers.MethodAttach, s.serveLentAttach)
	manager.SetSessionHooks(computers.SessionHooks{
		View: func(session string) json.RawMessage {
			wire := s.workerSessionWire(s.lookupWorker(session))
			if wire == nil {
				return nil
			}
			raw, _ := json.Marshal(remoteSessionView{
				ExecutorID: wire.ExecutorID, Command: wire.Command, Provider: wire.Provider,
				Approvals: wire.Approvals, Asking: wire.Asking,
				Activity: wire.Activity, ActivityTool: wire.ActivityTool, ActivitySummary: wire.ActivitySummary,
				Capabilities: wire.Capabilities,
			})
			return raw
		},
		// A model picked during the turn that just ended is made before the
		// message, as for one sent here.
		BeforeInput: s.SettleSessionModels,
		Released: func(session string) {
			s.lentTerminals.closeSession(session)
			s.lentThreads.drop(session)
		},
	})
}

// lentChanged tells the owner of a lent Session how it is now, after a change
// the watcher makes no event for.
func (s *Server) lentChanged(worker *classifier.Worker) {
	if s.computers != nil {
		s.computers.LentChanged(worker)
	}
}

type lentThreads struct {
	mu   sync.Mutex
	held map[string]*lentThread
}

// lentThread follows one lent Session's thread while its owner asks for it.
type lentThread struct {
	mu     sync.Mutex
	log    *sharedthread.Log
	reader *work.ProviderConversationReader
	read   time.Time
	key    providerProjectionKey
	live   string
	last   work.CodexConversation
	asked  time.Time // guarded by lentThreads.mu
}

func (l *lentThreads) of(session string, now time.Time) *lentThread {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.held == nil {
		l.held = map[string]*lentThread{}
	}
	for id, thread := range l.held {
		if now.Sub(thread.asked) > lentThreadKeep {
			delete(l.held, id)
		}
	}
	thread := l.held[session]
	if thread == nil {
		thread = &lentThread{log: sharedthread.NewLog(), reader: work.NewProviderConversationReader()}
		l.held[session] = thread
	}
	thread.asked = now
	return thread
}

func (l *lentThreads) drop(session string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.held, session)
}

type lentThreadArgs struct {
	sharedthread.Request
	// WaitMS is how long to wait here for something to say.
	WaitMS int `json:"wait_ms,omitempty"`
}

// serveLentThread answers what changed in the thread since the version the
// owner holds, waiting for it when nothing has.
func (s *Server) serveLentThread(ctx context.Context, call computers.LentCall) (any, error) {
	var in lentThreadArgs
	if err := json.Unmarshal(call.Args, &in); err != nil {
		return nil, err
	}
	thread := s.lentThreads.of(call.Session, time.Now())
	until := time.Now().Add(min(time.Duration(in.WaitMS)*time.Millisecond, lentThreadWait))
	for {
		if err := s.readLentThread(thread, call.Session, call.ID); err != nil {
			return nil, err
		}
		if thread.log.Behind(in.Request) || !time.Now().Before(until) {
			return thread.log.Answer(in.Request), nil
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(codexConversationSubscriptionInterval):
		}
	}
}

// readLentThread reads the Session's thread as a subscription of this
// computer's own app reads it, at most once per subscription tick.
func (s *Server) readLentThread(thread *lentThread, session, ownerID string) error {
	thread.mu.Lock()
	defer thread.mu.Unlock()
	if time.Since(thread.read) < codexConversationSubscriptionInterval/2 {
		return nil
	}
	resolved := s.resolveCodexConversationWorker(clientMessage{TargetID: session})
	var conversation work.CodexConversation
	var key providerProjectionKey
	if resolved.ready {
		overlays := s.rewound.version() + s.answeredLedger().Version() + s.stopped.Version()
		var err error
		if conversation, err = s.loadProviderConversation(thread.reader, resolved, time.Now()); err != nil {
			return err
		}
		key = newProviderProjectionKey(thread.reader.ConversationStamp(), resolved.fromWatcher, overlays, conversation)
	} else {
		conversation.Reason = resolved.reason
	}
	thread.read = time.Now()
	hasLive := s.liveText != nil && s.liveText.Enabled()
	if key.stamp != 0 && key == thread.key && (!hasLive || liveRowsSignature(s.sessionLiveRows(session, thread.last.Events)) == thread.live) {
		return nil
	}
	conversation = conversationForProviderAttachment(projectProviderConversation(conversation, false), resolved.fromWatcher)
	conversation = s.withStoppedCommands(session, s.withAnsweredRequests(session, conversation))
	if !conversation.Available && len(conversation.Events) == 0 && len(thread.last.Events) > 0 {
		// A transcript that could not be read this once never empties a thread.
		if identity := codexConversationIdentity(conversation); identity == "" || identity == codexConversationIdentity(thread.last) {
			return nil
		}
	}
	thread.key, thread.last, thread.live = key, conversation, ""
	if hasLive {
		rows := s.sessionLiveRows(session, conversation.Events)
		thread.live = liveRowsSignature(rows)
		conversation.Events = withLiveRows(conversation.Events, rows)
	}
	events := make([]work.CodexConversationEvent, len(conversation.Events))
	for i, event := range conversation.Events {
		events[i] = eventWithID(event, session, ownerID)
	}
	conversation.Events = events
	thread.log.Update(conversation)
	return nil
}

// eventWithID is event with the Session's id here replaced by the one its
// owner knows. Few events name it.
func eventWithID(event work.CodexConversationEvent, from, to string) work.CodexConversationEvent {
	raw, err := json.Marshal(event)
	if err != nil || !bytes.Contains(raw, []byte(from)) {
		return event
	}
	return computers.SwapIDs(event, from, to)
}

type lentModelsArgs struct {
	Set *clientMessage `json:"set,omitempty"`
}

// serveLentModels answers the owner's Model sheet as this computer's own.
func (s *Server) serveLentModels(_ context.Context, call computers.LentCall) (any, error) {
	var in lentModelsArgs
	if err := json.Unmarshal(call.Args, &in); err != nil {
		return nil, err
	}
	raw := clientMessage{WorkerID: call.Session}
	if in.Set != nil {
		raw.Runtime = in.Set.Runtime
	}
	var payload any
	answer := func(v any) { payload = v }
	if in.Set != nil {
		s.setThreadRuntime(raw, answer)
	} else {
		s.getThreadRuntime(raw, answer)
	}
	if payload == nil {
		return nil, errors.New("the model menu did not answer")
	}
	var out map[string]any
	encoded, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(encoded, &out); err != nil {
		return nil, err
	}
	return computers.SwapIDs(out, call.Session, call.ID), nil
}

// lentName is a file name as the owner gave it, without a folder.
func lentName(name string) string {
	name = strings.TrimSpace(name)
	if i := strings.LastIndexAny(name, `/\`); i >= 0 {
		name = name[i+1:]
	}
	return name
}
