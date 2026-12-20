package server

import (
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"net/http"

	"github.com/daoleno/mewla/daemon/auth"
	"github.com/daoleno/mewla/daemon/clientaddr"
	"github.com/daoleno/mewla/daemon/deviceaudit"
	"github.com/daoleno/mewla/daemon/enrollment"
)

// requestAuditEvery keeps one line a device and purpose this often: enough to
// say what a device used and when, without a line for every request.
const requestAuditEvery = 10 * time.Minute

type deviceAuditDedupe struct {
	mu   sync.Mutex
	seen map[string]time.Time
}

func (d *deviceAuditDedupe) first(key string, now time.Time) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.seen == nil {
		d.seen = map[string]time.Time{}
	}
	if last, ok := d.seen[key]; ok && now.Sub(last) < requestAuditEvery {
		return false
	}
	d.seen[key] = now
	if len(d.seen) > 4096 {
		for k, at := range d.seen {
			if now.Sub(at) >= requestAuditEvery {
				delete(d.seen, k)
			}
		}
	}
	return true
}

// SetDeviceAudit turns on what this server itself writes to the device audit
// (connections, signed and refused requests, pairing links); the daemon does
// at start. Off, as in a test's server, nothing is written after a request
// returns (a connection's end comes later, into a test's removed TempDir).
func (s *Server) SetDeviceAudit(on bool) { s.deviceAuditOn.Store(on) }

// audit appends to this computer's device audit (deviceaudit); a failure
// never stops what it records.
func (s *Server) audit(entry deviceaudit.Entry) {
	if s.auth == nil || !s.deviceAuditOn.Load() {
		return
	}
	_ = deviceaudit.Append(s.auth.StorageDir(), entry)
}

// requestOrigin is where a request came from: its client address (through
// the relay, the one it reported), how it got here, and its User-Agent.
func requestOrigin(r *http.Request) auth.PairedFrom {
	from := auth.PairedFrom{Via: enrollment.ViaWords(clientaddr.Path(r)), UserAgent: r.UserAgent()}
	if ip := clientaddr.IP(r); ip != nil {
		from.IP = ip.String()
	}
	return from
}

// auditSignedRequest notes a device's accepted signed request, one a purpose
// every requestAuditEvery.
func (s *Server) auditSignedRequest(r *http.Request, device *auth.TrustedDevice, purpose string) {
	if device == nil || !s.auditDedupe.first(device.ID+"|"+purpose, time.Now()) {
		return
	}
	from := requestOrigin(r)
	s.audit(deviceaudit.Entry{Event: deviceaudit.SignedRequest, DeviceID: device.ID, Name: device.Name, IP: from.IP, Via: from.Via, Detail: auditPurpose(purpose) + " " + r.Method + " " + r.URL.Path})
}

// auditPurpose keeps a purpose short: a hash in it says nothing to a person.
func auditPurpose(purpose string) string {
	if i := strings.Index(purpose, ":sha256="); i >= 0 {
		purpose = purpose[:i]
	}
	if len(purpose) > 80 {
		purpose = purpose[:80]
	}
	return purpose
}

// connectionSummary says what a connection carried: how long, and its
// message types by count ("terminal_input×120 subscribe×4").
func connectionSummary(age time.Duration, types map[string]int) string {
	names := make([]string, 0, len(types))
	for name := range types {
		names = append(names, name)
	}
	sort.Slice(names, func(i, j int) bool {
		if types[names[i]] != types[names[j]] {
			return types[names[i]] > types[names[j]]
		}
		return names[i] < names[j]
	})
	if len(names) > 16 {
		names = names[:16]
	}
	parts := []string{"after " + age.Round(time.Second).String()}
	for _, name := range names {
		parts = append(parts, fmt.Sprintf("%s×%d", name, types[name]))
	}
	return strings.Join(parts, " ")
}

// DeviceAdded tells every connected app, and every phone by push, that a
// device was paired: who and from where, with Revoke in the app.
func (s *Server) DeviceAdded(device *auth.TrustedDevice, from auth.PairedFrom) {
	if device == nil || device.Kind == auth.DeviceKindComputer {
		return
	}
	s.broadcastJSON(map[string]any{"type": "device_added", "device_id": device.ID, "name": device.Name, "ip": from.IP, "via": from.Via, "at": time.Now().UTC()})
	pusher, ok := s.pusher.(interface {
		NotifyDeviceAdded(deviceID, title, body string) error
	})
	if !ok || s.pusher == nil {
		return
	}
	where := strings.Join(nonEmpty(from.IP, from.Via), " · ")
	body := "If this wasn't you, revoke it."
	if where != "" {
		body = "From " + where + ". " + body
	}
	title := device.Name + " was paired"
	s.sendPush(func() error { return pusher.NotifyDeviceAdded(device.ID, title, body) }, func(err error) { logPushFailure("device-added", "device="+device.ID, err) })
}

func nonEmpty(values ...string) []string {
	out := values[:0:0]
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			out = append(out, value)
		}
	}
	return out
}
