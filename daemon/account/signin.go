package account

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/daoleno/mewla/daemon/applog"
	"github.com/daoleno/mewla/daemon/clientaddr"
)

// The sign-in page. A computer starts a sign-in (POST /v1/login/start) and
// shows a code with a link to {public}/device?user_code=CODE. The page shows
// the same code, so the person can see it is the sign-in they started, and
// offers every method the service has: Google, Apple, GitHub and email. Each
// ends in completeLogin, and the computer's next poll gets its machine, so the
// computer side is the same for every method. GitHub keeps its own device
// code page: the code it shows there is the same code.
//
// Nothing signs in from a link alone: a method is a button on the page, sent
// with the page's own cookie (SameSite=Lax), so another site cannot press it.

const (
	pageCookie = "mewla_signin"
	// webCookie ties a Google or Apple return to the browser that left. Apple
	// returns by a cross-site POST, which a Lax cookie does not ride.
	webCookie = "mewla_signin_web"
	// pageLookupsPerIPHour bounds the codes one client address looks up.
	pageLookupsPerIPHour = 120
	// pendingCodeTTL is how long a code Mewla made itself holds (when the
	// GitHub device flow could not start).
	pendingCodeTTL      = 15 * time.Minute
	pendingCodeInterval = 5 * time.Second
)

var (
	errBadEmail       = errors.New("bad email")
	errTooManyCodes   = errors.New("too many codes")
	errEmailSendFail  = errors.New("send failed")
	errNoEmailMethod  = errors.New("email sign-in is off")
	errWrongCode      = errors.New("wrong code")
	errCodeExpired    = errors.New("code expired")
	errSignInFinished = errors.New("sign-in finished")
)

// methods lists what the page offers, in the order it shows them.
func (s *Service) methods(login loginRecord) []string {
	var out []string
	if s.config.Google != nil {
		out = append(out, MethodGoogle)
	}
	if s.config.Apple != nil {
		out = append(out, MethodApple)
	}
	// The device provider (GitHub) only when its own code is the one shown.
	if login.ProviderHandle != "" {
		out = append(out, s.config.Identity.Name())
	}
	if s.config.Mailer != nil {
		out = append(out, MethodEmail)
	}
	return out
}

// startMethods is what a start answers: the methods any new sign-in has.
func (s *Service) startMethods(deviceStarted bool) []string {
	login := loginRecord{}
	if deviceStarted {
		login.ProviderHandle = "x"
	}
	return s.methods(login)
}

func (s *Service) webProvider(method string) *WebProvider {
	switch method {
	case MethodGoogle:
		return s.config.Google
	case MethodApple:
		return s.config.Apple
	}
	return nil
}

func (s *Service) publicURL() string { return strings.TrimRight(s.config.PublicURL, "/") }

// finishSignIn completes a pending login for subject from method, and says
// what the person is told: "" when signed in, else why not.
func (s *Service) finishSignIn(ctx context.Context, login loginRecord, method string, subject Subject) (string, error) {
	if strings.TrimSpace(subject.ID) == "" {
		return "", errors.New("empty subject")
	}
	now := s.now()
	if login.Status != loginPending || now.UnixMilli() >= login.ExpiresAtMS {
		return "", errSignInFinished
	}
	machine, account, created, err := s.config.Store.completeLogin(ctx, completeLoginParams{
		Login:       login,
		Provider:    method,
		Subject:     subject,
		MaxMachines: s.config.MaxMachinesPerAccount,
		NowMS:       now.UnixMilli(),
		NewID:       func() (string, error) { return randomHex(16) },
		NewLabel:    newLabel,
	})
	refused := func(reason, message string) (string, error) {
		logger.Info("login refused", slog.String("login", shortID(login.ID)), slog.String("method", method), slog.String("reason", reason))
		return message, nil
	}
	switch {
	case errors.Is(err, errDisabled):
		return refused("disabled", "This Mewla account can't sign in.")
	case errors.Is(err, errQuota):
		return refused("quota", "Your Mewla account has as many computers as it can. Sign one out first.")
	case errors.Is(err, errRouteConflict):
		return refused("route-conflict", "Another computer holds this computer's address.")
	case errors.Is(err, errIdentityTaken):
		return refused("taken", "That account already belongs to another Mewla account.")
	case err != nil:
		return "", err
	}
	logger.Info("login complete",
		slog.String("login", shortID(login.ID)),
		slog.String("method", method),
		slog.String("account", account.ID),
		slog.String("machine", machine.ID),
		slog.String("label", machine.Label),
		slog.Bool("machine_created", created),
		slog.Bool("link", login.LinkAccountID != ""),
	)
	if login.LinkAccountID != "" {
		s.notifyMethodChange(account.ID, true, method)
	}
	return "", nil
}

// notifyMethodChange emails an account's verified addresses (and extra, the
// address of a method just removed) that a way to sign in changed. It runs in
// the background and only logs a failure.
func (s *Service) notifyMethodChange(accountID string, added bool, method string, extra ...string) {
	if s.config.Mailer == nil {
		return
	}
	emails, err := s.config.Store.verifiedEmails(context.Background(), accountID)
	if err != nil {
		logger.Warn("sign-in method notice not sent", applog.Err(err))
		return
	}
	seen := map[string]bool{}
	var to []string
	for _, email := range append(emails, extra...) {
		if email = normalizeEmail(email); email != "" && !seen[email] {
			seen[email] = true
			to = append(to, email)
		}
	}
	subject, body := methodChangeMessage(added, method)
	go func() {
		for _, address := range to {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			if err := s.config.Mailer.Send(ctx, address, subject, body); err != nil {
				logger.Warn("sign-in method notice not sent", applog.Err(err), slog.String("account", accountID))
			}
			cancel()
		}
	}()
}

// sendEmailCode sends a new code for login to email.
func (s *Service) sendEmailCode(ctx context.Context, login loginRecord, rawEmail string, r *http.Request) (string, error) {
	if s.config.Mailer == nil {
		return "", errNoEmailMethod
	}
	email, ok := cleanEmail(rawEmail)
	if !ok {
		return "", errBadEmail
	}
	now := s.now()
	if login.Status != loginPending || now.UnixMilli() >= login.ExpiresAtMS {
		return "", errSignInFinished
	}
	if !s.emailSendsByIP.Allow("ip:"+clientaddr.Key(clientaddr.IP(r)), now) ||
		!s.emailSendsByAddress.Allow(email, now) {
		return "", errTooManyCodes
	}
	code, err := newEmailCode()
	if err != nil {
		return "", err
	}
	set, err := s.config.Store.setEmailCode(ctx, login.ID, email, codeHash(login.ID, code), now.Add(emailCodeTTL).UnixMilli(), emailCodeSends)
	if err != nil {
		return "", err
	}
	if !set {
		return "", errTooManyCodes
	}
	subject, body := emailCodeMessage(code)
	sendCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	if err := s.config.Mailer.Send(sendCtx, email, subject, body); err != nil {
		logger.Warn("sign-in code not sent", applog.Err(err), slog.String("login", shortID(login.ID)))
		_ = s.config.Store.dropEmailCode(ctx, login.ID)
		return "", errEmailSendFail
	}
	s.config.Store.funnelStep(ctx, login.ID, "code", MethodEmail, now.UnixMilli())
	logger.Info("sign-in code sent", slog.String("login", shortID(login.ID)))
	return email, nil
}

// checkEmailCode signs login in when code is the one last sent. A wrong code
// returns errWrongCode with the tries left.
func (s *Service) checkEmailCode(ctx context.Context, login loginRecord, rawCode string) (string, int, error) {
	now := s.now()
	if login.Status != loginPending || now.UnixMilli() >= login.ExpiresAtMS {
		return "", 0, errSignInFinished
	}
	if login.CodeHash == "" || now.UnixMilli() >= login.CodeExpiresAtMS {
		return "", 0, errCodeExpired
	}
	attempts, err := s.config.Store.countCodeAttempt(ctx, login.ID)
	if err != nil {
		return "", 0, err
	}
	if attempts > emailCodeAttempts {
		_ = s.config.Store.dropEmailCode(ctx, login.ID)
		return "", 0, errCodeExpired
	}
	code := cleanCode(rawCode)
	if len(code) != emailCodeDigits || subtle.ConstantTimeCompare([]byte(codeHash(login.ID, code)), []byte(login.CodeHash)) != 1 {
		left := emailCodeAttempts - attempts
		if left <= 0 {
			_ = s.config.Store.dropEmailCode(ctx, login.ID)
			return "", 0, errCodeExpired
		}
		return "", left, errWrongCode
	}
	_ = s.config.Store.dropEmailCode(ctx, login.ID)
	message, err := s.finishSignIn(ctx, login, MethodEmail, Subject{ID: login.Email, Email: login.Email, EmailVerified: true})
	return message, 0, err
}

// --- The page ---

type pageData struct {
	State     string // enter, choose, email, code, done, error
	UserCode  string
	Token     string
	Methods   []pageMethod
	Only      string // the one method a link asked for
	Email     string
	Error     string
	Message   string
	Link      bool
	DevMethod string
}

type pageMethod struct {
	Method string
	Label  string
}

func methodLabel(method string) string {
	switch method {
	case MethodGoogle:
		return "Continue with Google"
	case MethodApple:
		return "Continue with Apple"
	case MethodGitHub:
		return "Continue with GitHub"
	case MethodEmail:
		return "Continue with email"
	case "dev":
		return "Continue with a development name"
	}
	return "Continue with " + method
}

func (s *Service) renderPage(w http.ResponseWriter, status int, data pageData) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; img-src data:; form-action 'self' https://accounts.google.com https://appleid.apple.com https://github.com; base-uri 'none'; frame-ancestors 'none'")
	w.WriteHeader(status)
	_ = signInPage.Execute(w, data)
}

func (s *Service) secureCookies() bool { return strings.HasPrefix(s.publicURL(), "https://") }

// pageToken is the page's own cookie, made on first sight; forms carry it.
func (s *Service) pageToken(w http.ResponseWriter, r *http.Request) string {
	if cookie, err := r.Cookie(pageCookie); err == nil && len(cookie.Value) == 32 {
		return cookie.Value
	}
	token, _ := randomHex(16)
	http.SetCookie(w, &http.Cookie{Name: pageCookie, Value: token, Path: "/", HttpOnly: true,
		Secure: s.secureCookies(), SameSite: http.SameSiteLaxMode, MaxAge: int(time.Hour / time.Second)})
	return token
}

// formOK: a POST from this page, with its cookie.
func formOK(r *http.Request) bool {
	cookie, err := r.Cookie(pageCookie)
	return err == nil && len(cookie.Value) == 32 &&
		subtle.ConstantTimeCompare([]byte(cookie.Value), []byte(r.PostForm.Get("token"))) == 1
}

// pageLogin finds the open sign-in of a code typed or linked, counting the
// lookup against the client address.
func (s *Service) pageLogin(r *http.Request, raw string) (loginRecord, string, error) {
	userCode := normalizeUserCode(raw)
	if userCode == "" {
		return loginRecord{}, "", errNotFound
	}
	if !s.pageLookups.Allow("ip:"+clientaddr.Key(clientaddr.IP(r)), s.now()) {
		return loginRecord{}, userCode, errTooManyCodes
	}
	login, err := s.config.Store.pendingByUserCode(r.Context(), userCode, s.now().UnixMilli())
	if err != nil && !strings.Contains(userCode, "-") && len(userCode) == 8 {
		// Typed without its hyphen.
		userCode = userCode[:4] + "-" + userCode[4:]
		login, err = s.config.Store.pendingByUserCode(r.Context(), userCode, s.now().UnixMilli())
	}
	return login, userCode, err
}

func (s *Service) choosePage(login loginRecord, userCode, token, only string) pageData {
	data := pageData{State: "choose", UserCode: userCode, Token: token, Link: login.LinkAccountID != ""}
	for _, method := range s.methods(login) {
		data.Methods = append(data.Methods, pageMethod{Method: method, Label: methodLabel(method)})
	}
	for _, method := range data.Methods {
		if method.Method == only {
			data.Only = only
		}
	}
	return data
}

// handleDevicePage is GET /device: the code, then the methods.
func (s *Service) handleDevicePage(w http.ResponseWriter, r *http.Request) {
	raw := r.URL.Query().Get("user_code")
	if strings.TrimSpace(raw) == "" {
		// The bare address a terminal prints next to the code. It redirects,
		// as it did when it went to GitHub (the deploy check counts on it).
		http.Redirect(w, r, "/signin", http.StatusFound)
		return
	}
	token := s.pageToken(w, r)
	login, userCode, err := s.pageLogin(r, raw)
	switch {
	case errors.Is(err, errTooManyCodes):
		s.renderPage(w, http.StatusTooManyRequests, pageData{State: "enter", Token: token, UserCode: userCode, Error: "Too many tries from this network. Try again later."})
		return
	case errors.Is(err, errNotFound):
		s.renderPage(w, http.StatusNotFound, pageData{State: "enter", Token: token, UserCode: userCode, Error: "That code isn't open. Check it, or start the sign-in again."})
		return
	case err != nil:
		s.internalPage(w, "device page", err)
		return
	}
	s.config.Store.funnelStep(r.Context(), login.ID, "page", "", s.now().UnixMilli())
	if methods := s.methods(login); len(methods) == 1 && methods[0] == MethodGitHub {
		// GitHub is the only way: straight to its page, as before there were
		// others. GitHub asks the person to confirm the code there.
		s.config.Store.funnelStep(r.Context(), login.ID, "method", MethodGitHub, s.now().UnixMilli())
		http.Redirect(w, r, s.deviceTarget(userCode), http.StatusFound)
		return
	}
	data := s.choosePage(login, userCode, token, strings.TrimSpace(r.URL.Query().Get("method")))
	if data.Only == MethodEmail {
		data.State = "email"
	}
	s.renderPage(w, http.StatusOK, data)
}

// handleEnterPage is GET /signin: a box for the code.
func (s *Service) handleEnterPage(w http.ResponseWriter, r *http.Request) {
	s.renderPage(w, http.StatusOK, pageData{State: "enter", Token: s.pageToken(w, r)})
}

// handleDeviceForm is POST /device: a method pressed, an email given, or a
// code typed.
func (s *Service) handleDeviceForm(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
	if err := r.ParseForm(); err != nil {
		s.renderPage(w, http.StatusBadRequest, pageData{State: "enter", Error: "The form could not be read."})
		return
	}
	token := s.pageToken(w, r)
	if !formOK(r) {
		s.renderPage(w, http.StatusForbidden, pageData{State: "enter", Token: token, UserCode: normalizeUserCode(r.PostForm.Get("user_code")),
			Error: "This page expired. Open the sign-in link again."})
		return
	}
	login, userCode, err := s.pageLogin(r, r.PostForm.Get("user_code"))
	switch {
	case errors.Is(err, errTooManyCodes):
		s.renderPage(w, http.StatusTooManyRequests, pageData{State: "enter", Token: token, UserCode: userCode, Error: "Too many tries from this network. Try again later."})
		return
	case errors.Is(err, errNotFound):
		s.renderPage(w, http.StatusNotFound, pageData{State: "enter", Token: token, UserCode: userCode, Error: "That code isn't open. Check it, or start the sign-in again."})
		return
	case err != nil:
		s.internalPage(w, "device form", err)
		return
	}
	data := s.choosePage(login, userCode, token, "")
	method := r.PostForm.Get("method")
	offered := false
	for _, m := range data.Methods {
		offered = offered || m.Method == method
	}
	if !offered {
		s.renderPage(w, http.StatusBadRequest, data)
		return
	}
	now := s.now()
	switch method {
	case MethodGoogle, MethodApple:
		s.config.Store.funnelStep(r.Context(), login.ID, "method", method, now.UnixMilli())
		s.startWeb(w, r, login, s.webProvider(method))
	case MethodEmail:
		s.config.Store.funnelStep(r.Context(), login.ID, "method", method, now.UnixMilli())
		s.emailForm(w, r, login, data)
	default:
		// The device provider: GitHub's own page, where the same code goes.
		s.config.Store.funnelStep(r.Context(), login.ID, "method", method, now.UnixMilli())
		http.Redirect(w, r, s.deviceTarget(userCode), http.StatusSeeOther)
	}
}

// deviceTarget is the device provider's own page for a code.
func (s *Service) deviceTarget(userCode string) string {
	target := s.config.DeviceVerificationURI
	if target == "" {
		target = GitHubDeviceURL
	}
	if strings.Contains(target, "?") {
		target += "&"
	} else {
		target += "?"
	}
	return target + "user_code=" + url.QueryEscape(userCode)
}

// emailForm runs the email steps: send a code, then check it.
func (s *Service) emailForm(w http.ResponseWriter, r *http.Request, login loginRecord, data pageData) {
	data.Only = MethodEmail
	switch {
	case r.PostForm.Get("code") != "" || r.PostForm.Get("step") == "code":
		data.State, data.Email = "code", login.Email
		message, left, err := s.checkEmailCode(r.Context(), login, r.PostForm.Get("code"))
		switch {
		case errors.Is(err, errWrongCode):
			data.Error = fmt.Sprintf("That code isn't right. %d %s left.", left, plural(left, "try", "tries"))
			s.renderPage(w, http.StatusBadRequest, data)
		case errors.Is(err, errCodeExpired):
			data.State, data.Error = "email", "That code expired. Send a new one."
			s.renderPage(w, http.StatusGone, data)
		case errors.Is(err, errSignInFinished):
			s.renderPage(w, http.StatusGone, pageData{State: "error", Message: "This sign-in already ended. Start it again from Mewla."})
		case err != nil:
			s.internalPage(w, "email code", err)
		case message != "":
			s.renderPage(w, http.StatusForbidden, pageData{State: "error", Message: message})
		default:
			s.renderPage(w, http.StatusOK, pageData{State: "done", Link: data.Link})
		}
	case r.PostForm.Get("email") != "":
		data.State = "email"
		email, err := s.sendEmailCode(r.Context(), login, r.PostForm.Get("email"), r)
		data.Email = strings.TrimSpace(r.PostForm.Get("email"))
		switch {
		case errors.Is(err, errBadEmail):
			data.Error = "Enter an email address like you@example.com."
			s.renderPage(w, http.StatusBadRequest, data)
		case errors.Is(err, errTooManyCodes):
			data.Error = "Too many codes for now. Try again in an hour."
			s.renderPage(w, http.StatusTooManyRequests, data)
		case errors.Is(err, errEmailSendFail):
			data.Error = "The email could not be sent. Try again."
			s.renderPage(w, http.StatusBadGateway, data)
		case errors.Is(err, errSignInFinished):
			s.renderPage(w, http.StatusGone, pageData{State: "error", Message: "This sign-in already ended. Start it again from Mewla."})
		case err != nil:
			s.internalPage(w, "email send", err)
		default:
			data.State, data.Email = "code", email
			s.renderPage(w, http.StatusOK, data)
		}
	default:
		data.State = "email"
		s.renderPage(w, http.StatusOK, data)
	}
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// startWeb sends the browser to Google or Apple.
func (s *Service) startWeb(w http.ResponseWriter, r *http.Request, login loginRecord, provider *WebProvider) {
	state, err1 := randomHex(24)
	nonce, err2 := randomHex(16)
	verifier, err3 := randomHex(32)
	browser, err4 := randomHex(16)
	if err := errors.Join(err1, err2, err3, err4); err != nil {
		s.internalPage(w, "web start", err)
		return
	}
	secret := oidcSecret{Nonce: nonce}
	if provider.PKCE {
		secret.Verifier = verifier
	}
	encoded, _ := json.Marshal(secret)
	ok, err := s.config.Store.startBrowserSignIn(r.Context(), login.ID, state, string(encoded), hashToken(browser))
	if err != nil {
		s.internalPage(w, "web start", err)
		return
	}
	if !ok {
		s.renderPage(w, http.StatusGone, pageData{State: "error", Message: "This sign-in already ended. Start it again from Mewla."})
		return
	}
	sameSite := http.SameSiteLaxMode
	if provider.FormPost && s.secureCookies() {
		sameSite = http.SameSiteNoneMode
	}
	http.SetCookie(w, &http.Cookie{Name: webCookie, Value: browser, Path: provider.Callback(), HttpOnly: true,
		Secure: s.secureCookies(), SameSite: sameSite, MaxAge: int(pendingCodeTTL / time.Second)})
	http.Redirect(w, r, provider.authorizeURL(s.publicURL()+provider.Callback(), state, secret), http.StatusSeeOther)
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// handleWebCallback is the provider's return: GET for Google, POST for Apple.
func (s *Service) handleWebCallback(provider *WebProvider) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
		if err := r.ParseForm(); err != nil {
			s.renderPage(w, http.StatusBadRequest, pageData{State: "error", Message: "The answer could not be read. Start the sign-in again."})
			return
		}
		state := r.Form.Get("state")
		login, err := s.config.Store.loginByState(r.Context(), state)
		if errors.Is(err, errNotFound) {
			s.renderPage(w, http.StatusBadRequest, pageData{State: "error", Message: "This sign-in link was already used or has expired. Start it again from Mewla."})
			return
		}
		if err != nil {
			s.internalPage(w, "web callback", err)
			return
		}
		cookie, cookieErr := r.Cookie(webCookie)
		if cookieErr != nil || subtle.ConstantTimeCompare([]byte(hashToken(cookie.Value)), []byte(login.BrowserHash)) != 1 {
			logger.Info("web sign-in return refused", slog.String("login", shortID(login.ID)), slog.String("method", provider.Method), slog.String("reason", "browser"))
			s.renderPage(w, http.StatusForbidden, pageData{State: "error", Message: "Finish the sign-in in the browser you started it in."})
			return
		}
		used, err := s.config.Store.endBrowserSignIn(r.Context(), login.ID, state)
		if err != nil || !used {
			s.renderPage(w, http.StatusBadRequest, pageData{State: "error", Message: "This sign-in link was already used. Start it again from Mewla."})
			return
		}
		http.SetCookie(w, &http.Cookie{Name: webCookie, Value: "", Path: provider.Callback(), MaxAge: -1, HttpOnly: true, Secure: s.secureCookies()})
		if denied := r.Form.Get("error"); denied != "" {
			logger.Info("web sign-in declined", slog.String("login", shortID(login.ID)), slog.String("method", provider.Method), slog.String("error", sanitizeErrorCode(denied)))
			data := s.choosePage(login, login.UserCode, s.pageToken(w, r), "")
			data.Error = "The sign-in was cancelled. Pick a way to continue."
			s.renderPage(w, http.StatusOK, data)
			return
		}
		var secret oidcSecret
		if err := json.Unmarshal([]byte(login.OIDCSecret), &secret); err != nil || secret.Nonce == "" {
			s.renderPage(w, http.StatusBadRequest, pageData{State: "error", Message: "Start the sign-in again from Mewla."})
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), identityCallTimeout)
		defer cancel()
		subject, err := provider.exchange(ctx, r.Form.Get("code"), s.publicURL()+provider.Callback(), secret, s.now())
		if err != nil {
			logger.Warn("web sign-in failed", applog.Err(err), slog.String("login", shortID(login.ID)), slog.String("method", provider.Method))
			s.renderPage(w, http.StatusBadGateway, pageData{State: "error", Message: "The sign-in did not finish. Start it again from Mewla."})
			return
		}
		if provider.Method == MethodApple && subject.Login == "" {
			subject.Login = appleName(r.Form.Get("user"))
		}
		message, err := s.finishSignIn(r.Context(), login, provider.Method, subject)
		switch {
		case errors.Is(err, errSignInFinished):
			s.renderPage(w, http.StatusGone, pageData{State: "error", Message: "This sign-in already ended. Start it again from Mewla."})
		case err != nil:
			s.internalPage(w, "web finish", err)
		case message != "":
			s.renderPage(w, http.StatusForbidden, pageData{State: "error", Message: message})
		default:
			s.renderPage(w, http.StatusOK, pageData{State: "done", Link: login.LinkAccountID != ""})
		}
	}
}

func (s *Service) internalPage(w http.ResponseWriter, operation string, err error) {
	logger.Error("request failed", applog.Err(err), slog.String("operation", operation))
	s.renderPage(w, http.StatusInternalServerError, pageData{State: "error", Message: "Something went wrong. Try again."})
}

// --- Email from a computer, for a terminal with no browser at hand ---

// LoginEmailRequest is POST /v1/login/email: send a code for a login.
type LoginEmailRequest struct {
	LoginID string `json:"login_id"`
	Email   string `json:"email"`
}

// LoginCodeRequest is POST /v1/login/code: the code the person typed.
type LoginCodeRequest struct {
	LoginID string `json:"login_id"`
	Code    string `json:"code"`
}

// ownLogin loads a pending login the signing computer started.
func (s *Service) ownLogin(w http.ResponseWriter, r *http.Request, id string) (loginRecord, bool) {
	id = strings.ToLower(strings.TrimSpace(id))
	login, err := s.config.Store.getLogin(r.Context(), id)
	if errors.Is(err, errNotFound) || (err == nil && login.DaemonPublicKey != daemonKey(r)) {
		writeError(w, http.StatusNotFound, "unknown login")
		return loginRecord{}, false
	}
	if err != nil {
		s.internalError(w, "load login", err)
		return loginRecord{}, false
	}
	return login, true
}

func (s *Service) handleLoginEmail(w http.ResponseWriter, r *http.Request) {
	var request LoginEmailRequest
	if !decodeJSON(w, r, &request) {
		return
	}
	login, ok := s.ownLogin(w, r, request.LoginID)
	if !ok {
		return
	}
	s.config.Store.funnelStep(r.Context(), login.ID, "method", MethodEmail, s.now().UnixMilli())
	_, err := s.sendEmailCode(r.Context(), login, request.Email, r)
	switch {
	case errors.Is(err, errNoEmailMethod):
		writeError(w, http.StatusNotImplemented, "email_unavailable")
	case errors.Is(err, errBadEmail):
		writeError(w, http.StatusBadRequest, "bad_email")
	case errors.Is(err, errTooManyCodes):
		writeError(w, http.StatusTooManyRequests, "too_many_codes")
	case errors.Is(err, errEmailSendFail):
		writeError(w, http.StatusBadGateway, "send_failed")
	case errors.Is(err, errSignInFinished):
		writeError(w, http.StatusGone, "expired")
	case err != nil:
		s.internalError(w, "email send", err)
	default:
		writeJSON(w, http.StatusOK, map[string]string{"status": "code_sent"})
	}
}

func (s *Service) handleLoginCode(w http.ResponseWriter, r *http.Request) {
	var request LoginCodeRequest
	if !decodeJSON(w, r, &request) {
		return
	}
	login, ok := s.ownLogin(w, r, request.LoginID)
	if !ok {
		return
	}
	message, left, err := s.checkEmailCode(r.Context(), login, request.Code)
	switch {
	case errors.Is(err, errWrongCode):
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "wrong_code", "tries_left": left})
	case errors.Is(err, errCodeExpired):
		writeError(w, http.StatusGone, "code_expired")
	case errors.Is(err, errSignInFinished):
		writeError(w, http.StatusGone, "expired")
	case err != nil:
		s.internalError(w, "email code", err)
	case message != "":
		writeError(w, http.StatusForbidden, message)
	default:
		writeJSON(w, http.StatusOK, map[string]string{"status": loginComplete})
	}
}
