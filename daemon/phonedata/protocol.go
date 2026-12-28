// Package phonedata is how this computer asks the person's phone for data that lives there. Each kind (health
// first) is connected by the person on the phone, through the system's own sheet, for this one computer, and is
// taken back there. The phone's App holds one signed WebSocket to the current computer (/phone/data) while it is
// open; with the App away a data-only push asks it to connect, answer and hang up, so nothing runs in between.
//
// It is not Phone use (daemon/phone): no agent holds the phone, nothing is tapped, no helper is needed, and any
// number of questions may be under way. Everything below is the wire contract; the App mirrors it in
// client/android/phonedata.
package phonedata

import "encoding/json"

// Version is the protocol version a phone announces in Hello.
const Version = 1

// Frame types, in the "type" field of every JSON text frame on /phone/data.
const (
	TypeHello      = "hello"      // phone -> daemon, first frame: what is connected
	TypeKinds      = "kinds"      // phone -> daemon, when that changes
	TypeResult     = "result"     // phone -> daemon, answers one request
	TypeRequest    = "request"    // daemon -> phone
	TypeDisconnect = "disconnect" // daemon -> phone: the person turned kinds off on this side
	TypeComputer   = "computer"   // daemon -> phone, once the line is up: what this computer is
)

// Kinds of phone data. A new one is a name here, its tools and their handlers in this package, and a Kind in the App.
const (
	KindContacts      = "contacts"
	KindSMS           = "sms"
	KindCallLog       = "call_log"
	KindCalendar      = "calendar"
	KindHealth        = "health"
	KindLocation      = "location"
	KindPhotos        = "photos"
	KindFiles         = "files"
	KindNotifications = "notifications"
	KindAppUse        = "app_use"
	KindCalling       = "calling"
	KindAudio         = "audio"
	KindCamera        = "camera"
	KindMicrophone    = "microphone"
	KindNowPlaying    = "now_playing"
	KindAlarms        = "alarms"
	KindQuiet         = "quiet"
)

// Result codes, in Result.Code when OK is false.
const (
	CodeNotConnected = "not_connected" // the person has not connected this kind (any more)
	CodeTakenBack    = "taken_back"    // connected, but the system's permission is gone
	CodeOpenApp      = "open_app"      // the system lets Mewla read this only while it is open on the phone
	CodeLocked       = "locked"        // the phone keeps this shut until it is unlocked
	CodeUnsupported  = "unsupported"   // this phone has no such data
	CodeFailed       = "failed"        // Error says what happened
	CodeAway         = "phone_away"    // raised here: the phone did not answer
	CodeBad          = "invalid_request"
)

// WebSocket close codes, the same as /phone/device's.
const (
	CloseReplaced    = 4001
	CloseUnsupported = 4002
	CloseProtocol    = 4003
	// CloseUnpaired is the policy violation of RFC 6455, as for a phone found unpaired later (daemon/server/phone.go).
	CloseUnpaired = 1008
)

// KindState is one kind the person connected to this computer.
type KindState struct {
	Kind string `json:"kind"`
	// Since is when they tapped Connect, in Unix milliseconds: a disconnect here is undone only by a later tap.
	Since int64 `json:"since"`
	// Allowed are the parts of it the system lets Mewla read now, in the kind's own words ("steps").
	Allowed []string `json:"allowed,omitempty"`
	// Background: it can be read with Mewla closed.
	Background bool `json:"background,omitempty"`
}

// Hello is the phone's first frame.
type Hello struct {
	Type       string      `json:"type"`
	Version    int         `json:"version"`
	Model      string      `json:"model"`
	SDK        int         `json:"sdk"`
	AppVersion string      `json:"app_version"`
	Timezone   string      `json:"timezone,omitempty"`
	Kinds      []KindState `json:"kinds"`
	// Device is the paired device the connection authenticated as; the server sets it.
	Device string `json:"-"`
}

// Kinds is a change of what is connected.
type Kinds struct {
	Type  string      `json:"type"`
	Kinds []KindState `json:"kinds"`
}

// Request asks the phone for one thing of one kind.
type Request struct {
	Type string          `json:"type"`
	ID   string          `json:"id"`
	Kind string          `json:"kind"`
	Args json.RawMessage `json:"args,omitempty"`
}

// Result answers one Request.
type Result struct {
	Type  string          `json:"type"`
	ID    string          `json:"id"`
	OK    bool            `json:"ok"`
	Code  string          `json:"code,omitempty"`
	Error string          `json:"error,omitempty"`
	Data  json.RawMessage `json:"data,omitempty"`
}

// Disconnect names the kinds the person turned off on the computer's side.
type Disconnect struct {
	Type  string   `json:"type"`
	Kinds []string `json:"kinds"`
}

// Computer tells the phone which kinds this computer knows: its row says so when a newer App has more. An older App ignores it.
type Computer struct {
	Type  string   `json:"type"`
	Kinds []string `json:"kinds"`
	// Off: the person switched the Extension off here, so the phone keeps nothing for this computer.
	Off bool `json:"off"`
}

// Error is a refusal or failure with a Code; its message is written for the agent that asked.
type Error struct {
	Code    string
	Message string
}

func (e *Error) Error() string { return e.Message }

func (e *Error) Is(target error) bool {
	t, ok := target.(*Error)
	return ok && t.Code == e.Code
}

// Conn is the daemon's end of the phone's WebSocket.
type Conn interface {
	Send(frame []byte) error
	Close(code int, reason string)
}
