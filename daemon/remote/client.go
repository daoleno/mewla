package remote

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/daoleno/mewla/daemon/auth"
	"github.com/daoleno/mewla/daemon/linkproto"
	"github.com/daoleno/mewla/daemon/reqsign"
)

// ErrSignedOut means the service no longer knows this computer: it was
// signed out elsewhere or its account was disabled.
var ErrSignedOut = errors.New("this computer is no longer signed in to its Mewla account")

// ErrLoginPending is returned by PollLogin until the person finishes in the browser.
var ErrLoginPending = errors.New("sign-in is not finished yet")

// featuresHeader tells the service what this daemon can do. relay-dns means it
// reports the relay it is connected to (ReportRelay), so the service may offer
// it relays beyond the first and point its hostname at the one it is on. The
// value must match account.FeatureRelayDNS.
const (
	featuresHeader = "X-Mewla-Features"
	featuresValue  = "relay-dns"
)

// Client calls the hosted service, signing every request with the daemon key.
type Client struct {
	BaseURL string
	Auth    *auth.Manager
	HTTP    *http.Client
}

func NewClient(baseURL, caPEM string, authManager *auth.Manager) (*Client, error) {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	if strings.TrimSpace(caPEM) != "" {
		roots, err := x509.SystemCertPool()
		if err != nil || roots == nil {
			roots = x509.NewCertPool()
		}
		if !roots.AppendCertsFromPEM([]byte(caPEM)) {
			return nil, errors.New("remote access service CA contains no certificates")
		}
		transport.TLSClientConfig = &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}
	}
	return &Client{
		BaseURL: strings.TrimSuffix(strings.TrimSpace(baseURL), "/"),
		Auth:    authManager,
		HTTP:    &http.Client{Transport: transport, Timeout: 30 * time.Second},
	}, nil
}

type LoginStart struct {
	LoginID                 string `json:"login_id"`
	UserCode                string `json:"user_code"`
	VerificationURI         string `json:"verification_uri"`
	VerificationURIComplete string `json:"verification_uri_complete"`
	IntervalSeconds         int    `json:"interval_seconds"`
	ExpiresAtMS             int64  `json:"expires_at_ms"`
	// Methods are the ways the sign-in page offers (google, apple, github,
	// email), in its order; empty from a service that has only GitHub.
	Methods []string `json:"methods,omitempty"`
}

func (client *Client) StartLogin(ctx context.Context, machineName, routeID string) (LoginStart, error) {
	return client.startLogin(ctx, machineName, routeID, false)
}

// StartLink starts a sign-in that adds a method to this computer's account
// (it must be signed in) instead of signing in.
func (client *Client) StartLink(ctx context.Context, routeID string) (LoginStart, error) {
	return client.startLogin(ctx, "", routeID, true)
}

func (client *Client) startLogin(ctx context.Context, machineName, routeID string, link bool) (LoginStart, error) {
	var start LoginStart
	body := map[string]any{"machine_name": machineName, "route_id": routeID}
	if link {
		body["link"] = true
	}
	_, err := client.do(ctx, http.MethodPost, "/v1/login/start", body, &start)
	return start, err
}

// SendLoginCode emails a sign-in code for loginID to address.
func (client *Client) SendLoginCode(ctx context.Context, loginID, address string) error {
	_, err := client.do(ctx, http.MethodPost, "/v1/login/email", map[string]string{"login_id": loginID, "email": address}, nil)
	return err
}

// EnterLoginCode signs loginID in with the emailed code; the next poll has
// the machine.
func (client *Client) EnterLoginCode(ctx context.Context, loginID, code string) error {
	_, err := client.do(ctx, http.MethodPost, "/v1/login/code", map[string]string{"login_id": loginID, "code": code}, nil)
	return err
}

// Account is this computer's account and how it signs in.
type Account struct {
	AccountID string          `json:"account_id"`
	Login     string          `json:"login"`
	Methods   []AccountMethod `json:"methods"`
	Available []string        `json:"available"`
}

// AccountMethod is one way an account signs in.
type AccountMethod struct {
	Method    string `json:"method"`
	Subject   string `json:"subject,omitempty"`
	Name      string `json:"name,omitempty"`
	Email     string `json:"email,omitempty"`
	AddedAtMS int64  `json:"added_at_ms"`
}

// Account reads this computer's account and its sign-in methods.
func (client *Client) Account(ctx context.Context) (Account, error) {
	var account Account
	_, err := client.do(ctx, http.MethodGet, "/v1/account", nil, &account)
	return account, err
}

// RemoveMethod removes a sign-in method; the account keeps at least one.
func (client *Client) RemoveMethod(ctx context.Context, method, subject string) (Account, error) {
	var account Account
	_, err := client.do(ctx, http.MethodDelete, "/v1/account/method", map[string]string{"method": method, "subject": subject}, &account)
	return account, err
}

// PollLogin returns ErrLoginPending until the login completes.
func (client *Client) PollLogin(ctx context.Context, loginID string) (Machine, error) {
	var response struct {
		Status  string  `json:"status"`
		Machine Machine `json:"machine"`
	}
	status, err := client.do(ctx, http.MethodPost, "/v1/login/poll", map[string]string{"login_id": loginID}, &response)
	if err != nil {
		return Machine{}, err
	}
	if status == http.StatusAccepted || response.Status == "pending" {
		return Machine{}, ErrLoginPending
	}
	return response.Machine, nil
}

// LoginApproval is what the service answers when this computer approves
// another computer's sign-in.
type LoginApproval struct {
	Status       string `json:"status"`
	MachineName  string `json:"machine_name"`
	Hostname     string `json:"hostname"`
	AccountLogin string `json:"account_login"`
}

// ApproveLogin approves, with this computer's own signed-in machine, the
// pending sign-in loginID that the computer with daemonPublicKey started: it
// joins this computer's account without a person on the device page.
func (client *Client) ApproveLogin(ctx context.Context, loginID, daemonPublicKey string) (LoginApproval, error) {
	var approval LoginApproval
	_, err := client.do(ctx, http.MethodPost, "/v1/login/approve", map[string]string{
		"login_id":          loginID,
		"daemon_public_key": daemonPublicKey,
	}, &approval)
	return approval, err
}

func (client *Client) Machine(ctx context.Context) (Machine, error) {
	var machine Machine
	_, err := client.do(ctx, http.MethodGet, "/v1/machine", nil, &machine)
	return machine, err
}

// Rename gives this computer a new address label. The route and pairings
// stay; only the browser address changes.
func (client *Client) Rename(ctx context.Context, name string) (Machine, error) {
	var machine Machine
	_, err := client.do(ctx, http.MethodPut, "/v1/machine/name", map[string]string{"name": name}, &machine)
	return machine, err
}

// ReportRelay tells the service which relay this computer is connected to, so
// its hostname resolves to that relay. It is safe to repeat.
func (client *Client) ReportRelay(ctx context.Context, relay string) error {
	_, err := client.do(ctx, http.MethodPut, "/v1/machine/relay", map[string]string{"relay": relay}, nil)
	return err
}

func (client *Client) SetACMEChallenge(ctx context.Context, fqdn, value string) error {
	_, err := client.do(ctx, http.MethodPut, "/v1/machine/acme-challenge", map[string]string{"fqdn": fqdn, "value": value}, nil)
	return err
}

func (client *Client) ClearACMEChallenge(ctx context.Context, fqdn, value string) error {
	_, err := client.do(ctx, http.MethodDelete, "/v1/machine/acme-challenge", map[string]string{"fqdn": fqdn, "value": value}, nil)
	return err
}

func (client *Client) Logout(ctx context.Context) error {
	_, err := client.do(ctx, http.MethodDelete, "/v1/machine", nil, nil)
	return err
}

// DeleteAccount deletes this computer's account at the service and signs
// out every computer signed in with it.
func (client *Client) DeleteAccount(ctx context.Context) error {
	_, err := client.do(ctx, http.MethodDelete, "/v1/account", nil, nil)
	return err
}

// SlackToken asks the account service to redeem or renew a Slack token
// (slacktoken.ExchangePath or RefreshPath) and returns Slack's own JSON.
func (client *Client) SlackToken(ctx context.Context, path string, body any) (json.RawMessage, error) {
	var out json.RawMessage
	_, err := client.do(ctx, http.MethodPost, path, body, &out)
	return out, err
}

func (client *Client) do(ctx context.Context, method, path string, body any, out any) (int, error) {
	var raw []byte
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return 0, err
		}
		raw = encoded
	}
	request, err := http.NewRequestWithContext(ctx, method, client.BaseURL+path, bytes.NewReader(raw))
	if err != nil {
		return 0, err
	}
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	request.Header.Set("Authorization", client.authorization(method, path, raw))
	request.Header.Set(featuresHeader, featuresValue)
	response, err := client.HTTP.Do(request)
	if err != nil {
		return 0, fmt.Errorf("reach remote access service: %w", err)
	}
	defer response.Body.Close()
	payload, err := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	if err != nil {
		return response.StatusCode, err
	}
	if response.StatusCode == http.StatusUnauthorized {
		if skew := clockSkew(response.Header.Get("Date"), time.Now()); skew != 0 {
			return response.StatusCode, &ClockSkewError{Skew: skew}
		}
	}
	switch {
	case response.StatusCode == http.StatusUnauthorized ||
		response.StatusCode == http.StatusForbidden && path == "/v1/machine" ||
		response.StatusCode == http.StatusNotFound && (strings.HasPrefix(path, "/v1/machine") || path == "/v1/account"):
		return response.StatusCode, ErrSignedOut
	case response.StatusCode >= 300:
		var problem struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(payload, &problem)
		if problem.Error == "" {
			problem.Error = strings.TrimSpace(string(payload))
		}
		return response.StatusCode, &ServiceError{Status: response.StatusCode, Code: problem.Error}
	}
	if out != nil && len(payload) > 0 {
		if err := json.Unmarshal(payload, out); err != nil {
			return response.StatusCode, fmt.Errorf("decode remote access response: %w", err)
		}
	}
	return response.StatusCode, nil
}

func (client *Client) authorization(method, path string, body []byte) string {
	timestamp := fmt.Sprintf("%d", time.Now().UnixMilli())
	nonce, _ := linkproto.RandomID(16)
	signature := client.Auth.CreateLinkSignature(reqsign.AccountScheme.Payload(method, path, timestamp, nonce, body))
	return reqsign.AccountScheme.Header(client.Auth.PublicKeyHex(), timestamp, nonce, signature)
}

// maxClockSkew is how far this computer's clock may be from the service's
// before a refused signature is put down to the clock: every request is signed
// with the time, and the service refuses one outside its window.
const maxClockSkew = 5 * time.Minute

// ClockSkewError is a request the service refused while this computer's clock
// is far from the service's. It is not a sign-out: the computer is fine once
// its clock is right. (A dual-boot PC or a VM whose hardware clock holds local
// time is often hours off.)
type ClockSkewError struct {
	Skew time.Duration // this computer's clock minus the service's
}

func (e *ClockSkewError) Error() string {
	direction := "ahead of"
	skew := e.Skew
	if skew < 0 {
		direction, skew = "behind", -skew
	}
	return fmt.Sprintf("this computer's clock is %s %s the Mewla service's, so the service refused the request; set the correct time (on Windows: Settings > Time & language > Date & time > Sync now) and try again", skew.Round(time.Minute), direction)
}

// clockSkew is now minus the service's Date header when they are more than
// maxClockSkew apart, otherwise 0.
func clockSkew(date string, now time.Time) time.Duration {
	server, err := http.ParseTime(date)
	if err != nil {
		return 0
	}
	skew := now.Sub(server)
	if skew > maxClockSkew || skew < -maxClockSkew {
		return skew
	}
	return 0
}

// ServiceError is a non-success answer from the service.
type ServiceError struct {
	Status int
	Code   string
}

func (err *ServiceError) Error() string {
	switch err.Code {
	case "expired":
		return "the sign-in code expired; run mewla login again"
	case "denied":
		return "sign-in was declined in the browser"
	case "quota":
		return "this account already has the most computers it can sign in; sign one out first"
	case "account disabled":
		return "this account is disabled; to delete it, write to the address at https://mewla.ai/privacy"
	}
	if err.Code == "" {
		return fmt.Sprintf("remote access service answered %d", err.Status)
	}
	return fmt.Sprintf("remote access service: %s", err.Code)
}

// LoginFailureClass names why a sign-in failed, as an anonymous usage count
// reason (usage.LoginFailures): never the error text.
func LoginFailureClass(err error) string {
	var service *ServiceError
	if errors.As(err, &service) {
		switch {
		case service.Status == http.StatusForbidden && service.Code == "denied":
			return "denied"
		case service.Status == http.StatusForbidden && service.Code == "quota":
			return "quota"
		case service.Status == http.StatusConflict:
			return "conflict"
		case service.Status == http.StatusGone:
			return "expired"
		}
		return "other"
	}
	return "network"
}
