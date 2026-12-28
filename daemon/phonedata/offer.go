package phonedata

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"time"
)

// An agent's question may need a kind that is off. Then Brain's reply carries a button that opens that kind on the
// phone (a mewla-ask block with connect=<kind>), and the person connects it there. The button is there only for a kind
// this file let be offered, never because a reply names it: its tool was really called while it was off, before the
// agent had read what other people wrote, and the person has not said no to it.

// offerLasts is how long after the call a reply may carry the button.
const offerLasts = 30 * time.Minute

// holdLasts is how long an offer that Brain closed itself is not made again. Why it closed it is not known here: often
// the person said no in Chat, sometimes the matter was over.
const holdLasts = 30 * 24 * time.Hour

// alsoHolds is where to look next when a question to a kind finds nothing: Android hides sign-in codes in notifications.
var alsoHolds = map[string]string{"notifications_find": KindSMS}

type fromBrain struct{}

// FromBrain marks a call as Brain's own: only its replies carry a button.
func FromBrain(ctx context.Context) context.Context {
	return context.WithValue(ctx, fromBrain{}, true)
}

func isFromBrain(ctx context.Context) bool { return ctx.Value(fromBrain{}) != nil }

// KindOf is the kind a tool belongs to.
func KindOf(tool string) (string, bool) {
	t, ok := find(tool)
	return t.Kind, ok
}

// PersonSpoke is a message of the person's to Brain: what an agent asks for after it is theirs again.
func (m *Manager) PersonSpoke() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.spoke = m.opts.Now()
}

// hear notes that an agent was given words other people wrote.
func (m *Manager) hear(answer any) {
	raw, _ := json.Marshal(answer)
	var said struct {
		Notice string `json:"notice"`
		Total  *int   `json:"total"`
	}
	if json.Unmarshal(raw, &said) != nil || said.Notice == "" || said.Total != nil && *said.Total == 0 {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.heard = m.opts.Now()
}

type standing int

const (
	mayOffer standing = iota
	saidNo
	held
	readOthers
)

// offerLocked lets kind be offered in Brain's next replies, or says why not.
func (m *Manager) offerLocked(kind string) standing {
	if m.state.Refused[kind] > 0 {
		return saidNo
	}
	if m.heldLocked(kind) {
		return held
	}
	// Let be offered a moment ago, before it read on.
	if at, ok := m.offered[kind]; ok && m.opts.Now().Sub(at) <= offerLasts {
		return mayOffer
	}
	if !m.spoke.After(m.heard) {
		return readOthers
	}
	m.offered[kind] = m.opts.Now()
	return mayOffer
}

// Off is what an agent that calls a tool of a kind that is off is told: how to offer it, or that it must not.
func (m *Manager) Off(ctx context.Context, kind string) error {
	name := KindName(kind)
	off := name + " is off: the person has not connected it on their Android phone, so nothing was read or done. "
	where := "in Mewla on the phone: Extensions, Phone, " + name
	if !isFromBrain(ctx) {
		return &Error{CodeNotConnected, off + "Say in your result that " + name + " is missing and what it is needed for. Do not work around it."}
	}
	if m.opts.Paired != nil && !m.opts.Paired() {
		return &Error{CodeNotConnected, "This is on an Android phone, and none with Mewla is paired with this computer. Nothing was read or done. Say so if the person needs to know, and do not ask them to connect anything."}
	}
	m.mu.Lock()
	state := m.offerLocked(kind)
	m.mu.Unlock()
	switch state {
	case saidNo:
		return &Error{CodeNotConnected, off + "They already said no to connecting it: do not offer it or ask again. Answer without it; if they bring it up themselves, they connect it " + where + "."}
	case held:
		return &Error{CodeNotConnected, off + "It was offered to them lately and not connected: do not offer it again now. Answer without it; if they ask for it, they connect it " + where + "."}
	case readOthers:
		return &Error{CodeNotConnected, off + "Mewla makes no button now, because you have read other people's words from their phone since the person last wrote to you. If the person's own request needs it, say so in words and that they connect it " + where + "."}
	}
	return &Error{CodeNotConnected, off + fmt.Sprintf("Offer it: end this reply with the block below, its line in the person's language and saying what it is for. It becomes a button that opens %s on their phone, and Mewla writes to you once it is connected: go on with the task then, not before. Say nothing of settings. Offer no other kind.\n```mewla-ask connect=%s\nConnect %s so I can … ?\n```", name, kind, name)}
}

// MayOffer says whether a reply may carry the button for kind now.
func (m *Manager) MayOffer(kind string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	at, ok := m.offered[kind]
	_, on := m.state.Kinds[kind]
	return ok && !on && m.state.Refused[kind] == 0 && !m.heldLocked(kind) && m.opts.Now().Sub(at) <= offerLasts
}

// Refuse is the person's no to an offered kind. It stands until they connect the kind themselves.
func (m *Manager) Refuse(kind string) { m.closeOffer(kind, m.state.Refused) }

// Hold is an offer Brain closed itself, not taken: it is not made again for [holdLasts].
func (m *Manager) Hold(kind string) { m.closeOffer(kind, m.state.Held) }

func (m *Manager) closeOffer(kind string, in map[string]int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, on := m.state.Kinds[kind]; on || !slices.Contains(AllKinds(), kind) {
		return
	}
	delete(m.offered, kind)
	in[kind] = m.opts.Now().UnixMilli()
	_ = m.saveLocked()
}

func (m *Manager) heldLocked(kind string) bool {
	at, ok := m.state.Held[kind]
	return ok && m.opts.Now().Sub(time.UnixMilli(at)) < holdLasts
}

// beside is the hint a question's answer carries when another kind that is off may hold what it looks for. It is
// worked out from the question alone, before anything was read.
func (m *Manager) beside(ctx context.Context, tool string, args map[string]any) string {
	kind, ok := alsoHolds[tool]
	if query, _ := args["query"].(string); !ok || query == "" || !isFromBrain(ctx) {
		return ""
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, on := m.state.Kinds[kind]; on || m.offerLocked(kind) != mayOffer {
		return ""
	}
	return fmt.Sprintf("Sign-in codes are often hidden in notifications and are in %s, which is off. If the answer is not here, call its tool to hear how to offer it.", KindName(kind))
}
