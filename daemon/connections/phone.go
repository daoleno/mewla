package connections

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/daoleno/mewla/daemon/phonedata"
)

// PhoneName is what the person sees for this Extension: the data on their own phone (daemon/phonedata). The
// account is made by the phone, not here: each kind is connected on it, through the system's own sheet, and the
// account's tools are those of the kinds that are connected.
const PhoneName = "Phone"

// phoneConnectOnPhone is what anything else than the phone is told when it asks to connect.
const phoneConnectOnPhone = "Phone data is connected on the phone itself: open Mewla on it, then Extensions, Phone. Where Extensions has no Phone, that version of Mewla has no phone data"

const phoneOff = "phone data is not available on this computer"

// PhoneBackend is this computer's phone data runtime (*phonedata.Manager).
type PhoneBackend interface {
	OnChange(func([]phonedata.Connected))
	Connected() []phonedata.Connected
	Invoke(ctx context.Context, tool string, args map[string]any) ([]byte, error)
	// Drop ends every kind and deletes the copies. Enable is the account's switch: off deletes only the copies. Neither blocks.
	Drop(kinds ...string)
	Enable(on bool)
	// Off is what an agent hears that calls a tool of a kind nobody connected.
	Off(ctx context.Context, kind string) error
}

// SetPhone connects the phone data runtime: the account follows what the phone says is connected.
func (m *Manager) SetPhone(backend PhoneBackend) {
	m.mu.Lock()
	m.phone = backend
	m.mu.Unlock()
	backend.OnChange(m.syncPhone)
}

// phoneTools are the tools of every kind Mewla knows, reviewed here like any built-in.
func phoneTools() []Tool { return phoneToolsOf(phonedata.AllKinds()) }

func phoneToolsOf(kinds []string) []Tool {
	var list []Tool
	for _, t := range phonedata.Tools(kinds) {
		list = append(list, Tool{Name: t.Name, Description: t.Description, InputSchema: t.InputSchema, Read: t.Read})
	}
	return list
}

// phoneIdentity names the phones and what each has connected: "Pixel 8 · Health".
func phoneIdentity(connected []phonedata.Connected) string {
	var models, kinds []string
	for _, c := range connected {
		if c.Model != "" && !containsText(models, c.Model) {
			models = append(models, c.Model)
		}
		kinds = append(kinds, phonedata.KindName(c.Kind))
	}
	return strings.Join(append([]string{strings.Join(models, ", ")}, strings.Join(kinds, ", ")), " · ")
}

func containsText(list []string, value string) bool {
	for _, item := range list {
		if item == value {
			return true
		}
	}
	return false
}

func (m *Manager) phoneRecord() *record {
	for _, r := range m.records {
		if r.Account.Integration == "phone" {
			return r
		}
	}
	return nil
}

// syncPhone makes the account say what is connected on the phone. A kind that is new here is readable at once (the
// person just allowed it on the phone); a tool they blocked, and an account they switched off, stay that way.
func (m *Manager) syncPhone(connected []phonedata.Connected) {
	m.mu.Lock()
	r := m.phoneRecord()
	before, _ := json.Marshal(r)
	switch {
	case len(connected) == 0 && r == nil:
		m.mu.Unlock()
		return
	case len(connected) == 0:
		delete(m.records, r.Account.ID)
	default:
		if r == nil {
			r = &record{Account: Account{ID: uuid.NewString(), Integration: "phone", History: []Event{}}}
			m.records[r.Account.ID] = r
		}
		if r.Account.Status != "connected" {
			r.Account.Status, r.Account.Enabled = "connected", true
			r.Account.CredentialRemovalPending = false
			r.Account.Tools, r.Grants = nil, map[string]string{}
			now := time.Now().UTC()
			r.Account.VerifiedAt = &now
		}
		r.Account.Name = PhoneName
		r.Account.Identity = phoneIdentity(connected)
		had := map[string]bool{}
		for _, t := range r.Account.Tools {
			had[t.Name] = true
		}
		kinds := make([]string, len(connected))
		for i, c := range connected {
			kinds[i] = c.Kind
		}
		r.Account.Tools = phoneToolsOf(kinds)
		grants := map[string]string{}
		for _, t := range r.Account.Tools {
			// Mewla's own tool in a newer daemon is the same tool: what the person allowed stays allowed.
			if !had[t.Name] || r.Grants[t.Name] != "" {
				grants[t.Name] = fingerprint(t)
			}
		}
		r.Grants = grants
	}
	after, _ := json.Marshal(m.phoneRecord())
	if string(before) != string(after) {
		if err := m.save(); err != nil {
			logger.Warn("phone account could not be saved")
		}
	}
	m.cacheListLocked()
	backend, on := m.phone, true
	if r = m.phoneRecord(); r != nil {
		on = r.Account.Enabled
	}
	m.mu.Unlock()
	backend.Enable(on)
	m.pushConnections()
	m.TellPhoneConnected()
}

// OnPhoneConnected calls notify with what is connected, at once and whenever that changes or the Extension is turned on.
func (m *Manager) OnPhoneConnected(notify func([]phonedata.Connected)) {
	m.phoneHeard.Store(&notify)
	m.TellPhoneConnected()
}

// TellPhoneConnected tells it again: whoever hears it may not have been there the last time.
func (m *Manager) TellPhoneConnected() {
	heard := m.phoneHeard.Load()
	m.mu.Lock()
	backend, r := m.phone, m.phoneRecord()
	on := backend != nil && r != nil && r.Account.Enabled
	m.mu.Unlock()
	if heard != nil && on {
		(*heard)(backend.Connected())
	}
}

func hasTool(r *record, name string) bool {
	return slices.ContainsFunc(r.Account.Tools, func(t Tool) bool { return t.Name == name })
}

func discoverPhoneDriver(_ *Manager, _ context.Context, r *record, _ string) ([]Tool, error) {
	return r.Account.Tools, nil
}

func addPhoneDriver(*Manager, context.Context, *Input) (Response, error) {
	return Response{}, errors.New(phoneConnectOnPhone)
}

func invokePhoneDriver(m *Manager, ctx context.Context, _ *record, _ string, t Tool, args map[string]any, _ ...*http.Header) ([]byte, error) {
	if m.phone == nil {
		return nil, errors.New(phoneOff)
	}
	return m.phone.Invoke(ctx, t.Name, args)
}

// invokePhoneAccount asks the phone outside the manager lock: it may have to be woken first. The account's history
// says that it was asked, never what it answered.
func (m *Manager) invokePhoneAccount(parent context.Context, q Request) (Response, bool, error) {
	if q.Brain {
		parent = phonedata.FromBrain(parent)
	}
	kind, known := phonedata.KindOf(q.Tool)
	m.mu.Lock()
	// The phone is one account, and none while nothing is connected: its tools are known by name alone.
	if r := m.phoneRecord(); known && r != nil && q.ID == "" {
		q.ID = r.Account.ID
	}
	r, ok := m.records[q.ID]
	if known && (q.ID == "" || ok && r.Account.Integration == "phone" && r.Account.Enabled && !hasTool(r, q.Tool)) && m.phone != nil {
		backend := m.phone
		m.mu.Unlock()
		return Response{}, true, backend.Off(parent, kind)
	}
	if !ok || m.isPending(q.ID) || r.Account.Integration != "phone" {
		m.mu.Unlock()
		return Response{}, false, nil
	}
	t, args, err := checkInvoke(r, q)
	backend := m.phone
	if err == nil && backend == nil {
		err = errors.New(phoneOff)
	}
	m.mu.Unlock()
	if err != nil {
		return Response{}, true, err
	}
	ctx, cancel := context.WithTimeout(foreground(parent), phonedata.Budget(t.Name))
	defer cancel()
	result, err := backend.Invoke(ctx, t.Name, args)
	if err == nil && len(result) > MaxResultBytes {
		err = errors.New("the phone's answer exceeds 1 MiB; ask for less at a time")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if r, ok = m.records[q.ID]; ok {
		m.event(r, q.Tool, err)
		_ = m.save()
	}
	if err != nil {
		return Response{}, true, err
	}
	return Response{Result: result}, true, nil
}
