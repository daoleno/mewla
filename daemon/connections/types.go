// Package connections owns server-local integration accounts, capabilities and execution.
package connections

import (
	"encoding/json"
	"time"
)

const MaxResultBytes = 1 << 20

// MaxInputBytes bounds one tool call's arguments. Onlora's add_asset accepts
// up to 4 MB in a single base64 payload, which is about 5.3 MiB encoded plus
// JSON, so 8 MiB carries the largest declared tool payload with room to spare.
// The local control socket and the app WebSocket have no smaller frame limit,
// and the call is still bounded in memory.
const MaxInputBytes = 8 << 20

// MaxRequestBytes bounds a whole connections request, so the JSON envelope
// (arguments plus routing fields) fits when arguments reach MaxInputBytes.
const MaxRequestBytes = MaxInputBytes + (1 << 20)

const MaxTools = 200

// One tool's input schema, and all of an account's schemas together. Notion's
// notion-query-data-sources alone is 76 KiB.
const MaxToolSchemaBytes = 256 << 10
const MaxToolSchemasBytes = 2 << 20

type Integration struct {
	CLI               *CLIInfo `json:"cli,omitempty"`
	ID                string   `json:"id"`
	Name              string   `json:"name"`
	Available         bool     `json:"available"`
	SetupURL          string   `json:"setup_url"`
	Description       string   `json:"description"`
	UnavailableReason string   `json:"unavailable_reason,omitempty"`
}

type Tool struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"input_schema,omitempty"`
	Allowed     bool            `json:"allowed"`
	Group       string          `json:"group,omitempty"`
	// Updated: the service added or changed this tool and the new definition
	// waits for the person's confirmation. Projected, never stored.
	Updated bool `json:"updated,omitempty"`
	// Changed: the person allowed this tool, and the service has changed it
	// since, so it does not run. A tool that is only new is not Changed.
	// Projected, never stored.
	Changed bool `json:"changed,omitempty"`
	// HTTP routing is private; never accepted from an execution request.
	Method string `json:"-"`
	Path   string `json:"-"`
	Read   bool   `json:"-"` // reviewed built-in semantics, never inferred from remote annotations
}

type Event struct {
	At      time.Time `json:"at"`
	Tool    string    `json:"tool"`
	Status  string    `json:"status"`
	Message string    `json:"message,omitempty"`
}

type Account struct {
	Checking           bool       `json:"checking,omitempty"`
	Project            string     `json:"project,omitempty"`
	Active             bool       `json:"active,omitempty"`
	Profile            string     `json:"profile,omitempty"`
	ProfileKind        string     `json:"profile_kind,omitempty"`
	ProfileStatus      string     `json:"profile_status,omitempty"`
	ProfileSignInBy    *time.Time `json:"profile_sign_in_by,omitempty"`
	ProfileSignInLimit string     `json:"profile_sign_in_limit,omitempty"`
	// An IAM Identity Center profile: when Mewla signed it in, and how long the
	// organization's sign-ins last in seconds (0 when not known yet).
	ProfileSignedInAt    *time.Time `json:"profile_signed_in_at,omitempty"`
	ProfileSessionLength int64      `json:"profile_session_length_s,omitempty"`
	ID                   string     `json:"id"`
	Integration          string     `json:"integration"`
	Name                 string     `json:"name"`
	Identity             string     `json:"identity"`
	Endpoint             string     `json:"endpoint,omitempty"`
	TrustedNetworks      []string   `json:"trusted_networks,omitempty"`
	AuthMethod           string     `json:"auth_method,omitempty"`
	Scopes               []string   `json:"scopes,omitempty"`
	// DeclinedScopes: what the last sign-in asked for and the service left
	// out of its grant (Slack 11-27: files:write asked, not granted), so the
	// card says the service declined it instead of offering the same
	// Reconnect as if it had never been asked.
	DeclinedScopes []string `json:"declined_scopes,omitempty"`
	// Hyperliquid: an account is one network ("mainnet" or "testnet"). Address
	// is the account a trading key trades for, empty on the keyless reader.
	// Signer is the API wallet's public address when a trading key is saved.
	// None of these is secret.
	Network string `json:"network,omitempty"`
	// AWS: the account's default region. Not secret.
	Region string `json:"region,omitempty"`
	// AWS: who is connected, in words a person recognizes. Not secret.
	AWS                      *AWSDetails `json:"aws,omitempty"`
	Address                  string      `json:"address,omitempty"`
	Signer                   string      `json:"signer,omitempty"`
	Enabled                  bool        `json:"enabled"`
	CredentialRemovalPending bool        `json:"credential_removal_pending,omitempty"`
	Status                   string      `json:"status"`
	// StatusReason is the failure that put the account in "error" or
	// "authorization_required", in the call's own words. A success clears it.
	StatusReason string     `json:"status_reason,omitempty"`
	VerifiedAt   *time.Time `json:"verified_at,omitempty"`
	Tools        []Tool     `json:"tools"`
	History      []Event    `json:"history"`
	// Access is projected for clients and never stored.
	Access *Access `json:"access,omitempty"`
	// Updates names the tools the service added or changed that wait for
	// confirmation. Projected, never stored.
	Updates []string `json:"updates,omitempty"`
	// Unavailable is why a remote service cannot be reached right now, while
	// Mewla backs off and tries again by itself. Projected, never stored.
	Unavailable      string     `json:"unavailable,omitempty"`
	UnavailableSince *time.Time `json:"unavailable_since,omitempty"`
}

// Access summarizes what Brain may do with an account, so a client can show
// it without the tool list. A group is allowed, partial, off, or none when
// the account has no reviewed tools in it.
type Access struct {
	Read  string `json:"read"`
	Write string `json:"write"`
	// WriteConsent: allowing changes needs the service to ask the user again,
	// because the saved grant does not include the service's write scope.
	// GrantGap: the one line saying what the service's own consent page left
	// out (Google Workspace), with Grant beside it.
	GrantGap     string `json:"grant_gap,omitempty"`
	WriteConsent bool   `json:"write_consent,omitempty"`
	// ReadConsent: the sign-in predates reads Mewla now offers (Slack's files
	// and private conversations); Reconnect asks the person for them.
	ReadConsent bool `json:"read_consent,omitempty"`
	// WriteUpgrade: changes are granted, but the sign-in predates a change
	// Mewla now offers (Slack's files); Reconnect asks for it.
	WriteUpgrade bool `json:"write_upgrade,omitempty"`
	// ReadUpgrade: every read works, but the sign-in predates a scope Mewla
	// now asks for to improve them (Slack's users:read, which names people);
	// Reconnect asks for it, and until then results carry ids as before.
	ReadUpgrade bool `json:"read_upgrade,omitempty"`
	Allowed     int  `json:"allowed"`
	Tools       int  `json:"tools"`
}

type Input struct {
	Profile         string   `json:"profile,omitempty"`
	Integration     string   `json:"integration"`
	Name            string   `json:"name"`
	Endpoint        string   `json:"endpoint,omitempty"`
	TrustedNetworks []string `json:"trusted_networks,omitempty"`
	Credential      string   `json:"credential,omitempty"`
	// Hyperliquid adds an API wallet key as Credential. The key names its
	// account and network; Network only limits the search to one of them.
	Network string `json:"network,omitempty"`
	// AccountID names the account a sign-in renews: "Sign in again" on its card.
	AccountID   string             `json:"account_id,omitempty"`
	Spec        json.RawMessage    `json:"spec,omitempty"`
	OAuthClient *OAuthClientConfig `json:"oauth_client,omitempty"`
	Mobile      bool               `json:"mobile,omitempty"`
	AllowWrites bool               `json:"allow_writes,omitempty"`
	// DryRun: Tailscale connect goes as far as the button that creates the OAuth
	// client and reports what the console showed, without pressing it.
	DryRun bool `json:"dry_run,omitempty"`
	// WebOrigin is the web UI's own origin. connect_start returns its browser
	// there instead of to the native app, if the daemon serves the web UI on it.
	WebOrigin string `json:"web_origin,omitempty"`
	// AWS: the organization's access portal (IAM Identity Center) to add an
	// account from, and its Region when the URL does not name one. AWSLogin
	// signs in with aws login instead, for an account without Identity Center.
	SSOStartURL string `json:"sso_start_url,omitempty"`
	SSORegion   string `json:"sso_region,omitempty"`
	AWSLogin    bool   `json:"aws_login,omitempty"`
	callback    string // connect_start's return target; never decoded
}

type Request struct {
	CLIArgs        []string `json:"cli_args,omitempty"`
	Integration    string   `json:"integration,omitempty"`
	Profile        string   `json:"profile,omitempty"`
	Authorize      bool     `json:"authorize,omitempty"`
	ConfirmProfile string   `json:"confirm_profile,omitempty"`
	FlowID         string   `json:"flow_id,omitempty"`
	Callback       string   `json:"callback,omitempty"`
	Group          string   `json:"group,omitempty"`
	Action         string   `json:"action"`
	ID             string   `json:"id,omitempty"`
	Input          *Input   `json:"input,omitempty"`
	Query          string   `json:"query,omitempty"`
	Tool           string   `json:"tool,omitempty"`
	// Tools sets one policy for several tools at once (the policy action).
	Tools     []string        `json:"tools,omitempty"`
	Arguments json.RawMessage `json:"arguments,omitempty"`
	Allowed   bool            `json:"allowed,omitempty"`
	// URI names one resource for read_resource; Cursor continues a listing.
	URI    string `json:"uri,omitempty"`
	Cursor string `json:"cursor,omitempty"`
	// Seconds is an AWS Identity Center sign-in's length (cloud_session_length).
	Seconds int64 `json:"seconds,omitempty"`
	// Own marks a call Mewla makes itself for something the person switched on
	// (Comics). That switch is their yes, to Mewla and to nobody else: no grant
	// to agents is asked for or made. Only code in the daemon can set it (it is
	// never read from the wire), and only a tool Mewla has reviewed, on the
	// service's own endpoint, runs this way.
	Own bool `json:"-"`
	// Brain marks a call of Brain's own, which can offer the person a kind of phone data that is off. Only the daemon sets it.
	Brain bool `json:"-"`
}

type Match struct {
	ConnectionID string `json:"connection_id"`
	Account      string `json:"account"`
	Name         string `json:"name"`
	Description  string `json:"description"`
	Allowed      bool   `json:"allowed"`
}

type Response struct {
	CLIOutput        *cloudOutput    `json:"cli_output,omitempty"`
	Flow             *ConnectFlow    `json:"flow,omitempty"`
	Catalog          []Integration   `json:"catalog,omitempty"`
	Accounts         []Account       `json:"accounts,omitempty"`
	Account          *Account        `json:"account,omitempty"`
	Matches          []Match         `json:"matches,omitempty"`
	Tool             *Tool           `json:"tool,omitempty"`
	Result           json.RawMessage `json:"result,omitempty"`
	AuthorizationURL string          `json:"authorization_url,omitempty"`
	OAuthConfigured  []string        `json:"oauth_configured"`
}
