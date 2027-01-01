package push

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/daoleno/mewla/daemon/applog"
	"github.com/daoleno/mewla/daemon/asks"
	"github.com/daoleno/mewla/daemon/genui"
	"github.com/daoleno/mewla/daemon/lazyre"
	"github.com/daoleno/mewla/daemon/work"
)

const (
	expoPushURL     = "https://exp.host/--/api/v2/push/send"
	expoReceiptsURL = "https://exp.host/--/api/v2/push/getReceipts"

	// errDeviceNotRegistered is Expo's word for a token its provider (FCM or
	// APNs) no longer accepts: the app was uninstalled or lost its permission.
	errDeviceNotRegistered = "DeviceNotRegistered"
)

var (
	ErrNoRegistration = errors.New("no push token registered")
	// ErrCredentials means Expo has no usable FCM or APNs credential for the
	// registered app. The client reports it once per token itself, so a phone
	// whose platform has no credential yet does not report (and raise a Watch
	// problem) on every push.
	ErrCredentials = errors.New("push credentials unavailable")
	// ErrDeviceGone means Expo says the device's token is no longer accepted;
	// the client has dropped it and reported that once.
	ErrDeviceGone = errors.New("push device no longer registered")
	// A summary read off a terminal can start with the log line's timestamp.
	notificationTimestampPrefix = lazyre.New(`^\d{4}[/-]\d{2}[/-]\d{2}[ T]\d{2}:\d{2}:\d{2}\s*`)
)

// maxNotificationBodyRunes is how much of a summary a lock screen shows
// without cutting a word the person needs.
const maxNotificationBodyRunes = 110

// Client sends push notifications via Expo Push API.
type Client struct {
	httpClient *http.Client
	mu         sync.RWMutex
	// registrations are the paired devices' Expo push tokens, by device ID: a
	// notification goes to every phone that asked for them.
	registrations map[string]registration
	// liveDevices are the devices that asked for live state; a re-registration
	// does not change it, and ForgetDevice drops it.
	liveDevices map[string]bool
	// liveRefresh are those of them where another app reads the live counts.
	liveRefresh map[string]bool
	// storePath keeps the registrations across restarts (store.go); "" keeps them in memory only.
	storePath string
	observer  Observer

	receiptDelays    []time.Duration
	credentialLogged map[string]bool
	receiptMu        sync.Mutex
	pending          []pendingReceipt
	receiptTimer     *time.Timer
}

type registration struct {
	deviceID     string
	token        string
	serverRef    string // Opaque client-side server identifier for notification routing
	locale, zone string
	platform     string // "android" or "ios" once the device said so
	// quiet is a device that turned strong calendar alerts off.
	quiet bool
}

func (r registration) chinese() bool { return strings.HasPrefix(strings.ToLower(r.locale), "zh") }

// New creates a push notification client.
func New() *Client {
	return &Client{
		httpClient:    &http.Client{Timeout: 10 * time.Second},
		receiptDelays: defaultReceiptDelays,
	}
}

// SetRegistration records a device's Expo push token and client-provided
// server reference. A device registers again on every connection, replacing
// its earlier entry; a token a different device held before is that install's
// and moves with it.
func (c *Client) SetRegistration(deviceID, token, serverRef string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if token == "" {
		return
	}
	for id, existing := range c.registrations {
		if id != deviceID && existing.token == token {
			delete(c.registrations, id)
		}
	}
	if c.registrations == nil {
		c.registrations = map[string]registration{}
	}
	previous := c.registrations[deviceID]
	c.registrations[deviceID] = registration{deviceID: deviceID, token: token, serverRef: serverRef, platform: previous.platform, quiet: previous.quiet, locale: previous.locale, zone: previous.zone}
	c.saveLocked()
}

// ForgetDevice drops a device's registration, such as a revoked one's: it must
// not keep hearing what its agents say.
func (c *Client) ForgetDevice(deviceID string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.registrations, deviceID)
	delete(c.liveDevices, deviceID)
	delete(c.liveRefresh, deviceID)
	c.saveLocked()
}

// SetDevice records what a device said about itself in its latest
// registration: its platform ("android" or "ios") and whether it wants strong
// calendar alerts. It does nothing for a device that has no token yet.
func (c *Client) SetDevice(deviceID, platform, locale, zone string, strongAlerts bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	r, ok := c.registrations[deviceID]
	if !ok {
		return
	}
	r.locale, r.zone = locale, zone
	r.platform, r.quiet = strings.ToLower(strings.TrimSpace(platform)), !strongAlerts
	c.registrations[deviceID] = r
	c.saveLocked()
}

// HasToken returns true if any device has a push token registered.
func (c *Client) HasToken() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return len(c.registrations) > 0
}

// Message represents a push notification.
type Message struct {
	Title    string            `json:"title"`
	Body     string            `json:"body"`
	Data     map[string]string `json:"data,omitempty"`
	Priority string            `json:"priority,omitempty"` // "high" or "default"
	Sound    string            `json:"sound,omitempty"`
	// ChannelID overrides the Android channel the notification is filed in.
	ChannelID string `json:"-"`
	// InterruptionLevel is iOS's: "time-sensitive" breaks through Focus.
	InterruptionLevel string `json:"-"`
	// DataOnly sends no title, body, sound or channel, so the phone shows
	// nothing by itself and its app code posts the notification (Android).
	// Title and Body travel in data. TTL, when set, is in seconds.
	DataOnly bool `json:"-"`
	TTL      int  `json:"-"`
	// CollapseID makes a newer notification with the same id replace the
	// older one on the phone instead of stacking beside it: Expo's collapseId
	// on iOS, tag on Android. ThreadID is iOS's visual grouping. Both are
	// ignored for DataOnly messages, which the app posts itself.
	CollapseID string `json:"-"`
	ThreadID   string `json:"-"`
}

// Send sends a push notification to every registered device.
func (c *Client) Send(msg Message) error {
	return c.dispatch(KindOther, func(registration) Message { return msg })
}

// snapshot returns the registrations in a stable order.
func (c *Client) snapshot() []registration {
	c.mu.RLock()
	defer c.mu.RUnlock()
	out := make([]registration, 0, len(c.registrations))
	for _, r := range c.registrations {
		out = append(out, r)
	}
	slices.SortFunc(out, func(a, b registration) int { return strings.Compare(a.deviceID, b.deviceID) })
	return out
}

// dispatch builds one notification for every registered device, sends each and
// tells the observer what became of it: one event for the notification, with
// one id every device's copy carries, so a tap on any phone answers it. Without
// a registration nothing is sent, but the observer still hears of the
// notification that would have been. It succeeds when any device took the
// notification; when none did, the returned error carries every device's
// failure.
func (c *Client) dispatch(kind string, build func(registration) Message) error {
	registrations := c.snapshot()
	event := Sent{ID: newNotificationID(), Kind: kind, At: time.Now().UTC()}
	if len(registrations) == 0 {
		msg := build(registration{})
		event.Title, event.Body, event.Priority, event.Refs = msg.Title, msg.Body, msg.Priority, msg.Data
		event.Outcome, event.Reason = OutcomeNotSent, ReasonNoRegistration
		c.observeSent(event)
		return ErrNoRegistration
	}
	// Watch judges and learns from one record per notification, however many
	// phones got it; the delivery receipt it hears of is the first device's
	// that Expo accepted.
	receipt := &receiptClaim{id: event.ID}
	var failures []error
	var first submitResult
	accepted := false
	for index, registration := range registrations {
		msg := build(registration)
		if index == 0 {
			event.Title, event.Body, event.Priority, event.Refs = msg.Title, msg.Body, msg.Priority, msg.Data
		}
		result, err := c.deliver(event.ID, receipt, registration, msg)
		if err == nil {
			accepted = true
			continue
		}
		if len(failures) == 0 {
			first = result
		}
		failures = append(failures, err)
	}
	if accepted {
		event.Outcome = OutcomeAccepted
	} else {
		event.Outcome, event.Reason, event.Detail = first.outcome, first.reason, first.detail
	}
	c.observeSent(event)
	if len(failures) == len(registrations) {
		if len(failures) == 1 {
			return failures[0]
		}
		return errors.Join(failures...)
	}
	for _, err := range failures {
		// A device whose credentials or registration is gone was logged when
		// it was found out; saying it on every push would only repeat it.
		if !errors.Is(err, ErrCredentials) && !errors.Is(err, ErrDeviceGone) {
			logger.Warn("a device did not get the notification", applog.Err(err), slog.Int("devices", len(registrations)))
		}
	}
	return nil
}

// receiptClaim hands a notification's id to the first delivery receipt that
// asks for it.
type receiptClaim struct {
	mu    sync.Mutex
	id    string
	taken bool
}

func (r *receiptClaim) take() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.taken {
		return ""
	}
	r.taken = true
	return r.id
}

// deliver sends one device's copy. The id in its payload is the
// notification's, which the app reports back on a tap.
func (c *Client) deliver(id string, receipt *receiptClaim, registration registration, msg Message) (submitResult, error) {
	data := make(map[string]string, len(msg.Data)+1)
	for key, value := range msg.Data {
		data[key] = value
	}
	data[dataNotificationID] = id
	msg.Data = data
	return c.submit(registration.token, msg, receipt)
}

// collapseKey fits an id to APNs's 64-byte apns-collapse-id limit.
func collapseKey(id string) string {
	if len(id) <= 64 {
		return id
	}
	sum := sha256.Sum256([]byte(id))
	return "h:" + hex.EncodeToString(sum[:])[:32]
}

func (c *Client) sendTo(token string, msg Message) error {
	_, err := c.submit(token, msg, nil)
	return err
}

// submitResult is what Expo's ticket said, in words the observer can keep.
type submitResult struct {
	outcome string
	reason  string
	detail  string
}

func failedResult(reason, detail string) submitResult {
	return submitResult{outcome: OutcomeFailed, reason: reason, detail: detail}
}

// receipt, when not nil, lends the notification id to the delivery receipt of
// the first copy Expo accepts.
func (c *Client) submit(token string, msg Message, receipt *receiptClaim) (submitResult, error) {
	payload := map[string]any{
		"to":    token,
		"title": msg.Title,
		"body":  msg.Body,
		"sound": "default",
		// The channel the app creates for alerts (importance max).
		"channelId": firstNonEmpty(msg.ChannelID, "mewla-agents"),
	}
	if msg.DataOnly {
		// No channelId either: Expo turns it into an FCM notification block and
		// a phone whose app is not running would show that instead of waking
		// the app's service (see SendLive).
		delete(payload, "title")
		delete(payload, "body")
		delete(payload, "sound")
		delete(payload, "channelId")
		data := make(map[string]string, len(msg.Data)+2)
		for key, value := range msg.Data {
			data[key] = value
		}
		data["title"], data["body"] = msg.Title, msg.Body
		msg.Data = data
	}
	if !msg.DataOnly {
		if id := collapseKey(msg.CollapseID); id != "" {
			payload["collapseId"] = id
			payload["tag"] = id
		}
		if msg.ThreadID != "" {
			payload["threadId"] = msg.ThreadID
		}
	}
	if msg.Priority != "" {
		payload["priority"] = msg.Priority
	}
	if msg.InterruptionLevel != "" {
		payload["interruptionLevel"] = msg.InterruptionLevel
	}
	if msg.TTL > 0 {
		payload["ttl"] = msg.TTL
	}
	if msg.Data != nil {
		payload["data"] = msg.Data
	}

	body, err := json.Marshal(payload)
	if err != nil {
		return failedResult("marshal", ""), fmt.Errorf("marshal push: %w", err)
	}

	respBody, status, err := c.post(expoPushURL, body)
	if err != nil {
		return failedResult("network", ""), fmt.Errorf("send push: %w", err)
	}
	if status != http.StatusOK {
		problem := describeAPIErrors(respBody, token)
		return failedResult(fmt.Sprintf("http_%d", status), strings.TrimPrefix(problem, ": ")), fmt.Errorf("push API returned %d%s", status, problem)
	}
	var response struct {
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(respBody, &response); err != nil {
		return failedResult("bad_ticket", ""), fmt.Errorf("decode push ticket: %w", err)
	}
	// One message answers with one ticket object; a batch would answer with a list.
	var ticket expoTicket
	if err := json.Unmarshal(response.Data, &ticket); err != nil {
		return failedResult("bad_ticket", ""), fmt.Errorf("decode push ticket: %w", err)
	}
	if ticket.Status != "ok" {
		if ticket.Details.Error == errDeviceNotRegistered {
			c.dropToken(token)
		}
		problem := describeProblem(ticket.Details.Error, ticket.Message, token) + receiptHint(ticket.Details.Error)
		result := failedResult(firstNonEmpty(ticket.Details.Error, "rejected"), strings.TrimPrefix(problem, ": "))
		if isCredentialError(ticket.Details.Error) {
			c.logCredentialFailureOnce(token, "send"+problem)
			return result, fmt.Errorf("push API rejected notification%s: %w", problem, ErrCredentials)
		}
		if ticket.Details.Error == errDeviceNotRegistered {
			return result, fmt.Errorf("push API rejected notification%s: %w", problem, ErrDeviceGone)
		}
		return result, fmt.Errorf("push API rejected notification%s", problem)
	}
	notificationID := ""
	if receipt != nil {
		notificationID = receipt.take()
	}
	c.trackReceipt(ticket.ID, token, notificationID)
	return submitResult{outcome: OutcomeAccepted}, nil
}

func newNotificationID() string {
	var raw [8]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return fmt.Sprintf("n_%x", time.Now().UnixNano())
	}
	return "n_" + hex.EncodeToString(raw[:])
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

func (c *Client) post(url string, body []byte) ([]byte, int, error) {
	req, err := http.NewRequest("POST", url, bytes.NewReader(body))
	if err != nil {
		return nil, 0, fmt.Errorf("create request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	respBody, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if err != nil {
		return nil, 0, err
	}
	return respBody, resp.StatusCode, nil
}

// WorkerNotice is what a Worker notification says, as the sender knows it.
type WorkerNotice struct {
	WorkerID string
	// Window is the Worker's Session name, which names it in the title. It
	// can be a command path; only its last element is shown.
	Window string
	// Summary is the Worker's one-line state.
	Summary string
	// Heading and Sentence word a Worker stopped at a prompt: what follows its
	// name in the title, and the body, shown whole instead of Summary.
	Heading  string
	Sentence string
}

// label is the short name a title carries: the window name's last path
// element, or the Worker's ID when it has none.
func (n WorkerNotice) label() string {
	window := strings.TrimSpace(n.Window)
	if parts := strings.FieldsFunc(window, func(r rune) bool { return r == '/' || r == '\\' }); len(parts) > 0 {
		return parts[len(parts)-1]
	}
	return strings.TrimSpace(n.WorkerID)
}

func normalizeNotificationSummary(summary string) string {
	collapsed := notificationTimestampPrefix.ReplaceAllString(strings.Join(strings.Fields(genui.Readable(asks.Readable(summary))), " "), "")
	if collapsed == "" {
		return ""
	}

	runes := []rune(collapsed)
	if len(runes) <= maxNotificationBodyRunes {
		return collapsed
	}

	return string(runes[:maxNotificationBodyRunes-3]) + "..."
}

func buildNotificationBody(summary, fallback string) string {
	normalized := normalizeNotificationSummary(summary)
	if normalized != "" {
		return normalized
	}
	return fallback
}

func notificationData(workerID, serverRef string) map[string]string {
	return map[string]string{
		"worker_id": workerID,
		"screen":    "terminal",
		"server_id": serverRef,
	}
}

// workerMessage is the notification for a Worker that became blocked, failed or done.
func workerMessage(kind string, notice WorkerNotice, serverRef string) Message {
	label := notice.label()
	// One notification per Worker on the phone: a newer one replaces the
	// older, so a second "needs input" never stacks beside the first.
	message := Message{
		Data:       notificationData(notice.WorkerID, serverRef),
		CollapseID: "worker:" + notice.WorkerID,
		ThreadID:   "worker:" + notice.WorkerID,
	}
	switch kind {
	case KindWorkerBlocked:
		message.Title, message.Body, message.Priority = label+" needs input", buildNotificationBody(notice.Summary, "Waiting for your response."), "high"
		// Its question opens in Needs you, to answer there; an app that does not know the field opens the Session.
		message.Data["request"] = "session:" + notice.WorkerID
		if label == "" {
			message.Title = "Agent needs input"
		}
		if notice.Sentence != "" {
			if label == "" {
				label = "Agent"
			}
			message.Title, message.Body = label+" "+notice.Heading, notice.Sentence
		}
	case KindWorkerFailed:
		message.Title, message.Body, message.Priority = label+" failed", buildNotificationBody(notice.Summary, "Check the terminal for details."), "high"
		if label == "" {
			message.Title = "Agent failed"
		}
	default:
		message.Title, message.Body, message.Priority = label+" finished", buildNotificationBody(notice.Summary, "Session completed."), "default"
		if label == "" {
			message.Title = "Agent finished"
		}
	}
	return message
}

// WorkerMessageText is the title and body a Worker notification of kind would
// carry, for recording a notification that was held back.
func WorkerMessageText(kind string, notice WorkerNotice) (title, body string) {
	message := workerMessage(kind, notice, "")
	return message.Title, message.Body
}

// NotifyWorker sends the notification for a Worker that became blocked or
// failed (high priority) or done (neutral); kind is KindWorkerBlocked,
// KindWorkerFailed or KindWorkerDone.
func (c *Client) NotifyWorker(kind string, notice WorkerNotice) error {
	return c.dispatch(kind, func(r registration) Message {
		return workerMessage(kind, notice, r.serverRef)
	})
}

// WithdrawWorker takes a Worker's blocked notification off every phone: its
// question was answered. The data-only push shows nothing; the app removes the
// notification filed under mewla_withdraw (on iOS best effort: a force-quit
// app is not woken).
func (c *Client) WithdrawWorker(workerID string) error {
	targets := c.snapshot()
	if len(targets) == 0 {
		return ErrNoRegistration
	}
	var failures []error
	for _, r := range targets {
		data := notificationData(workerID, r.serverRef)
		data["mewla_withdraw"] = collapseKey("worker:" + workerID)
		// High wakes a dozing Android phone; APNs takes a background push only
		// at normal priority.
		priority := "high"
		if r.platform == "ios" {
			priority = "normal"
		}
		body, err := json.Marshal(map[string]any{"to": r.token, "data": data, "priority": priority, "contentAvailable": true})
		if err != nil {
			return fmt.Errorf("marshal withdraw: %w", err)
		}
		_, status, err := c.post(expoPushURL, body)
		if err == nil && status != http.StatusOK {
			err = fmt.Errorf("push API returned %d", status)
		}
		if err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

// NotifyWorkerNote tells the person something about one Worker; a tap opens its
// Session.
func (c *Client) NotifyWorkerNote(workerID, title, body string) error {
	return c.dispatch(KindOther, func(r registration) Message {
		return Message{Title: title, Body: buildNotificationBody(body, title), Data: notificationData(workerID, r.serverRef)}
	})
}

// NotifyDeviceAdded tells every phone that a device was paired with this
// computer: who, from where. The app shows it with Revoke.
func (c *Client) NotifyDeviceAdded(deviceID, title, body string) error {
	return c.dispatch(KindOther, func(r registration) Message {
		return Message{Title: title, Body: body, Priority: "high", Data: map[string]string{"screen": "device_added", "device_id": deviceID, "server_id": r.serverRef}}
	})
}

// BrainNotifier returns a sender for notifications that open the Brain
// thread, recorded under kind (KindBrainReply, KindWatchUrgent). The body is
// one line Brain chose to show; the message itself stays in Brain.
func (c *Client) BrainNotifier(kind string) func(threadID, title, body string) error {
	return func(threadID, title, body string) error {
		return c.dispatch(kind, func(r registration) Message {
			return Message{
				Title:    title,
				Body:     buildNotificationBody(body, "Brain has a question."),
				Priority: "high",
				Data: map[string]string{
					"brain_thread_id": threadID,
					"screen":          "brain",
					"server_id":       r.serverRef,
				},
			}
		})
	}
}

// A result can include a pairing link, a signed URL or an install token.
// Protect both the title and the result before splitting or shortening.
var privateNoticeLink = lazyre.New(`(?i)\b(?:mewla://[^\s]+|https?://[^\s?]+\?[^\s]+|Expo(?:nent)?PushToken\[[^]]*\])`)

func scheduledText(text string) string {
	text = genui.Readable(asks.Readable(text))
	text = privateNoticeLink.ReplaceAllString(text, "•••")
	return work.MaskSecrets(text)
}

func scheduledPreview(text string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(scheduledText(text)), "\n")
	body := normalizeNotificationSummary(line)
	for i, ch := range body {
		switch ch {
		case '。', '！', '？', '!', '?', '.', '…':
			end := i + len(string(ch))
			if ch == '.' && end < len(body) && body[end] != ' ' {
				continue
			}
			return body[:end]
		}
	}
	return body
}

// NotifyScheduledResult opens the captured Brain thread. Only the preview
// goes to the phone, never the Chat projection or a copy in the routing data.
func (c *Client) NotifyScheduledResult(title, status, threadID, resultID, text string) error {
	if status != "completed" && status != "failed" {
		return fmt.Errorf("invalid scheduled result status %q", status)
	}
	label := buildNotificationBody(scheduledText(title), "Scheduled Work")
	preview := scheduledPreview(text)
	return c.dispatch(KindScheduledResult, func(r registration) Message {
		title, body, priority := label, preview, "default"
		if status == "failed" {
			title, priority = label+" failed", "high"
			if r.chinese() {
				title = label + "失败"
			}
		}
		if body == "" {
			body = "Open Brain for details."
			if r.chinese() {
				body = "在大脑中查看详情。"
			}
		}
		return Message{
			Title:    title,
			Body:     body,
			Priority: priority,
			Data: map[string]string{
				"brain_message_id": resultID,
				"brain_thread_id":  threadID,
				"screen":           "brain",
				"server_id":        r.serverRef,
			},
		}
	})
}
