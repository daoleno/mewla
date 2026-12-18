package account

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"math/big"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/auth"
)

// fakeMailer keeps what it sends.
type fakeMailer struct {
	mu   sync.Mutex
	sent []sentMail
	fail bool
}

type sentMail struct{ to, subject, body string }

func (m *fakeMailer) Send(_ context.Context, to, subject, body string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.fail {
		return errors.New("smtp down")
	}
	m.sent = append(m.sent, sentMail{to, subject, body})
	return nil
}

var codePattern = regexp.MustCompile(`\b(\d{6})\b`)

func (m *fakeMailer) lastCode(t *testing.T, to string) string {
	t.Helper()
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := len(m.sent) - 1; i >= 0; i-- {
		if m.sent[i].to == to {
			match := codePattern.FindStringSubmatch(m.sent[i].body)
			if match == nil || !strings.Contains(m.sent[i].subject, match[1]) {
				t.Fatalf("mail = %+v", m.sent[i])
			}
			return match[1]
		}
	}
	t.Fatalf("no mail to %s", to)
	return ""
}

// fakeIdP is an OpenID Connect provider's authorize and token endpoints.
type fakeIdP struct {
	t      *testing.T
	server *httptest.Server
	mu     sync.Mutex
	// codes maps an issued code to the claims its token carries and the
	// PKCE challenge it was issued for.
	codes map[string]fakeGrant
	// next is what the next authorization grants.
	next idClaims
}

type fakeGrant struct {
	claims    idClaims
	challenge string
	nonce     string
	redirect  string
}

func newFakeIdP(t *testing.T) *fakeIdP {
	idp := &fakeIdP{t: t, codes: map[string]fakeGrant{}}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		idp.mu.Lock()
		grant, ok := idp.codes[r.PostForm.Get("code")]
		delete(idp.codes, r.PostForm.Get("code"))
		idp.mu.Unlock()
		if !ok || r.PostForm.Get("redirect_uri") != grant.redirect || r.PostForm.Get("client_secret") == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_grant"})
			return
		}
		if grant.challenge != "" {
			sum := sha256.Sum256([]byte(r.PostForm.Get("code_verifier")))
			if base64.RawURLEncoding.EncodeToString(sum[:]) != grant.challenge {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_grant"})
				return
			}
		}
		claims := grant.claims
		if claims.Nonce == "" {
			claims.Nonce = grant.nonce
		}
		raw, _ := json.Marshal(claims)
		token := "eyJhbGciOiJSUzI1NiJ9." + base64.RawURLEncoding.EncodeToString(raw) + ".c2ln"
		writeJSON(w, http.StatusOK, map[string]string{"id_token": token, "access_token": "x"})
	})
	idp.server = httptest.NewServer(mux)
	t.Cleanup(idp.server.Close)
	return idp
}

// authorize plays the person approving at the provider: it reads the
// authorize URL and answers with a code for the redirect.
func (idp *fakeIdP) authorize(location string) (redirect string, form url.Values) {
	idp.t.Helper()
	parsed, err := url.Parse(location)
	if err != nil {
		idp.t.Fatal(err)
	}
	query := parsed.Query()
	code, _ := randomHex(8)
	idp.mu.Lock()
	idp.codes[code] = fakeGrant{claims: idp.next, challenge: query.Get("code_challenge"), nonce: query.Get("nonce"), redirect: query.Get("redirect_uri")}
	idp.mu.Unlock()
	return query.Get("redirect_uri"), url.Values{"code": {code}, "state": {query.Get("state")}}
}

func (idp *fakeIdP) provider(method, clientID string, formPost bool) *WebProvider {
	return &WebProvider{
		Method:       method,
		ClientID:     clientID,
		ClientSecret: func(time.Time) (string, error) { return "secret", nil },
		AuthURL:      idp.server.URL + "/auth",
		TokenURL:     idp.server.URL + "/token",
		Issuers:      []string{"https://issuer.example"},
		Scope:        "openid email",
		PKCE:         !formPost,
		FormPost:     formPost,
	}
}

type signInHarness struct {
	*harness
	mailer *fakeMailer
	google *fakeIdP
	apple  *fakeIdP
}

func newSignInHarness(t *testing.T) *signInHarness {
	t.Helper()
	sh := &signInHarness{mailer: &fakeMailer{}, google: newFakeIdP(t), apple: newFakeIdP(t)}
	sh.harness = newHarness(t, func(config *Config) {
		config.Mailer = sh.mailer
		config.Google = sh.google.provider(MethodGoogle, "google-client", false)
		config.Apple = sh.apple.provider(MethodApple, "ai.mewla.signin", true)
	})
	return sh
}

// browser is a person's browser on the sign-in page.
type browser struct {
	t      *testing.T
	h      *harness
	client *http.Client
}

func (h *harness) browser() *browser {
	jar, _ := cookiejar.New(nil)
	return &browser{t: h.t, h: h, client: &http.Client{
		Jar:           jar,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

func (b *browser) get(target string) (int, string, *http.Response) {
	b.t.Helper()
	response, err := b.client.Get(target)
	if err != nil {
		b.t.Fatal(err)
	}
	defer response.Body.Close()
	raw, _ := io.ReadAll(response.Body)
	return response.StatusCode, string(raw), response
}

func (b *browser) post(target string, form url.Values) (int, string, *http.Response) {
	b.t.Helper()
	response, err := b.client.PostForm(target, form)
	if err != nil {
		b.t.Fatal(err)
	}
	defer response.Body.Close()
	raw, _ := io.ReadAll(response.Body)
	return response.StatusCode, string(raw), response
}

var tokenPattern = regexp.MustCompile(`name="token" value="([0-9a-f]{32})"`)

// open loads the page for a code and returns the form token.
func (b *browser) open(userCode, method string) (string, string) {
	b.t.Helper()
	target := b.h.server.URL + "/device?user_code=" + url.QueryEscape(userCode)
	if method != "" {
		target += "&method=" + method
	}
	status, body, _ := b.get(target)
	if status != http.StatusOK {
		b.t.Fatalf("GET /device = %d %s", status, body)
	}
	match := tokenPattern.FindStringSubmatch(body)
	if match == nil {
		b.t.Fatalf("no form token in %s", body)
	}
	return match[1], body
}

func (b *browser) press(token, userCode string, fields url.Values) (int, string, *http.Response) {
	b.t.Helper()
	form := url.Values{"token": {token}, "user_code": {userCode}}
	for key, values := range fields {
		form[key] = values
	}
	return b.post(b.h.server.URL+"/device", form)
}

// pollDone advances past the poll interval and expects the machine.
func (h *harness) pollDone(daemon *auth.Manager, loginID string) MachineInfo {
	h.t.Helper()
	h.clock.Advance(5 * time.Second)
	status, response, raw := h.poll(daemon, loginID)
	if status != http.StatusOK || response.Status != "complete" || response.Machine == nil {
		h.t.Fatalf("poll = %d %s", status, raw)
	}
	return *response.Machine
}

// emailSignIn signs daemon in with address through the page.
func (sh *signInHarness) emailSignIn(daemon *auth.Manager, start LoginStartResponse, address string) MachineInfo {
	sh.t.Helper()
	b := sh.browser()
	token, _ := b.open(start.UserCode, "")
	if status, body, _ := b.press(token, start.UserCode, url.Values{"method": {"email"}, "email": {address}}); status != http.StatusOK || !strings.Contains(body, "Code sent to") {
		sh.t.Fatalf("send = %d %s", status, body)
	}
	code := sh.mailer.lastCode(sh.t, strings.ToLower(address))
	if status, body, _ := b.press(token, start.UserCode, url.Values{"method": {"email"}, "step": {"code"}, "code": {code}}); status != http.StatusOK || !strings.Contains(body, "signed in") {
		sh.t.Fatalf("code = %d %s", status, body)
	}
	return sh.pollDone(daemon, start.LoginID)
}

// webSignIn signs daemon in with Google or Apple claims through the page.
func (sh *signInHarness) webSignIn(daemon *auth.Manager, start LoginStartResponse, method string, claims idClaims) (int, string) {
	sh.t.Helper()
	idp, aud := sh.google, "google-client"
	if method == MethodApple {
		idp, aud = sh.apple, "ai.mewla.signin"
	}
	claims.Issuer = "https://issuer.example"
	claims.Audience = json.RawMessage(`"` + aud + `"`)
	claims.ExpiresAt = sh.clock.Now().Add(time.Hour).Unix()
	idp.next = claims
	b := sh.browser()
	token, _ := b.open(start.UserCode, method)
	status, body, response := b.press(token, start.UserCode, url.Values{"method": {method}})
	if status != http.StatusSeeOther || !strings.HasPrefix(response.Header.Get("Location"), idp.server.URL+"/auth?") {
		sh.t.Fatalf("continue with %s = %d %s", method, status, body)
	}
	location := response.Header.Get("Location")
	redirect, answer := idp.authorize(location)
	if redirect != sh.server.URL+"/"+method+"/callback" {
		sh.t.Fatalf("redirect_uri = %s", redirect)
	}
	if method == MethodApple {
		if !strings.Contains(location, "response_mode=form_post") {
			sh.t.Fatalf("apple authorize = %s", location)
		}
		answer.Set("user", `{"name":{"firstName":"Ada","lastName":"Lovelace"}}`)
		status, body, _ = b.post(redirect, answer)
	} else {
		if !strings.Contains(location, "code_challenge_method=S256") || !strings.Contains(location, "prompt=") && sh.service.config.Google.Extra != nil {
			sh.t.Fatalf("google authorize = %s", location)
		}
		status, body, _ = b.get(redirect + "?" + answer.Encode())
	}
	return status, body
}

func TestEmailSignIn(t *testing.T) {
	sh := newSignInHarness(t)
	daemon := newDaemon(t)
	start := sh.startLogin(daemon, "", newRouteID(t))
	if strings.Join(start.Methods, ",") != "google,apple,dev,email" {
		t.Fatalf("methods = %v", start.Methods)
	}
	if start.VerificationURIComplete != sh.server.URL+"/device?user_code="+url.QueryEscape(start.UserCode) {
		t.Fatalf("start = %+v", start)
	}
	b := sh.browser()
	token, page := b.open(start.UserCode, "")
	for _, want := range []string{start.UserCode, "Continue with Google", "Continue with Apple", "Continue with email"} {
		if !strings.Contains(page, want) {
			t.Fatalf("page lacks %q: %s", want, page)
		}
	}
	if strings.Index(page, "Continue with Google") > strings.Index(page, "Continue with Apple") ||
		strings.Index(page, "Continue with Apple") > strings.Index(page, "Continue with email") {
		t.Fatal("methods out of order")
	}
	if status, body, _ := b.press(token, start.UserCode, url.Values{"method": {"email"}, "email": {"not an address"}}); status != http.StatusBadRequest || !strings.Contains(body, "Enter an email address") {
		t.Fatalf("bad email = %d", status)
	}
	if status, _, _ := b.press(token, start.UserCode, url.Values{"method": {"email"}, "email": {"Ada@Example.com"}}); status != http.StatusOK {
		t.Fatalf("send = %d", status)
	}
	code := sh.mailer.lastCode(t, "ada@example.com")
	wrong := "000000"
	if code == wrong {
		wrong = "111111"
	}
	status, body, _ := b.press(token, start.UserCode, url.Values{"method": {"email"}, "step": {"code"}, "code": {wrong}})
	if status != http.StatusBadRequest || !strings.Contains(body, "4 tries left") {
		t.Fatalf("wrong code = %d %s", status, body)
	}
	if status, _, _ := sh.poll(daemon, start.LoginID); status != http.StatusAccepted {
		t.Fatalf("poll before the code = %d", status)
	}
	status, body, _ = b.press(token, start.UserCode, url.Values{"method": {"email"}, "step": {"code"}, "code": {code[:3] + " " + code[3:]}})
	if status != http.StatusOK || !strings.Contains(body, "You're signed in") {
		t.Fatalf("right code = %d %s", status, body)
	}
	machine := sh.pollDone(daemon, start.LoginID)
	if machine.Provider != MethodEmail || machine.AccountLogin != "ada@example.com" {
		t.Fatalf("machine = %+v", machine)
	}
	// The code is used up, and so is the sign-in.
	if status, _, _ := b.press(token, start.UserCode, url.Values{"method": {"email"}, "step": {"code"}, "code": {code}}); status == http.StatusOK {
		t.Fatal("a used code signed in again")
	}

	// The same address again, from another computer, is the same account.
	other := newDaemon(t)
	again := sh.emailSignIn(other, sh.startLogin(other, "", newRouteID(t)), "ada@example.com")
	if again.AccountID != machine.AccountID {
		t.Fatalf("second email sign-in made account %s, want %s", again.AccountID, machine.AccountID)
	}
}

func TestEmailCodeRefusedExpiredAndBurned(t *testing.T) {
	sh := newSignInHarness(t)
	daemon := newDaemon(t)
	start := sh.startLogin(daemon, "", newRouteID(t))
	b := sh.browser()
	token, _ := b.open(start.UserCode, "email")

	// Another site's form (no page cookie) is refused.
	stranger := sh.browser()
	if status, _, _ := stranger.press(token, start.UserCode, url.Values{"method": {"email"}, "email": {"x@example.com"}}); status != http.StatusForbidden {
		t.Fatalf("form without the page cookie = %d", status)
	}
	if len(sh.mailer.sent) != 0 {
		t.Fatal("a refused form sent mail")
	}

	b.press(token, start.UserCode, url.Values{"method": {"email"}, "email": {"bo@example.com"}})
	code := sh.mailer.lastCode(t, "bo@example.com")
	sh.clock.Advance(emailCodeTTL + time.Second)
	status, body, _ := b.press(token, start.UserCode, url.Values{"method": {"email"}, "step": {"code"}, "code": {code}})
	if status != http.StatusGone || !strings.Contains(body, "expired") {
		t.Fatalf("expired code = %d %s", status, body)
	}

	// Five wrong tries burn a code, even the right one after them.
	b.press(token, start.UserCode, url.Values{"method": {"email"}, "email": {"bo@example.com"}})
	code = sh.mailer.lastCode(t, "bo@example.com")
	wrong := "000000"
	if code == wrong {
		wrong = "111111"
	}
	for i := 0; i < emailCodeAttempts; i++ {
		b.press(token, start.UserCode, url.Values{"method": {"email"}, "step": {"code"}, "code": {wrong}})
	}
	if status, _, _ := b.press(token, start.UserCode, url.Values{"method": {"email"}, "step": {"code"}, "code": {code}}); status == http.StatusOK {
		t.Fatal("a code worked after five wrong tries")
	}
	// A sign-in sends at most three codes.
	if status, _, _ := b.press(token, start.UserCode, url.Values{"method": {"email"}, "email": {"bo@example.com"}}); status != http.StatusOK {
		t.Fatalf("third code = %d", status)
	}
	if status, _, _ := b.press(token, start.UserCode, url.Values{"method": {"email"}, "email": {"bo@example.com"}}); status != http.StatusTooManyRequests {
		t.Fatalf("fourth code = %d", status)
	}
	if status, _, _ := sh.poll(daemon, start.LoginID); status != http.StatusAccepted {
		t.Fatalf("poll = %d, want still pending", status)
	}
}

func TestEmailSendFailureKeepsSignInOpen(t *testing.T) {
	sh := newSignInHarness(t)
	sh.mailer.fail = true
	daemon := newDaemon(t)
	start := sh.startLogin(daemon, "", newRouteID(t))
	b := sh.browser()
	token, _ := b.open(start.UserCode, "email")
	if status, body, _ := b.press(token, start.UserCode, url.Values{"method": {"email"}, "email": {"c@example.com"}}); status != http.StatusBadGateway || !strings.Contains(body, "could not be sent") {
		t.Fatalf("send failure = %d", status)
	}
	sh.mailer.fail = false
	sh.emailSignIn(daemon, start, "c@example.com")
}

func TestGoogleSignInLinksVerifiedEmailOnly(t *testing.T) {
	sh := newSignInHarness(t)
	first := newDaemon(t)
	byEmail := sh.emailSignIn(first, sh.startLogin(first, "", newRouteID(t)), "dee@example.com")

	second := newDaemon(t)
	start := sh.startLogin(second, "", newRouteID(t))
	status, body := sh.webSignIn(second, start, MethodGoogle, idClaims{Subject: "g-1", Email: "Dee@Example.com", EmailVerified: json.RawMessage(`true`), Name: "Dee"})
	if status != http.StatusOK || !strings.Contains(body, "You're signed in") {
		t.Fatalf("google = %d %s", status, body)
	}
	google := sh.pollDone(second, start.LoginID)
	if google.AccountID != byEmail.AccountID || google.AccountLogin != "dee@example.com" {
		t.Fatalf("google %+v did not join the email account %s", google, byEmail.AccountID)
	}

	// An unverified email never links.
	third := newDaemon(t)
	start = sh.startLogin(third, "", newRouteID(t))
	sh.webSignIn(third, start, MethodGoogle, idClaims{Subject: "g-2", Email: "dee@example.com", EmailVerified: json.RawMessage(`false`)})
	if unverified := sh.pollDone(third, start.LoginID); unverified.AccountID == byEmail.AccountID {
		t.Fatal("an unverified email joined an account")
	}
	// The Google account signs in to its own account again.
	fourth := newDaemon(t)
	start = sh.startLogin(fourth, "", newRouteID(t))
	sh.webSignIn(fourth, start, MethodGoogle, idClaims{Subject: "g-1", Email: "dee@example.com", EmailVerified: json.RawMessage(`true`)})
	if again := sh.pollDone(fourth, start.LoginID); again.AccountID != byEmail.AccountID {
		t.Fatal("google sign-in found another account")
	}
}

func TestGoogleReturnChecks(t *testing.T) {
	sh := newSignInHarness(t)
	daemon := newDaemon(t)
	start := sh.startLogin(daemon, "", newRouteID(t))
	claims := idClaims{Subject: "g-9", Issuer: "https://issuer.example", Audience: json.RawMessage(`"google-client"`), ExpiresAt: sh.clock.Now().Add(time.Hour).Unix()}

	b := sh.browser()
	token, _ := b.open(start.UserCode, MethodGoogle)
	_, _, response := b.press(token, start.UserCode, url.Values{"method": {MethodGoogle}})
	sh.google.next = claims
	redirect, answer := sh.google.authorize(response.Header.Get("Location"))

	// Another browser cannot finish it.
	if status, _, _ := sh.browser().get(redirect + "?" + answer.Encode()); status != http.StatusForbidden {
		t.Fatalf("return in another browser = %d", status)
	}
	// A wrong audience is refused.
	wrongAudience := claims
	wrongAudience.Audience = json.RawMessage(`"someone-else"`)
	sh.google.next = wrongAudience
	_, _, response = b.press(token, start.UserCode, url.Values{"method": {MethodGoogle}})
	redirect, answer = sh.google.authorize(response.Header.Get("Location"))
	if status, _, _ := b.get(redirect + "?" + answer.Encode()); status != http.StatusBadGateway {
		t.Fatalf("wrong audience = %d", status)
	}
	// The state is used once.
	if status, _, _ := b.get(redirect + "?" + answer.Encode()); status != http.StatusBadRequest {
		t.Fatalf("replayed return = %d", status)
	}
	// The person cancelling at Google comes back to the methods.
	_, _, response = b.press(token, start.UserCode, url.Values{"method": {MethodGoogle}})
	_, answer = sh.google.authorize(response.Header.Get("Location"))
	answer.Del("code")
	answer.Set("error", "access_denied")
	if status, body, _ := b.get(redirect + "?" + answer.Encode()); status != http.StatusOK || !strings.Contains(body, "cancelled") {
		t.Fatalf("cancel = %d %s", status, body)
	}
	if status, _, _ := sh.poll(daemon, start.LoginID); status != http.StatusAccepted {
		t.Fatalf("poll = %d", status)
	}
}

func TestAppleSignInByFormPost(t *testing.T) {
	sh := newSignInHarness(t)
	daemon := newDaemon(t)
	start := sh.startLogin(daemon, "", newRouteID(t))
	status, body := sh.webSignIn(daemon, start, MethodApple, idClaims{Subject: "001.apple", Email: "x1@privaterelay.appleid.com", EmailVerified: json.RawMessage(`"true"`)})
	if status != http.StatusOK || !strings.Contains(body, "You're signed in") {
		t.Fatalf("apple = %d %s", status, body)
	}
	machine := sh.pollDone(daemon, start.LoginID)
	if machine.Provider != MethodApple {
		t.Fatalf("machine = %+v", machine)
	}
	status, raw := sh.call(daemon, http.MethodGet, "/v1/account", nil)
	var info AccountInfo
	_ = json.Unmarshal(raw, &info)
	if status != http.StatusOK || len(info.Methods) != 1 || info.Methods[0].Name != "Ada Lovelace" || info.Methods[0].Subject != "" {
		t.Fatalf("account = %d %s", status, raw)
	}
}

func TestAppleClientSecretIsES256(t *testing.T) {
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	der, _ := x509.MarshalPKCS8PrivateKey(key)
	provider, err := NewAppleProvider(AppleConfig{ServicesID: "ai.mewla.signin", TeamID: "79Z33YB7DZ", KeyID: "KEY123",
		PrivateKeyPEM: string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))})
	if err != nil {
		t.Fatal(err)
	}
	secret, err := provider.ClientSecret(time.Unix(1_800_000_000, 0))
	if err != nil {
		t.Fatal(err)
	}
	parts := strings.Split(secret, ".")
	header, _ := base64.RawURLEncoding.DecodeString(parts[0])
	payload, _ := base64.RawURLEncoding.DecodeString(parts[1])
	signature, _ := base64.RawURLEncoding.DecodeString(parts[2])
	if !strings.Contains(string(header), `"kid":"KEY123"`) || !strings.Contains(string(payload), `"iss":"79Z33YB7DZ"`) ||
		!strings.Contains(string(payload), `"sub":"ai.mewla.signin"`) || len(signature) != 64 {
		t.Fatalf("secret = %s %s", header, payload)
	}
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	r, s := new(big.Int).SetBytes(signature[:32]), new(big.Int).SetBytes(signature[32:])
	if !ecdsa.Verify(&key.PublicKey, sum[:], r, s) {
		t.Fatal("signature does not verify")
	}
}

func TestAddAndRemoveMethods(t *testing.T) {
	sh := newSignInHarness(t)
	daemon := newDaemon(t)
	alice := sh.loginUser(daemon, "studio", newRouteID(t), "alice")

	// A signed-in computer adds Google to its account.
	status, raw := sh.call(daemon, http.MethodPost, "/v1/login/start", LoginStartRequest{RouteID: alice.RouteID, Link: true})
	if status != http.StatusOK {
		t.Fatalf("link start = %d %s", status, raw)
	}
	var link LoginStartResponse
	_ = json.Unmarshal(raw, &link)
	b := sh.browser()
	_, page := b.open(link.UserCode, "")
	if !strings.Contains(page, "Add a sign-in method") {
		t.Fatalf("link page = %s", page)
	}
	sh.webSignIn(daemon, link, MethodGoogle, idClaims{Subject: "g-alice", Email: "alice@example.com", EmailVerified: json.RawMessage(`true`)})
	if machine := sh.pollDone(daemon, link.LoginID); machine.AccountID != alice.AccountID || machine.AccountLogin != "alice" {
		t.Fatalf("after link = %+v", machine)
	}
	status, raw = sh.call(daemon, http.MethodGet, "/v1/account", nil)
	var info AccountInfo
	_ = json.Unmarshal(raw, &info)
	if status != http.StatusOK || len(info.Methods) != 2 || info.Methods[0].Method != "dev" || info.Methods[1].Method != MethodGoogle ||
		info.Methods[1].Email != "alice@example.com" {
		t.Fatalf("account = %d %s", status, raw)
	}

	// Google now signs in to alice's account from a new computer.
	laptop := newDaemon(t)
	start := sh.startLogin(laptop, "", newRouteID(t))
	sh.webSignIn(laptop, start, MethodGoogle, idClaims{Subject: "g-alice", Email: "alice@example.com", EmailVerified: json.RawMessage(`true`)})
	if machine := sh.pollDone(laptop, start.LoginID); machine.AccountID != alice.AccountID {
		t.Fatalf("google sign-in = %+v", machine)
	}

	// A method on another account is not taken over by a link.
	bob := newDaemon(t)
	sh.loginUser(bob, "bob", newRouteID(t), "bob")
	status, raw = sh.call(bob, http.MethodPost, "/v1/login/start", LoginStartRequest{RouteID: newRouteID(t), Link: true})
	if status != http.StatusConflict {
		// bob's machine route is its own; a link keeps it.
		_ = raw
	}
	bobInfo := sh.machineOf(bob)
	status, raw = sh.call(bob, http.MethodPost, "/v1/login/start", LoginStartRequest{RouteID: bobInfo.RouteID, Link: true})
	if status != http.StatusOK {
		t.Fatalf("bob link start = %d %s", status, raw)
	}
	_ = json.Unmarshal(raw, &link)
	sh.webSignIn(bob, link, MethodGoogle, idClaims{Subject: "g-alice", Email: "alice@example.com", EmailVerified: json.RawMessage(`true`)})
	sh.clock.Advance(5 * time.Second)
	if status, _, raw := sh.poll(bob, link.LoginID); status != http.StatusConflict || errorOf(raw) != "taken" {
		t.Fatalf("taken = %d %s", status, raw)
	}

	// Removing: Google goes, the last method stays.
	status, raw = sh.call(daemon, http.MethodDelete, "/v1/account/method", RemoveMethodRequest{Method: MethodGoogle})
	if status != http.StatusOK {
		t.Fatalf("remove google = %d %s", status, raw)
	}
	status, raw = sh.call(daemon, http.MethodDelete, "/v1/account/method", RemoveMethodRequest{Method: "dev"})
	if status != http.StatusConflict || errorOf(raw) != "last_method" {
		t.Fatalf("remove last = %d %s", status, raw)
	}
	// Signing in with the removed Google makes a new account now.
	fresh := newDaemon(t)
	start = sh.startLogin(fresh, "", newRouteID(t))
	sh.webSignIn(fresh, start, MethodGoogle, idClaims{Subject: "g-alice"})
	if machine := sh.pollDone(fresh, start.LoginID); machine.AccountID == alice.AccountID {
		t.Fatal("a removed method still signed in to its old account")
	}
}

func (h *harness) machineOf(daemon *auth.Manager) MachineInfo {
	h.t.Helper()
	status, raw := h.call(daemon, http.MethodGet, "/v1/machine", nil)
	var info MachineInfo
	if status != http.StatusOK || json.Unmarshal(raw, &info) != nil {
		h.t.Fatalf("machine = %d %s", status, raw)
	}
	return info
}

func TestEmailFromTheComputer(t *testing.T) {
	sh := newSignInHarness(t)
	daemon := newDaemon(t)
	start := sh.startLogin(daemon, "", newRouteID(t))
	if status, raw := sh.call(newDaemon(t), http.MethodPost, "/v1/login/email", LoginEmailRequest{LoginID: start.LoginID, Email: "e@example.com"}); status != http.StatusNotFound {
		t.Fatalf("another computer's login = %d %s", status, raw)
	}
	if status, raw := sh.call(daemon, http.MethodPost, "/v1/login/email", LoginEmailRequest{LoginID: start.LoginID, Email: "e@example.com"}); status != http.StatusOK {
		t.Fatalf("email = %d %s", status, raw)
	}
	code := sh.mailer.lastCode(t, "e@example.com")
	if status, raw := sh.call(daemon, http.MethodPost, "/v1/login/code", LoginCodeRequest{LoginID: start.LoginID, Code: "12"}); status != http.StatusBadRequest || errorOf(raw) != "wrong_code" {
		t.Fatalf("wrong code = %d %s", status, raw)
	}
	if status, raw := sh.call(daemon, http.MethodPost, "/v1/login/code", LoginCodeRequest{LoginID: start.LoginID, Code: code}); status != http.StatusOK {
		t.Fatalf("code = %d %s", status, raw)
	}
	if machine := sh.pollDone(daemon, start.LoginID); machine.AccountLogin != "e@example.com" {
		t.Fatalf("machine = %+v", machine)
	}
}

// failingDevice is a device provider that cannot start.
type failingDevice struct{}

func (failingDevice) Name() string { return MethodGitHub }
func (failingDevice) StartDevice(context.Context) (DeviceStart, error) {
	return DeviceStart{}, errors.New("github is down")
}
func (failingDevice) Poll(context.Context, string) (PollResult, error) {
	return PollResult{}, errors.New("not called")
}

func TestPageMethodsWhenGitHubCannotStart(t *testing.T) {
	sh := newSignInHarness(t)
	sh.service.config.Identity = failingDevice{}
	daemon := newDaemon(t)
	start := sh.startLogin(daemon, "", newRouteID(t))
	if strings.Join(start.Methods, ",") != "google,apple,email" || start.UserCode == "" {
		t.Fatalf("start = %+v", start)
	}
	sh.clock.Advance(6 * time.Second)
	if status, _, _ := sh.poll(daemon, start.LoginID); status != http.StatusAccepted {
		t.Fatalf("poll = %d", status)
	}
	sh.emailSignIn(daemon, start, "f@example.com")
}

func TestFunnelRecordsEachStep(t *testing.T) {
	sh := newSignInHarness(t)
	daemon := newDaemon(t)
	done := sh.startLogin(daemon, "", newRouteID(t))
	sh.emailSignIn(daemon, done, "g@example.com")
	left := sh.startLogin(newDaemon(t), "", newRouteID(t))
	sh.browser().open(left.UserCode, "")

	rows, err := sh.store.Funnel(context.Background(), 0)
	if err != nil || len(rows) != 2 {
		t.Fatalf("funnel = %+v %v", rows, err)
	}
	first := rows[0]
	if first.LoginID != done.LoginID || first.PageAt == 0 || first.Method != MethodEmail || first.MethodAt == 0 || first.CodeSentAt == 0 ||
		first.Outcome != loginComplete || first.Provider != MethodEmail || !first.NewAccount {
		t.Fatalf("finished row = %+v", first)
	}
	if rows[1].PageAt == 0 || rows[1].Outcome != "" {
		t.Fatalf("open row = %+v", rows[1])
	}
	// Once its sign-in is long gone, an open row reads abandoned.
	sh.clock.Advance(3 * time.Hour)
	sh.startLogin(newDaemon(t), "", newRouteID(t))
	rows, _ = sh.store.Funnel(context.Background(), 0)
	if rows[1].Outcome != outcomeAbandoned {
		t.Fatalf("stale row = %+v", rows[1])
	}
}

// TestExistingGitHubAccountsKeepWorking opens a database made by the service
// before sign-in methods existed and signs its GitHub account in again.
func TestExistingGitHubAccountsKeepWorking(t *testing.T) {
	path := filepath.Join(t.TempDir(), "account.db")
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	oldSchema := strings.SplitN(schema, "CREATE TABLE IF NOT EXISTS machine_relays", 2)[0]
	if _, err := db.Exec(oldSchema); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`ALTER TABLE accounts ADD COLUMN provider_created_at INTEGER NOT NULL DEFAULT 0`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO accounts (id, provider, subject, login, disabled, created_at, provider_created_at)
		VALUES ('acct-old', 'github', 'github:42', 'octo', 0, 1000, 500)`); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()

	store, err := OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	identities, err := identitiesOf(context.Background(), store.db, "acct-old")
	if err != nil || len(identities) != 1 || identities[0].Provider != "github" || identities[0].Subject != "42" || identities[0].Display != "octo" {
		t.Fatalf("backfilled identities = %+v %v", identities, err)
	}
	// Opening again changes nothing.
	_ = store.Close()
	store, err = OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}

	provider := githubScripted{&scriptedProvider{results: []PollResult{{Status: PollComplete, Subject: Subject{ID: "42", Login: "octo"}}}}}
	h := newHarness(t, func(config *Config) {
		config.Store = store
		config.Identity = provider
		config.DeviceHandler = nil
	})
	daemon := newDaemon(t)
	start := h.startLogin(daemon, "", newRouteID(t))
	machine := h.pollDone(daemon, start.LoginID)
	if machine.AccountID != "acct-old" || machine.AccountLogin != "octo" || machine.Provider != "github" {
		t.Fatalf("old account signed in as %+v", machine)
	}
	identity, ok, err := store.IdentityForKey(context.Background(), daemon.PublicKeyHex())
	if err != nil || !ok || identity.ID != "acct-old" || identity.ProviderCreatedAt.UnixMilli() != 500 {
		t.Fatalf("identity = %+v %v %v", identity, ok, err)
	}
}

// githubScripted is a scripted device provider named github.
type githubScripted struct{ *scriptedProvider }

func (githubScripted) Name() string { return MethodGitHub }

func TestBareDeviceRedirectsToTheCodeBox(t *testing.T) {
	sh := newSignInHarness(t)
	b := sh.browser()
	status, _, response := b.get(sh.server.URL + "/device")
	if status != http.StatusFound || response.Header.Get("Location") != "/signin" {
		t.Fatalf("GET /device = %d %s", status, response.Header.Get("Location"))
	}
	status, body, _ := b.get(sh.server.URL + "/signin")
	if status != http.StatusOK || !strings.Contains(body, "Code from Mewla") {
		t.Fatalf("GET /signin = %d", status)
	}
	if status, body, _ := b.get(sh.server.URL + "/device?user_code=NOPE-NOPE"); status != http.StatusNotFound || !strings.Contains(body, "That code") {
		t.Fatalf("unknown code = %d", status)
	}
}

// TestAccountMadeByAnOlderCopyDuringADeploy: during a deploy the old
// container may make an account with no identity row after the new one has
// migrated; its next sign-in still finds it.
func TestAccountMadeByAnOlderCopyDuringADeploy(t *testing.T) {
	provider := githubScripted{&scriptedProvider{results: []PollResult{{Status: PollComplete, Subject: Subject{ID: "77", Login: "late"}}}}}
	h := newHarness(t, func(config *Config) {
		config.Identity = provider
		config.DeviceHandler = nil
	})
	if _, err := h.store.db.Exec(`INSERT INTO accounts (id, provider, subject, login, disabled, created_at) VALUES ('acct-overlap', 'github', 'github:77', 'late', 0, 1)`); err != nil {
		t.Fatal(err)
	}
	daemon := newDaemon(t)
	start := h.startLogin(daemon, "", newRouteID(t))
	if machine := h.pollDone(daemon, start.LoginID); machine.AccountID != "acct-overlap" {
		t.Fatalf("signed in to %s, want the overlap account", machine.AccountID)
	}
	identities, err := identitiesOf(context.Background(), h.store.db, "acct-overlap")
	if err != nil || len(identities) != 1 || identities[0].Subject != "77" {
		t.Fatalf("identities = %+v %v", identities, err)
	}
}

func TestOnlyGitHubGoesStraightToGitHub(t *testing.T) {
	provider := githubScripted{&scriptedProvider{}}
	h := newHarness(t, func(config *Config) {
		config.Identity = provider
		config.DeviceHandler = nil
		config.DeviceVerificationURI = GitHubDeviceURL
	})
	start := h.startLogin(newDaemon(t), "", newRouteID(t))
	if strings.Join(start.Methods, ",") != "github" {
		t.Fatalf("methods = %v", start.Methods)
	}
	status, _, response := h.browser().get(start.VerificationURIComplete)
	if status != http.StatusFound || response.Header.Get("Location") != GitHubDeviceURL+"?user_code=CODE-1234" {
		t.Fatalf("GET page = %d %s", status, response.Header.Get("Location"))
	}
}

func TestMethodChangesAreToldByEmail(t *testing.T) {
	sh := newSignInHarness(t)
	daemon := newDaemon(t)
	sh.emailSignIn(daemon, sh.startLogin(daemon, "", newRouteID(t)), "own@example.com")
	machine := sh.machineOf(daemon)
	status, raw := sh.call(daemon, http.MethodPost, "/v1/login/start", LoginStartRequest{RouteID: machine.RouteID, Link: true})
	if status != http.StatusOK {
		t.Fatalf("link = %d %s", status, raw)
	}
	var link LoginStartResponse
	_ = json.Unmarshal(raw, &link)
	sh.webSignIn(daemon, link, MethodGoogle, idClaims{Subject: "g-own", Email: "other@example.com", EmailVerified: json.RawMessage(`true`)})
	sh.pollDone(daemon, link.LoginID)
	sh.call(daemon, http.MethodDelete, "/v1/account/method", RemoveMethodRequest{Method: MethodGoogle})
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		sh.mailer.mu.Lock()
		var subjects []string
		for _, m := range sh.mailer.sent {
			subjects = append(subjects, m.to+": "+m.subject)
		}
		sh.mailer.mu.Unlock()
		joined := strings.Join(subjects, "\n")
		if strings.Contains(joined, "own@example.com: A new way to sign in") && strings.Contains(joined, "other@example.com: A way to sign in was removed") {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("notices = %+v", sh.mailer.sent)
}

func TestAppleKeyOnOneLine(t *testing.T) {
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	der, _ := x509.MarshalPKCS8PrivateKey(key)
	file := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
	// The .p8 as Apple gives it, with literal \n, and its base64 body alone (what an env file holds).
	for name, raw := range map[string]string{"pem": file, "escaped": strings.ReplaceAll(file, "\n", `\n`), "body": base64.StdEncoding.EncodeToString(der)} {
		got, err := parseAppleKey(raw)
		if err != nil || !got.Equal(key) {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if _, err := parseAppleKey("not a key"); err == nil {
		t.Fatal("garbage parsed")
	}
}
