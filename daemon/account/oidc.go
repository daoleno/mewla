package account

import (
	"context"
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// WebProvider is a browser sign-in with an OpenID Connect provider (Google,
// Sign in with Apple): the sign-in page sends the browser to the provider,
// which comes back to Callback with a code the service exchanges for an ID
// token. The token comes straight from the provider's token endpoint over
// TLS, so its issuer is the provider: OpenID Connect Core 1.0 §3.1.3.7 lets
// TLS server validation stand in for the token's signature on this path. The
// audience, issuer, expiry and nonce are still checked.
type WebProvider struct {
	// Method is "google" or "apple".
	Method   string
	ClientID string
	// ClientSecret returns the client secret for a token request: Google's is
	// fixed, Apple's is a short-lived JWT (AppleSecret).
	ClientSecret func(now time.Time) (string, error)
	AuthURL      string
	TokenURL     string
	// Issuers are the accepted "iss" values.
	Issuers []string
	Scope   string
	// FormPost asks for the answer as a POST (Apple, when it shares a name or
	// an email); otherwise it is a GET with the code in the query.
	FormPost bool
	// PKCE adds an S256 code challenge (Google).
	PKCE bool
	// Extra authorization parameters, such as Google's prompt.
	Extra  url.Values
	Client *http.Client
}

// Callback is the path the provider returns to, as registered with it.
func (p *WebProvider) Callback() string { return "/" + p.Method + "/callback" }

// oidcSecret holds what a browser sign-in keeps server side between the
// redirect and the callback.
type oidcSecret struct {
	Verifier string `json:"v,omitempty"`
	Nonce    string `json:"n"`
}

func (p *WebProvider) authorizeURL(redirectURI, state string, secret oidcSecret) string {
	query := url.Values{}
	query.Set("client_id", p.ClientID)
	query.Set("redirect_uri", redirectURI)
	query.Set("response_type", "code")
	query.Set("scope", p.Scope)
	query.Set("state", state)
	query.Set("nonce", secret.Nonce)
	if p.FormPost {
		query.Set("response_mode", "form_post")
	}
	if p.PKCE {
		sum := sha256.Sum256([]byte(secret.Verifier))
		query.Set("code_challenge", base64.RawURLEncoding.EncodeToString(sum[:]))
		query.Set("code_challenge_method", "S256")
	}
	for key, values := range p.Extra {
		for _, value := range values {
			query.Add(key, value)
		}
	}
	separator := "?"
	if strings.Contains(p.AuthURL, "?") {
		separator = "&"
	}
	return p.AuthURL + separator + query.Encode()
}

// idClaims are the ID token claims a sign-in reads.
type idClaims struct {
	Issuer        string          `json:"iss"`
	Subject       string          `json:"sub"`
	Audience      json.RawMessage `json:"aud"`
	ExpiresAt     int64           `json:"exp"`
	Nonce         string          `json:"nonce"`
	Email         string          `json:"email"`
	EmailVerified json.RawMessage `json:"email_verified"`
	Name          string          `json:"name"`
}

// exchange trades the callback's code for the person's identity.
func (p *WebProvider) exchange(ctx context.Context, code, redirectURI string, secret oidcSecret, now time.Time) (Subject, error) {
	clientSecret, err := p.ClientSecret(now)
	if err != nil {
		return Subject{}, fmt.Errorf("%s client secret: %w", p.Method, err)
	}
	form := url.Values{}
	form.Set("grant_type", "authorization_code")
	form.Set("code", code)
	form.Set("redirect_uri", redirectURI)
	form.Set("client_id", p.ClientID)
	form.Set("client_secret", clientSecret)
	if p.PKCE {
		form.Set("code_verifier", secret.Verifier)
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, p.TokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return Subject{}, err
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("Accept", "application/json")
	client := p.Client
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	response, err := client.Do(request)
	if err != nil {
		return Subject{}, fmt.Errorf("%s token: %w", p.Method, redactURLError(err))
	}
	defer response.Body.Close()
	var body struct {
		IDToken string `json:"id_token"`
		Error   string `json:"error"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, maxIdentityBodyBytes)).Decode(&body); err != nil {
		return Subject{}, fmt.Errorf("%s token returned %s", p.Method, response.Status)
	}
	if response.StatusCode != http.StatusOK || body.IDToken == "" {
		return Subject{}, fmt.Errorf("%s token: %s (%s)", p.Method, sanitizeErrorCode(body.Error), response.Status)
	}
	claims, err := decodeIDToken(body.IDToken)
	if err != nil {
		return Subject{}, fmt.Errorf("%s id token: %w", p.Method, err)
	}
	if err := p.check(claims, secret.Nonce, now); err != nil {
		return Subject{}, fmt.Errorf("%s id token: %w", p.Method, err)
	}
	subject := Subject{ID: claims.Subject, Login: strings.TrimSpace(claims.Name), Email: normalizeEmail(claims.Email)}
	subject.EmailVerified = subject.Email != "" && claimTrue(claims.EmailVerified)
	return subject, nil
}

func (p *WebProvider) check(claims idClaims, nonce string, now time.Time) error {
	issuerOK := false
	for _, issuer := range p.Issuers {
		issuerOK = issuerOK || claims.Issuer == issuer
	}
	switch {
	case !issuerOK:
		return errors.New("wrong issuer")
	case !audienceHas(claims.Audience, p.ClientID):
		return errors.New("wrong audience")
	case claims.ExpiresAt == 0 || now.Unix() > claims.ExpiresAt+60:
		return errors.New("expired")
	case nonce == "" || claims.Nonce != nonce:
		return errors.New("wrong nonce")
	case strings.TrimSpace(claims.Subject) == "" || len(claims.Subject) > 255:
		return errors.New("missing subject")
	}
	return nil
}

func decodeIDToken(token string) (idClaims, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return idClaims{}, errors.New("malformed")
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return idClaims{}, errors.New("malformed payload")
	}
	var claims idClaims
	if err := json.Unmarshal(raw, &claims); err != nil {
		return idClaims{}, errors.New("malformed claims")
	}
	return claims, nil
}

// audienceHas reads "aud" as a string or a list.
func audienceHas(raw json.RawMessage, clientID string) bool {
	var one string
	if json.Unmarshal(raw, &one) == nil {
		return one == clientID
	}
	var many []string
	if json.Unmarshal(raw, &many) == nil {
		for _, audience := range many {
			if audience == clientID {
				return true
			}
		}
	}
	return false
}

// claimTrue reads a boolean claim Google sends as true and Apple as "true".
func claimTrue(raw json.RawMessage) bool {
	var value bool
	if json.Unmarshal(raw, &value) == nil {
		return value
	}
	var text string
	return json.Unmarshal(raw, &text) == nil && text == "true"
}

// NewGoogleProvider is Google sign-in with only openid, email and profile:
// Google treats these as non-sensitive, so the app needs no verification.
func NewGoogleProvider(clientID, clientSecret string) *WebProvider {
	return &WebProvider{
		Method:       MethodGoogle,
		ClientID:     clientID,
		ClientSecret: func(time.Time) (string, error) { return clientSecret, nil },
		AuthURL:      "https://accounts.google.com/o/oauth2/v2/auth",
		TokenURL:     "https://oauth2.googleapis.com/token",
		Issuers:      []string{"https://accounts.google.com", "accounts.google.com"},
		Scope:        "openid email profile",
		PKCE:         true,
		Extra:        url.Values{"prompt": {"select_account"}},
	}
}

// AppleConfig is a Sign in with Apple Services ID and its key.
type AppleConfig struct {
	// ServicesID is the Services ID (the web client id), TeamID the
	// developer team and KeyID the Sign in with Apple key's id.
	ServicesID string
	TeamID     string
	KeyID      string
	// PrivateKeyPEM is the key's .p8 file.
	PrivateKeyPEM string
}

// NewAppleProvider is Sign in with Apple on the web, asking for a name and
// an email (which the person may hide behind Apple's relay).
func NewAppleProvider(config AppleConfig) (*WebProvider, error) {
	key, err := parseAppleKey(config.PrivateKeyPEM)
	if err != nil {
		return nil, err
	}
	if config.ServicesID == "" || config.TeamID == "" || config.KeyID == "" {
		return nil, errors.New("apple sign-in needs a services id, team id and key id")
	}
	return &WebProvider{
		Method:   MethodApple,
		ClientID: config.ServicesID,
		ClientSecret: func(now time.Time) (string, error) {
			return appleClientSecret(key, config, now)
		},
		AuthURL:  "https://appleid.apple.com/auth/authorize",
		TokenURL: "https://appleid.apple.com/auth/token",
		Issuers:  []string{"https://appleid.apple.com"},
		Scope:    "name email",
		FormPost: true,
	}, nil
}

// parseAppleKey reads the .p8 as its PEM file, as that PEM with literal \n
// for line breaks, or as the base64 between its BEGIN and END lines on one
// line: an env file holds one line per variable.
func parseAppleKey(raw string) (*ecdsa.PrivateKey, error) {
	raw = strings.TrimSpace(strings.ReplaceAll(raw, `\n`, "\n"))
	var der []byte
	if block, _ := pem.Decode([]byte(raw)); block != nil {
		der = block.Bytes
	} else if body, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(raw), "")); err == nil {
		der = body
	} else {
		return nil, errors.New("apple key: neither PEM nor base64")
	}
	parsed, err := x509.ParsePKCS8PrivateKey(der)
	if err != nil {
		return nil, fmt.Errorf("apple key: %w", err)
	}
	key, ok := parsed.(*ecdsa.PrivateKey)
	if !ok {
		return nil, errors.New("apple key: not an EC key")
	}
	return key, nil
}

// appleClientSecret is the ES256 JWT Apple takes as a client secret.
func appleClientSecret(key *ecdsa.PrivateKey, config AppleConfig, now time.Time) (string, error) {
	header, _ := json.Marshal(map[string]string{"alg": "ES256", "kid": config.KeyID})
	claims, _ := json.Marshal(map[string]any{
		"iss": config.TeamID,
		"iat": now.Unix(),
		"exp": now.Add(10 * time.Minute).Unix(),
		"aud": "https://appleid.apple.com",
		"sub": config.ServicesID,
	})
	signing := base64.RawURLEncoding.EncodeToString(header) + "." + base64.RawURLEncoding.EncodeToString(claims)
	sum := sha256.Sum256([]byte(signing))
	r, s, err := ecdsa.Sign(rand.Reader, key, sum[:])
	if err != nil {
		return "", err
	}
	signature := make([]byte, 64)
	fill(signature[:32], r)
	fill(signature[32:], s)
	return signing + "." + base64.RawURLEncoding.EncodeToString(signature), nil
}

func fill(out []byte, value *big.Int) {
	raw := value.Bytes()
	copy(out[len(out)-len(raw):], raw)
}

// appleUser is the "user" form field Apple posts on a person's first sign-in.
type appleUser struct {
	Name struct {
		FirstName string `json:"firstName"`
		LastName  string `json:"lastName"`
	} `json:"name"`
}

func appleName(raw string) string {
	var user appleUser
	if raw == "" || json.Unmarshal([]byte(raw), &user) != nil {
		return ""
	}
	return strings.TrimSpace(user.Name.FirstName + " " + user.Name.LastName)
}
