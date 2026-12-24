// Package computers lets one Mewla computer hand work to another. The channel
// carries requests, replies and questions between local owners: each computer runs
// its own Brain, Workers, files and logged-in apps, and only the request, its
// questions and its results cross the network.
package computers

import (
	"time"

	"github.com/daoleno/mewla/daemon/actor"
	"github.com/daoleno/mewla/daemon/auth"
)

// ProtocolVersion is exchanged in hello. A peer with a different version is
// told which side to update and receives nothing else. 2 added calls (Workers,
// files and commands on the other computer).
const ProtocolVersion = 2

// Peer directions: this computer dials an outbound peer; an inbound peer is a
// computer that paired with this one and dials in.
const (
	DirectionOutbound = "outbound"
	DirectionInbound  = "inbound"
)

// Caps is what a computer reports about itself so the other Brain can decide
// where a task belongs.
type Caps struct {
	OS   string `json:"os"`
	Arch string `json:"arch"`
	// Distro is a Linux computer's distribution, /etc/os-release's ID
	// ("manjaro", "ubuntu"); the app draws its mark. Empty elsewhere.
	Distro      string   `json:"distro,omitempty"`
	Hostname    string   `json:"hostname,omitempty"`
	Agents      []string `json:"agents,omitempty"`
	Apps        []string `json:"apps,omitempty"`
	ComputerUse bool     `json:"computer_use"`
	BrowserUse  bool     `json:"browser_use"`
	// PhoneUse is set only while the person has Phone use on.
	PhoneUse bool `json:"phone_use,omitempty"`
	// Rules are the person's rules for this computer (rules.go); every
	// Worker started there gets them.
	Rules string `json:"rules,omitempty"`
	// RulesBy says who wrote them and when ("the person, in the app, Dec 1").
	RulesBy string `json:"rules_by,omitempty"`
	// Executors are the agents a Worker there can be started with
	// (-executor), each with the sign-in it uses.
	Executors []ExecutorCap `json:"executors,omitempty"`
}

// ExecutorCap is one executor of a computer, as another Brain picks it.
type ExecutorCap struct {
	ID       string `json:"id"`
	Name     string `json:"name,omitempty"`
	Provider string `json:"provider,omitempty"`
	// SignIn names a separate sign-in (its config folder); empty is the
	// agent's own default sign-in.
	SignIn string `json:"sign_in,omitempty"`
	// Missing: its program is not installed there.
	Missing bool `json:"missing,omitempty"`
}

type Hello struct {
	Protocol int    `json:"protocol"`
	Version  string `json:"version"`
	Name     string `json:"name"`
	DaemonID string `json:"daemon_id"`
	Caps     Caps   `json:"caps"`
	// OpenRequests is how many requests on this computer wait for the person
	// (Options.OpenRequests). Absent from a computer that predates it, which
	// is "unknown", never zero.
	OpenRequests *int                  `json:"open_requests,omitempty"`
	Assertion    *auth.ServerAssertion `json:"assertion,omitempty"`
	// AllowsYou: the sender's person said yes to the computer it is sent to.
	AllowsYou bool `json:"allows_you,omitempty"`
	// Nonce is the dialling computer's fresh 16 bytes (hex): the answering
	// computer's Assertion signs it, so a recorded hello proves nothing.
	Nonce string `json:"nonce,omitempty"`
	// DaemonPublicKey and Binding are the dialling computer's identity and
	// its binding of the device key it dialled with (auth.ComputerBinding):
	// the answering computer takes its id from them, never from DaemonID.
	DaemonPublicKey string `json:"daemon_public_key,omitempty"`
	Binding         string `json:"binding,omitempty"`
	// SpawnKeys: this computer answers a repeated worker.spawn with the same
	// Key with the Worker it already started, so a spawn lost in a link drop
	// can be asked again without starting a second one.
	SpawnKeys bool `json:"spawn_keys,omitempty"`
	// Parts: this computer takes a large call or answer in parts (bulk.go).
	Parts bool `json:"parts,omitempty"`
	// Shares: this computer gives the owner of a Worker it runs that
	// Worker's thread and its real terminal (lent.go). An owner shows the
	// captured screen of one on a computer that does not say so.
	Shares bool `json:"shares,omitempty"`
	// Direct is where the sender listens on its local network, signed for the
	// receiver (direct.go).
	Direct *Direct `json:"direct,omitempty"`
	// Addresses are where the sender can be reached (its address book:
	// tailnet, LAN, its Mewla remote access address once signed in). The
	// computer that dials it learns new ones and prefers the one that holds
	// (12-11: the tailnet path to two Macs lost most packets at peak hours
	// while the relay path held).
	Addresses []string `json:"addresses,omitempty"`
}

type frame struct {
	Type   string  `json:"type"`
	Hello  *Hello  `json:"hello,omitempty"`
	Call   *call   `json:"call,omitempty"`
	Answer *answer `json:"answer,omitempty"`
	Error  string  `json:"error,omitempty"`
	// Cancel is the id of a call its caller no longer waits for ("cancel").
	Cancel string `json:"cancel,omitempty"`
	// Got is how many more parts of large frames arrived ("got").
	Got int `json:"got,omitempty"`
	// Lane opens a direct lane ("lane", direct.go).
	Lane *laneHello `json:"lane,omitempty"`
}

// Request is the control-socket and admin-route request.
type Request struct {
	Action   string   `json:"action"` // list, read, ls, run, login, rules, allow, invite, add, remove
	Computer string   `json:"computer,omitempty"`
	Invite   string   `json:"invite,omitempty"`
	Name     string   `json:"name,omitempty"`
	URLs     []string `json:"urls,omitempty"`
	// ExpectedDaemonID pins the invite to the computer the caller already
	// trusts (the app passes the key it pinned when it paired).
	ExpectedDaemonID string `json:"expected_daemon_id,omitempty"`
	// Path is "<computer>:<path>" for read and ls.
	Path string `json:"path,omitempty"`
	// Asker says who asked, for the log of joins and removals; set by this
	// daemon, never taken from the request.
	Asker string `json:"-"`
	// By is the Session on this computer that asked (zero: the person's shell
	// or the app); set by this computer, never read from the wire.
	By actor.Actor `json:"-"`
	// Argv, Dir and TimeoutSeconds are what run runs on Computer.
	Argv           []string `json:"argv,omitempty"`
	Dir            string   `json:"dir,omitempty"`
	TimeoutSeconds int      `json:"timeout_seconds,omitempty"`
	// Stdin is what run's command reads (what was piped into mewla
	// computers run), so a secret reaches it without an argument.
	Stdin []byte `json:"stdin,omitempty"`
	// Rules, when set, replaces the rules of Computer (this one when empty);
	// "" clears them.
	Rules *string `json:"rules,omitempty"`
	// All lists replaced identities too.
	All bool `json:"all,omitempty"`
	// Deny takes back the person's yes (allow).
	Deny bool `json:"deny,omitempty"`
}

type Result struct {
	Computers []PeerView `json:"computers,omitempty"`
	Computer  *PeerView  `json:"computer,omitempty"`
	Invite    string     `json:"invite,omitempty"`
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
	// File and Data answer ls and read; Truncated says Data stops before the
	// end of the file.
	File      *FileInfo  `json:"file,omitempty"`
	Data      []byte     `json:"data,omitempty"`
	Truncated bool       `json:"truncated,omitempty"`
	Run       *RunResult `json:"run,omitempty"`
	// SignIn answers login (signin.go).
	SignIn *SignInResult `json:"sign_in,omitempty"`
	// Rules answers rules, and list for this computer; RulesBy who wrote them.
	Rules   *string `json:"rules,omitempty"`
	RulesBy string  `json:"rules_by,omitempty"`
	// RulesSession is the Session that wrote them, when one did.
	RulesSession actor.Actor `json:"rules_session,omitzero"`
	// Removed are the computers a Session removed here, newest first (list).
	Removed []RemovedPeer `json:"removed,omitempty"`
}

// RemovedPeer is a computer a Session removed, kept (the last removedKeep) so
// the app can say who removed it and when. The person's removals are not kept.
type RemovedPeer struct {
	Name      string      `json:"name"`
	DaemonID  string      `json:"daemon_id,omitempty"`
	RemovedAt time.Time   `json:"removed_at"`
	RemovedBy actor.Actor `json:"removed_by"`
}

const removedKeep = 20

type PeerView struct {
	Name      string `json:"name"`
	DaemonID  string `json:"daemon_id,omitempty"`
	DeviceID  string `json:"device_id,omitempty"`
	Direction string `json:"direction"`
	Online    bool   `json:"online"`
	// NotAnswering: its channel is open but nothing comes back over it, so
	// it is not Online; the channel is opened anew if that goes on.
	NotAnswering bool `json:"not_answering,omitempty"`
	// Direct is the local-network address calls cross beside URL, while the
	// two computers share a network.
	Direct    string     `json:"direct,omitempty"`
	LastSeen  *time.Time `json:"last_seen,omitempty"`
	Version   string     `json:"version,omitempty"`
	Protocol  int        `json:"protocol,omitempty"`
	Caps      *Caps      `json:"caps,omitempty"`
	URL       string     `json:"url,omitempty"`
	LastError string     `json:"last_error,omitempty"`
	// Drops is how often its channel ended in the last 10 minutes: online
	// with drops is a link that keeps reconnecting.
	Drops int `json:"drops,omitempty"`
	// OpenRequests is the count the computer last reported over its live
	// channel; only while Online. Absent when offline or not reported.
	OpenRequests *int `json:"open_requests,omitempty"`
	// ReplacedBy names the entry that took this one's place: the same
	// computer under a new identity (a reinstall, a new state), paired after
	// this one was last heard from. list leaves it out unless asked (All).
	ReplacedBy string `json:"replaced_by,omitempty"`
	// Allowed: the person said yes to this pair here, so that computer may
	// start Workers, read files and run commands on this one. AllowedThere is
	// the same on the other computer, as it last said (absent: unknown).
	Allowed      bool  `json:"allowed"`
	AllowedThere *bool `json:"allowed_there,omitempty"`
	// AddedBy and AllowedBy are the Session that paired this computer here and
	// the one that said yes to it; absent when the person did.
	AddedBy   actor.Actor `json:"added_by,omitzero"`
	AllowedBy actor.Actor `json:"allowed_by,omitzero"`
	// AllowedAt is when that yes was said, set with AllowedBy.
	AllowedAt *time.Time `json:"allowed_at,omitempty"`
	// AddedAt is when it was paired here, set with AddedBy.
	AddedAt *time.Time `json:"added_at,omitempty"`
	// Load is how busy it is, as it last said; only while Online, and only
	// from a computer this one may use that knows the call (load.go).
	Load *Load `json:"load,omitempty"`
	// added is when this entry was paired.
	added time.Time
}
