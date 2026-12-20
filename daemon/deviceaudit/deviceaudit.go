// Package deviceaudit keeps who asked to pair, who was let in, and what each
// paired device did, in device-audit.jsonl in the state directory. It
// outlives a revoke: the record of a device is the evidence after it is gone
// (security report 12-20: a revoke deleted the only trace, and refused asks
// left none).
//
// One JSON object a line, appended; at maxSize the file moves to .1 (the one
// before is dropped), so about 2 x maxSize is kept. What anyone on the
// internet can cause (a refused ask, a refused request) goes to its own file,
// device-audit-refused.jsonl, so it can never rotate away the record of who
// paired, what they did and who was revoked.
package deviceaudit

import (
	"bufio"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	FileName        = "device-audit.jsonl"
	RefusedFileName = "device-audit-refused.jsonl"
	maxSize         = 4 << 20
)

// Events.
const (
	PairAsked      = "pair_asked"       // a browser asked while Add a browser was open
	PairRefused    = "pair_refused"     // a browser asked and was refused (Detail: closed, limited, busy, invalid)
	WindowOpened   = "pair_window_open" // Add a browser opened (By)
	WindowClosed   = "pair_window_shut" // Add a browser closed (By; Detail: why)
	PairWrongCode  = "pair_wrong_code"  // a code typed that matched no browser
	PairApproved   = "pair_approved"    // a browser let in by its code
	PairDenied     = "pair_denied"      // a waiting browser refused or expired (Detail)
	Paired         = "paired"           // a device's key became trusted (any way)
	PairLink       = "pair_link"        // a pairing link was used, from where
	Revoked        = "revoked"          // a device's key was removed
	Restored       = "restored"         // a device the person had just revoked was trusted again (Undo)
	Renamed        = "renamed"          // the person named a device (Name; Detail: the old name)
	Connected      = "connected"        // a device opened its connection
	Disconnected   = "disconnected"     // ... and closed it (Detail: what it sent)
	SignedRequest  = "request"          // a device's signed request (Detail: purpose), at most one a purpose per 10 minutes
	RefusedRequest = "refused"          // a request with a device key that was refused (Detail: why)
)

// Entry is one line. Fields a browser sent (Name, UserAgent, Origin) are its
// own word, kept as given (bounded).
type Entry struct {
	At        time.Time `json:"at"`
	Event     string    `json:"event"`
	DeviceID  string    `json:"device_id,omitempty"`
	Name      string    `json:"name,omitempty"`
	IP        string    `json:"ip,omitempty"`
	Via       string    `json:"via,omitempty"`
	UserAgent string    `json:"user_agent,omitempty"`
	Origin    string    `json:"origin,omitempty"`
	By        string    `json:"by,omitempty"`
	Detail    string    `json:"detail,omitempty"`
}

var mu sync.Mutex

// Append writes entry under stateDir; a failure is returned, never fatal to
// the caller's action.
func Append(stateDir string, entry Entry) error {
	if strings.TrimSpace(stateDir) == "" {
		return errors.New("no state directory")
	}
	if entry.At.IsZero() {
		entry.At = time.Now().UTC()
	}
	entry.Name, entry.UserAgent, entry.Origin, entry.Detail = clip(entry.Name, 128), clip(entry.UserAgent, 512), clip(entry.Origin, 256), clip(entry.Detail, 512)
	line, err := json.Marshal(entry)
	if err != nil {
		return err
	}
	path := filepath.Join(stateDir, FileName)
	if entry.Event == PairRefused || entry.Event == RefusedRequest {
		path = filepath.Join(stateDir, RefusedFileName)
	}
	mu.Lock()
	defer mu.Unlock()
	if info, err := os.Stat(path); err == nil && info.Size() >= maxSize {
		_ = os.Rename(path, path+".1")
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	_, err = file.Write(append(line, '\n'))
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	return err
}

// Read returns the kept entries of both files, oldest first; deviceID "" is
// every device.
func Read(stateDir, deviceID string) ([]Entry, error) {
	path, refused := filepath.Join(stateDir, FileName), filepath.Join(stateDir, RefusedFileName)
	var out []Entry
	for _, name := range []string{path + ".1", path, refused + ".1", refused} {
		file, err := os.Open(name)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		scanner := bufio.NewScanner(file)
		scanner.Buffer(make([]byte, 64<<10), 64<<10)
		for scanner.Scan() {
			var entry Entry
			if json.Unmarshal(scanner.Bytes(), &entry) != nil {
				continue
			}
			if deviceID == "" || entry.DeviceID == deviceID {
				out = append(out, entry)
			}
		}
		file.Close()
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].At.Before(out[j].At) })
	return out, nil
}

func clip(value string, n int) string {
	value = strings.TrimSpace(value)
	if len(value) <= n {
		return value
	}
	return strings.ToValidUTF8(value[:n], "")
}
