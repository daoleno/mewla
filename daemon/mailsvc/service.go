// Package mailsvc is Mewla's hosted mail service for agents: it receives
// mail for addresses on its own domain over SMTP and holds each message until
// the computer that owns the address fetches it. It never sends mail.
//
// It stands apart from the account service. It learns whose mailbox a request
// is for from the route grant the account service already signs for every
// signed-in computer (account, machine and daemon key, an hour at a time), and
// it checks that the request itself is signed by that daemon key. It never
// calls the account service, so trouble here cannot reach sign-in or the
// relay, and trouble there stops new grants only.
package mailsvc

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/daoleno/mewla/daemon/applog"
	"github.com/daoleno/mewla/daemon/auth"
	"github.com/daoleno/mewla/daemon/lazyre"
	"github.com/daoleno/mewla/daemon/linkproto"
	"github.com/daoleno/mewla/daemon/reqsign"
)

// Scheme is the dialect of daemon-signed requests to the mail service. A
// signature made for the account service never verifies here.
var Scheme = reqsign.Scheme{Name: "MewlaMachine", Domain: "mewla-mail-v1"}

// GrantHeader carries the account service's route grant for the signing key.
const GrantHeader = "X-Mewla-Grant"

// Defaults for Config's limits.
const (
	DefaultMaxMailboxesPerAccount = 50
	DefaultMaxMessageBytes        = 10 << 20
	DefaultMaxPerMailboxDay       = 200
	DefaultMaxPendingPerAccount   = 200 << 20
	DefaultRetention              = 24 * time.Hour
	// DefaultStandingRetention is how long mail to a standing address waits
	// for the operator's computers (a weekend with them off loses nothing).
	DefaultStandingRetention = 30 * 24 * time.Hour
	// ForgetAfter is how long after a mailbox closes the service still knows
	// whose it was; then only the bare address stays (never given out again).
	ForgetAfter       = 30 * 24 * time.Hour
	DefaultMailboxTTL = 7 * 24 * time.Hour
	MaxMailboxTTL     = 90 * 24 * time.Hour
	maxWait           = 50 * time.Second
	maxBatchMessages  = 50
	maxBatchBytes     = 24 << 20
)

// Config configures a Service.
type Config struct {
	Store *Store
	// Domain is the mail domain, such as mewlamail.com. Addresses are
	// <local>@Domain.
	Domain string
	// GrantKeys verify the account service's route grants.
	GrantKeys []ed25519.PublicKey
	Now       func() time.Time

	MaxMailboxesPerAccount int
	MaxMessageBytes        int64
	MaxPerMailboxDay       int
	MaxPendingPerAccount   int64
	// Retention is how long a message no computer fetched is kept.
	Retention time.Duration
	// StandingRetention is how long mail to a standing address is kept.
	StandingRetention time.Duration
	// OperatorAccountID is the Mewla account that owns the service. Mail to
	// the standing addresses (postmaster@, abuse@) goes to its computers, with
	// the same limits as any mailbox. Empty: those addresses are refused.
	OperatorAccountID string
}

// Service is the mail service.
type Service struct {
	config   Config
	verifier *reqsign.Verifier

	mu      sync.Mutex
	signals map[string]chan struct{} // machine id, or accountSignal(account id), -> closed on new mail
}

// New checks config and returns the service.
func New(config Config) (*Service, error) {
	if config.Store == nil {
		return nil, errors.New("mail: a store is required")
	}
	config.Domain = strings.ToLower(strings.Trim(strings.TrimSpace(config.Domain), "."))
	if !validDomain(config.Domain) {
		return nil, fmt.Errorf("mail: %q is not a mail domain", config.Domain)
	}
	if len(config.GrantKeys) == 0 {
		return nil, errors.New("mail: at least one grant public key is required")
	}
	if config.Now == nil {
		config.Now = time.Now
	}
	if config.MaxMailboxesPerAccount <= 0 {
		config.MaxMailboxesPerAccount = DefaultMaxMailboxesPerAccount
	}
	if config.MaxMessageBytes <= 0 {
		config.MaxMessageBytes = DefaultMaxMessageBytes
	}
	if config.MaxPerMailboxDay <= 0 {
		config.MaxPerMailboxDay = DefaultMaxPerMailboxDay
	}
	if config.MaxPendingPerAccount <= 0 {
		config.MaxPendingPerAccount = DefaultMaxPendingPerAccount
	}
	if config.Retention <= 0 {
		config.Retention = DefaultRetention
	}
	if config.StandingRetention <= 0 {
		config.StandingRetention = DefaultStandingRetention
	}
	return &Service{
		config: config,
		verifier: &reqsign.Verifier{
			Scheme: Scheme,
			Verify: auth.VerifyLinkSignature,
			// A signature's freshness is wall-clock time, whatever Now says.
			Now:      time.Now,
			KeyBytes: 32,
		},
		signals: map[string]chan struct{}{},
	}, nil
}

// Domain is the mail domain.
func (s *Service) Domain() string { return s.config.Domain }

// MaxMessageBytes is the largest message accepted.
func (s *Service) MaxMessageBytes() int64 { return s.config.MaxMessageBytes }

func (s *Service) now() time.Time { return s.config.Now() }

// Mailbox is one address as the API shows it.
type Mailbox struct {
	Address   string `json:"address"`
	CreatedAt int64  `json:"created_at_ms"`
	ExpiresAt int64  `json:"expires_at_ms"`
}

// Message is one waiting message as the API hands it to its computer.
type Message struct {
	ID         string `json:"id"`
	Address    string `json:"address"`
	ReceivedAt int64  `json:"received_at_ms"`
	MailFrom   string `json:"mail_from"`
	Size       int64  `json:"size"`
	// Raw is the RFC 5322 message, base64 (standard encoding).
	Raw string `json:"raw"`
}

// CreateRequest is the body of POST /v1/mailboxes.
type CreateRequest struct {
	// Hint starts the address's local part (letters, digits, hyphens); the
	// service always adds a random part.
	Hint       string `json:"hint,omitempty"`
	TTLSeconds int64  `json:"ttl_seconds,omitempty"`
}

// ExpiryRequest is the body of PUT /v1/mailboxes/{address}/expiry.
type ExpiryRequest struct {
	TTLSeconds int64 `json:"ttl_seconds"`
}

// InboxRequest is the body of POST /v1/inbox.
type InboxRequest struct {
	// WaitSeconds holds the request open until mail arrives (at most 50).
	WaitSeconds int `json:"wait_seconds,omitempty"`
}

// InboxResponse answers POST /v1/inbox.
type InboxResponse struct {
	Messages []Message `json:"messages"`
}

// AckRequest is the body of POST /v1/inbox/ack.
type AckRequest struct {
	IDs []string `json:"ids"`
}

// Handler serves the daemon API.
func (s *Service) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "domain": s.config.Domain})
	})
	mux.HandleFunc("POST /v1/mailboxes", s.signed(s.handleCreate))
	mux.HandleFunc("GET /v1/mailboxes", s.signed(s.handleList))
	mux.HandleFunc("PUT /v1/mailboxes/{address}/expiry", s.signed(s.handleExpiry))
	mux.HandleFunc("DELETE /v1/mailboxes/{address}", s.signed(s.handleRelease))
	mux.HandleFunc("GET /v1/standing", s.signed(s.handleStanding))
	mux.HandleFunc("POST /v1/inbox", s.signed(s.handleInbox))
	mux.HandleFunc("POST /v1/inbox/ack", s.signed(s.handleAck))
	return mux
}

type caller struct {
	AccountID string
	MachineID string
}

type callerKey struct{}

func callerOf(r *http.Request) caller {
	c, _ := r.Context().Value(callerKey{}).(caller)
	return c
}

// signed authenticates a request: signed by a daemon key, with an unexpired
// route grant from the account service for that same key.
func (s *Service) signed(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		result, rejection := s.verifier.Authenticate(w, r)
		if rejection != nil {
			writeError(w, rejection.Status, rejection.Message)
			return
		}
		grant, err := linkproto.VerifyRouteGrant(s.config.GrantKeys, r.Header.Get(GrantHeader), s.now())
		if err != nil || !strings.EqualFold(grant.DaemonPublicKey, result.Key) {
			writeError(w, http.StatusUnauthorized, "grant")
			return
		}
		ctx := context.WithValue(r.Context(), callerKey{}, caller{AccountID: grant.AccountID, MachineID: grant.MachineID})
		next(w, reqsign.WithBody(r, ctx, result.Body))
	}
}

func (s *Service) handleCreate(w http.ResponseWriter, r *http.Request) {
	var request CreateRequest
	if !decodeJSON(w, r, &request) {
		return
	}
	c := callerOf(r)
	now := s.now()
	active, err := s.config.Store.countActiveForAccount(r.Context(), c.AccountID, now.UnixMilli())
	if err != nil {
		s.internalError(w, "count mailboxes", err)
		return
	}
	if active >= s.config.MaxMailboxesPerAccount {
		writeError(w, http.StatusTooManyRequests, "mailbox_limit")
		return
	}
	ttl := clampTTL(request.TTLSeconds)
	hint := cleanHint(request.Hint)
	for attempt := 0; attempt < 8; attempt++ {
		local, err := newLocalPart(hint)
		if err != nil {
			s.internalError(w, "address", err)
			return
		}
		if Reserved(local) {
			continue
		}
		row := mailboxRow{
			Address:   local + "@" + s.config.Domain,
			AccountID: c.AccountID,
			MachineID: c.MachineID,
			CreatedMS: now.UnixMilli(),
			ExpiresMS: now.Add(ttl).UnixMilli(),
		}
		ok, err := s.config.Store.insertMailbox(r.Context(), row)
		if err != nil {
			s.internalError(w, "create mailbox", err)
			return
		}
		if ok {
			logger.Info("mailbox created", slog.String("account", shortID(c.AccountID)), slog.String("machine", shortID(c.MachineID)))
			writeJSON(w, http.StatusCreated, mailboxOf(row))
			return
		}
	}
	s.internalError(w, "create mailbox", errors.New("no free address after 8 tries"))
}

func (s *Service) handleList(w http.ResponseWriter, r *http.Request) {
	rows, err := s.config.Store.machineMailboxes(r.Context(), callerOf(r).MachineID)
	if err != nil {
		s.internalError(w, "list mailboxes", err)
		return
	}
	out := make([]Mailbox, 0, len(rows))
	for _, row := range rows {
		out = append(out, mailboxOf(row))
	}
	writeJSON(w, http.StatusOK, map[string]any{"mailboxes": out})
}

func (s *Service) handleExpiry(w http.ResponseWriter, r *http.Request) {
	var request ExpiryRequest
	if !decodeJSON(w, r, &request) {
		return
	}
	address := strings.ToLower(r.PathValue("address"))
	expires := s.now().Add(clampTTL(request.TTLSeconds)).UnixMilli()
	err := s.config.Store.setExpiry(r.Context(), address, callerOf(r).MachineID, expires)
	if errors.Is(err, errNotFound) {
		writeError(w, http.StatusNotFound, "no_mailbox")
		return
	}
	if err != nil {
		s.internalError(w, "set expiry", err)
		return
	}
	row, err := s.config.Store.mailbox(r.Context(), address)
	if err != nil {
		s.internalError(w, "load mailbox", err)
		return
	}
	writeJSON(w, http.StatusOK, mailboxOf(row))
}

func (s *Service) handleRelease(w http.ResponseWriter, r *http.Request) {
	address := strings.ToLower(r.PathValue("address"))
	err := s.config.Store.release(r.Context(), address, callerOf(r).MachineID, s.now().UnixMilli())
	if errors.Is(err, errNotFound) {
		writeError(w, http.StatusNotFound, "no_mailbox")
		return
	}
	if err != nil {
		s.internalError(w, "release mailbox", err)
		return
	}
	logger.Info("mailbox released", slog.String("machine", shortID(callerOf(r).MachineID)))
	writeJSON(w, http.StatusOK, map[string]any{"released": address})
}

// StandingResponse answers GET /v1/standing.
type StandingResponse struct {
	Addresses []string `json:"addresses"`
}

// handleStanding tells a computer which standing addresses its account reads:
// postmaster@ and abuse@ for the operator's, none for anyone else's.
func (s *Service) handleStanding(w http.ResponseWriter, r *http.Request) {
	addresses := s.standingFor(callerOf(r).AccountID)
	if addresses == nil {
		addresses = []string{}
	}
	writeJSON(w, http.StatusOK, StandingResponse{Addresses: addresses})
}

func (s *Service) handleInbox(w http.ResponseWriter, r *http.Request) {
	var request InboxRequest
	if !decodeJSON(w, r, &request) {
		return
	}
	wait := time.Duration(request.WaitSeconds) * time.Second
	if wait > maxWait {
		wait = maxWait
	}
	c := callerOf(r)
	machineID := c.MachineID
	standing := s.standingFor(c.AccountID)
	var deadline <-chan time.Time
	if wait > 0 {
		timer := time.NewTimer(wait)
		defer timer.Stop()
		deadline = timer.C
	}
	for {
		// Take the signal before reading, so mail stored between the read and
		// the wait still wakes this request.
		signal := s.signal(machineID)
		var standingSignal chan struct{}
		if len(standing) > 0 {
			standingSignal = s.signal(accountSignal(c.AccountID))
		}
		rows, err := s.config.Store.pending(r.Context(), machineID, c.AccountID, standing, maxBatchMessages, maxBatchBytes)
		if err != nil {
			s.internalError(w, "read inbox", err)
			return
		}
		if len(rows) > 0 || deadline == nil {
			messages := make([]Message, 0, len(rows))
			for _, row := range rows {
				messages = append(messages, Message{
					ID: row.ID, Address: row.Address, ReceivedAt: row.ReceivedMS,
					MailFrom: row.MailFrom, Size: row.Size, Raw: base64.StdEncoding.EncodeToString(row.Raw),
				})
			}
			writeJSON(w, http.StatusOK, InboxResponse{Messages: messages})
			return
		}
		select {
		case <-signal:
		case <-standingSignal:
		case <-deadline:
			writeJSON(w, http.StatusOK, InboxResponse{Messages: []Message{}})
			return
		case <-r.Context().Done():
			return
		}
	}
}

func (s *Service) handleAck(w http.ResponseWriter, r *http.Request) {
	var request AckRequest
	if !decodeJSON(w, r, &request) {
		return
	}
	if len(request.IDs) > 500 {
		writeError(w, http.StatusBadRequest, "too_many_ids")
		return
	}
	c := callerOf(r)
	n, err := s.config.Store.ack(r.Context(), c.MachineID, c.AccountID, s.standingFor(c.AccountID), request.IDs)
	if err != nil {
		s.internalError(w, "ack", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": n})
}

// signal returns the channel closed on the next delivery to machineID.
func (s *Service) signal(machineID string) chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	ch, ok := s.signals[machineID]
	if !ok {
		ch = make(chan struct{})
		s.signals[machineID] = ch
	}
	return ch
}

// standingFor lists the standing addresses whose mail accountID may fetch: all
// of them for the operator's account, none for any other.
func (s *Service) standingFor(accountID string) []string {
	if accountID == "" || accountID != s.config.OperatorAccountID {
		return nil
	}
	return standingAddresses(s.config.Domain)
}

// accountSignal names the signal for mail waiting for any computer of an
// account (the standing addresses). Machine ids are hex, so it cannot collide.
func accountSignal(accountID string) string { return "account:" + accountID }

func (s *Service) wake(machineID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if ch, ok := s.signals[machineID]; ok {
		close(ch)
		delete(s.signals, machineID)
	}
}

// Refusal is why the service will not take mail for a recipient. Temporary
// refusals ask the sender to retry later.
type Refusal struct {
	Temporary bool
	Reason    string
}

func (r *Refusal) Error() string { return r.Reason }

// Recipient is an accepted recipient of one delivery.
type Recipient struct {
	Address   string
	AccountID string
	MachineID string
}

// Accept decides whether mail for address is taken: the address must be on
// the mail domain and name an active mailbox with room today, or be a standing
// address while an operator account is set. A plus part ("name+tag@") goes to
// the mailbox "name@".
func (s *Service) Accept(ctx context.Context, address string) (Recipient, error) {
	address = canonicalAddress(address, s.config.Domain)
	if address == "" {
		return Recipient{}, &Refusal{Reason: "no such mailbox here"}
	}
	if StandingAddress(address, s.config.Domain) {
		if s.config.OperatorAccountID == "" {
			return Recipient{}, &Refusal{Reason: "no such mailbox"}
		}
		if refusal := s.roomFor(ctx, address, s.config.OperatorAccountID, true); refusal != nil {
			return Recipient{}, refusal
		}
		return Recipient{Address: address, AccountID: s.config.OperatorAccountID}, nil
	}
	row, err := s.config.Store.mailbox(ctx, address)
	if errors.Is(err, errNotFound) {
		return Recipient{}, &Refusal{Reason: "no such mailbox"}
	}
	if err != nil {
		return Recipient{}, &Refusal{Temporary: true, Reason: "try again later"}
	}
	if !row.activeAt(s.now().UnixMilli()) {
		return Recipient{}, &Refusal{Reason: "mailbox is closed"}
	}
	if refusal := s.roomFor(ctx, address, row.AccountID, false); refusal != nil {
		return Recipient{}, refusal
	}
	return Recipient{Address: address, AccountID: row.AccountID, MachineID: row.MachineID}, nil
}

// roomFor checks the limits every address shares: mail today for the address
// and unfetched bytes for the account (its standing mail counted apart).
func (s *Service) roomFor(ctx context.Context, address, accountID string, standing bool) *Refusal {
	count, err := s.config.Store.dailyCount(ctx, address, dayOf(s.now()))
	if err != nil {
		return &Refusal{Temporary: true, Reason: "try again later"}
	}
	if count >= s.config.MaxPerMailboxDay {
		return &Refusal{Temporary: true, Reason: "mailbox has had enough mail today"}
	}
	pending, err := s.config.Store.pendingBytesForAccount(ctx, accountID, standing)
	if err != nil {
		return &Refusal{Temporary: true, Reason: "try again later"}
	}
	if pending >= s.config.MaxPendingPerAccount {
		return &Refusal{Temporary: true, Reason: "mailbox is full"}
	}
	return nil
}

// Deliver stores raw once for every recipient and wakes their computers. It
// returns only after the store has committed.
func (s *Service) Deliver(ctx context.Context, mailFrom string, recipients []Recipient, raw []byte) error {
	if len(recipients) == 0 {
		return errors.New("no recipients")
	}
	if int64(len(raw)) > s.config.MaxMessageBytes {
		return &Refusal{Reason: "message too large"}
	}
	now := s.now()
	rows := make([]messageRow, 0, len(recipients))
	seen := map[string]bool{}
	for _, recipient := range recipients {
		if seen[recipient.Address] {
			continue
		}
		seen[recipient.Address] = true
		id, err := randomHex(16)
		if err != nil {
			return err
		}
		rows = append(rows, messageRow{
			ID: id, Address: recipient.Address, AccountID: recipient.AccountID, MachineID: recipient.MachineID,
			ReceivedMS: now.UnixMilli(), MailFrom: truncate(mailFrom, 320), Size: int64(len(raw)), Raw: raw,
		})
	}
	if err := s.config.Store.insertMessages(ctx, rows, dayOf(now)); err != nil {
		return err
	}
	for _, row := range rows {
		if row.MachineID == "" {
			s.wake(accountSignal(row.AccountID))
		} else {
			s.wake(row.MachineID)
		}
	}
	return nil
}

// RunMaintenance drops messages nobody fetched within the retention, every
// ten minutes, until ctx ends.
func (s *Service) RunMaintenance(ctx context.Context) {
	ticker := time.NewTicker(10 * time.Minute)
	defer ticker.Stop()
	for {
		s.Expire(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// Expire runs one maintenance pass.
func (s *Service) Expire(ctx context.Context) {
	now := s.now()
	n, err := s.config.Store.expire(ctx, now.Add(-s.config.Retention).UnixMilli(), now.Add(-s.config.StandingRetention).UnixMilli(), dayOf(now)-2)
	if err != nil {
		logger.Error("could not expire old messages", applog.Err(err))
		return
	}
	if n > 0 {
		logger.Info("expired unfetched messages", slog.Int64("count", n))
	}
	if n, err := s.config.Store.forget(ctx, now.Add(-ForgetAfter).UnixMilli()); err != nil {
		logger.Error("could not forget closed mailboxes", applog.Err(err))
	} else if n > 0 {
		logger.Info("forgot the owners of closed mailboxes", slog.Int64("count", n))
	}
}

func mailboxOf(row mailboxRow) Mailbox {
	return Mailbox{Address: row.Address, CreatedAt: row.CreatedMS, ExpiresAt: row.ExpiresMS}
}

func clampTTL(seconds int64) time.Duration {
	if seconds <= 0 {
		return DefaultMailboxTTL
	}
	ttl := time.Duration(seconds) * time.Second
	if ttl < time.Hour {
		ttl = time.Hour
	}
	if ttl > MaxMailboxTTL {
		ttl = MaxMailboxTTL
	}
	return ttl
}

func dayOf(t time.Time) int64 { return t.UTC().Unix() / 86400 }

var hintRun = lazyre.New(`[^a-z0-9]+`)

// cleanHint keeps a short readable prefix: lower-case letters and digits
// joined by single hyphens.
func cleanHint(hint string) string {
	hint = strings.Trim(hintRun.ReplaceAllString(strings.ToLower(hint), "-"), "-")
	if len(hint) > 24 {
		hint = strings.Trim(hint[:24], "-")
	}
	return hint
}

// The random part avoids letters and digits people misread (0/o, 1/l/i).
const addressAlphabet = "abcdefghjkmnpqrstuvwxyz23456789"

func newLocalPart(hint string) (string, error) {
	n := 10
	if hint != "" {
		n = 6
	}
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	random := make([]byte, n)
	for i, b := range buf {
		random[i] = addressAlphabet[int(b)%len(addressAlphabet)]
	}
	if hint == "" {
		return string(random), nil
	}
	return hint + "-" + string(random), nil
}

// canonicalAddress returns the mailbox address for an envelope recipient on
// domain, or "" when it is not one of ours.
func canonicalAddress(address, domain string) string {
	address = strings.ToLower(strings.TrimSpace(strings.Trim(strings.TrimSpace(address), "<>")))
	local, host, ok := strings.Cut(address, "@")
	if !ok || host != domain || local == "" || strings.Contains(host, "@") {
		return ""
	}
	if base, _, ok := strings.Cut(local, "+"); ok {
		local = base
	}
	if local == "" || len(local) > 64 || strings.Trim(local, "abcdefghijklmnopqrstuvwxyz0123456789-") != "" {
		return ""
	}
	return local + "@" + domain
}

func validDomain(domain string) bool {
	if len(domain) < 3 || len(domain) > 253 || !strings.Contains(domain, ".") {
		return false
	}
	for _, label := range strings.Split(domain, ".") {
		if label == "" || len(label) > 63 || strings.Trim(label, "abcdefghijklmnopqrstuvwxyz0123456789-") != "" ||
			strings.HasPrefix(label, "-") || strings.HasSuffix(label, "-") {
			return false
		}
	}
	return true
}

func randomHex(n int) (string, error) {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

func truncate(value string, n int) string {
	if len(value) > n {
		return value[:n]
	}
	return value
}

func shortID(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}

func (s *Service) internalError(w http.ResponseWriter, operation string, err error) {
	logger.Error("request failed", applog.Err(err), slog.String("operation", operation))
	writeError(w, http.StatusInternalServerError, "internal")
}

func decodeJSON(w http.ResponseWriter, r *http.Request, out any) bool {
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(out); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request")
		return false
	}
	return true
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func writeError(w http.ResponseWriter, status int, code string) {
	writeJSON(w, status, map[string]string{"error": code})
}
