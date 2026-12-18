package modelprofiles

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/daoleno/mewla/daemon/applog"
)

// ClaudeTakeover projects the machine-level gateway into Claude Code's user
// settings (the env block of ~/.claude/settings.json, CLAUDE_CONFIG_DIR-aware).
// Claude Code reads that env at start-up, so a Claude process launched outside
// Mewla (a plain shell, an IDE) reaches the selected Claude Provider through the
// gateway. Mewla-managed launches pass their own --settings route and are
// unaffected. Only the projected env keys are touched; the user's prior values
// are kept in daemon state and put back on release.
type ClaudeTakeover struct {
	mu           sync.Mutex
	settingsPath string
	stateDir     string
	statePath    string
	// token is the machine gateway's token, sent by Claude Code in
	// ANTHROPIC_CUSTOM_HEADERS (nil: none is written).
	token func() string
}

// UseGatewayToken names where the gateway token comes from.
func (t *ClaudeTakeover) UseGatewayToken(token func() string) {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.token = token
}

func (t *ClaudeTakeover) gatewayHeaderLine() string {
	if t == nil || t.token == nil {
		return ""
	}
	if token := strings.TrimSpace(t.token()); token != "" {
		return GatewayTokenHeaderLine(token)
	}
	return ""
}

type claudeTakeoverState struct {
	Enabled      bool   `json:"enabled"`
	SettingsPath string `json:"settings_path"`
	BaseURL      string `json:"base_url"`
	// Written holds the exact JSON value Mewla wrote per env key, so release
	// never clobbers a value the user changed afterwards.
	Written map[string]json.RawMessage `json:"written,omitempty"`
	// Prior holds the user's own value per env key Mewla overwrote; a key absent
	// here was absent before the takeover.
	Prior map[string]json.RawMessage `json:"prior,omitempty"`
	// BackupPath is the exact pre-takeover copy of the settings file.
	BackupPath string `json:"backup_path,omitempty"`
}

const claudeTakeoverStateFile = "claude-takeover.json"

// NewClaudeTakeover constructs the settings takeover. stateDir is the
// daemon-owned gateway state dir.
func NewClaudeTakeover(settingsPath, stateDir string) *ClaudeTakeover {
	return &ClaudeTakeover{
		settingsPath: strings.TrimSpace(settingsPath),
		stateDir:     strings.TrimSpace(stateDir),
		statePath:    filepath.Join(strings.TrimSpace(stateDir), claudeTakeoverStateFile),
	}
}

// DefaultClaudeSettingsPath resolves Claude Code's user settings file,
// honoring CLAUDE_CONFIG_DIR.
func DefaultClaudeSettingsPath() string {
	if dir := strings.TrimSpace(os.Getenv("CLAUDE_CONFIG_DIR")); dir != "" {
		return filepath.Join(dir, "settings.json")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".claude", "settings.json")
}

// Enabled reports whether the projection is currently owned by Mewla.
func (t *ClaudeTakeover) Enabled() bool {
	if t == nil {
		return false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	state, err := t.loadState()
	return err == nil && state.Enabled
}

// SettingsPath is the Claude Code settings file the takeover projects into.
func (t *ClaudeTakeover) SettingsPath() string {
	if t == nil {
		return ""
	}
	return t.settingsPath
}

// Project points Claude Code at baseURL (the gateway root, no /v1). withToken
// also writes the loopback placeholder token so the CLI never asks for a login;
// the gateway injects the Provider's real credential. Idempotent. A key Mewla
// wrote that someone else changed since (another tool such as Magpie pointing
// Claude Code at its own gateway, or the person) is theirs: it is left as it
// is unless explicit, the person choosing a Claude Provider in Mewla now.
func (t *ClaudeTakeover) Project(baseURL string, withToken bool, explicit bool) error {
	if t == nil || t.settingsPath == "" {
		return fmt.Errorf("%w: claude settings path is required", ErrInvalid)
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	state, err := t.loadState()
	if err != nil {
		return err
	}
	path := resolveSettingsPath(t.settingsPath)
	fields, mode, err := readClaudeSettings(path)
	if err != nil {
		return err
	}
	env, err := settingsEnv(fields)
	if err != nil {
		return err
	}
	want := map[string]string{EnvAnthropicBaseURL: strings.TrimRight(strings.TrimSpace(baseURL), "/")}
	if withToken {
		want[EnvAnthropicAuthToken] = LoopbackAuthPlaceholder
	}
	// The gateway token goes with every connection, native login included:
	// that request reaches the gateway too, with the CLI's own Authorization.
	headerLine := t.gatewayHeaderLine()
	if headerLine != "" {
		want[EnvAnthropicCustomHeaders] = headerLine
	}
	if !state.Enabled {
		backup, err := t.backupSettings(path)
		if err != nil {
			return err
		}
		state = claudeTakeoverState{Prior: map[string]json.RawMessage{}, BackupPath: backup}
	}
	if state.Written == nil {
		state.Written = map[string]json.RawMessage{}
	}
	if state.Prior == nil {
		state.Prior = map[string]json.RawMessage{}
	}
	if state.Enabled && !explicit {
		if current, has := fieldValue(env, EnvAnthropicBaseURL); has {
			if written, owned := state.Written[EnvAnthropicBaseURL]; owned && !bytes.Equal(compactJSON(current), compactJSON(written)) {
				// Someone else points Claude Code elsewhere now; Mewla is back
				// in front once they give it back (or the person picks again).
				return nil
			}
		}
	}
	for _, key := range claudeTakeoverKeys {
		current, has := fieldValue(env, key)
		written, owned := state.Written[key]
		value, wanted := want[key]
		if wanted {
			if has && (!owned || !bytes.Equal(compactJSON(current), compactJSON(written))) {
				state.Prior[key] = current
			} else if !has && !owned {
				delete(state.Prior, key)
			}
			if key == EnvAnthropicCustomHeaders {
				// The person's own headers stay, Mewla's line is added.
				if prior, ok := state.Prior[key]; ok {
					if own, isString := withoutGatewayHeader(prior); isString && own == "" {
						delete(state.Prior, key)
					} else if isString {
						state.Prior[key] = encodeJSONString(own)
						value = own + "\n" + value
					}
				}
			}
			raw := encodeJSONString(value)
			env = setField(env, key, raw)
			state.Written[key] = raw
			continue
		}
		if owned {
			env = restoreField(env, key, state)
			delete(state.Written, key)
			delete(state.Prior, key)
		}
	}
	if headerLine != "" {
		// The settings now hold a secret: only their owner may read them.
		mode &= 0o600
	}
	if err := writeClaudeSettings(path, setField(fields, "env", encodeFields(env)), mode); err != nil {
		return err
	}
	if headerLine != "" {
		if err := tightenFileMode(path); err != nil {
			return err
		}
	}
	state.Enabled = true
	state.SettingsPath = t.settingsPath
	state.BaseURL = want[EnvAnthropicBaseURL]
	return t.persistState(state)
}

// Release puts back the user's prior values for every key Mewla still owns. A
// key the user changed after the takeover is left as the user set it.
func (t *ClaudeTakeover) Release() error {
	if t == nil || t.settingsPath == "" {
		return nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	state, err := t.loadState()
	if err != nil || !state.Enabled {
		return err
	}
	path := resolveSettingsPath(t.settingsPath)
	fields, mode, err := readClaudeSettings(path)
	if err != nil {
		return err
	}
	env, err := settingsEnv(fields)
	if err != nil {
		return err
	}
	for key := range state.Written {
		env = restoreField(env, key, state)
	}
	// Mewla's token line never outlives the takeover, even in a value the
	// person changed since (it would go wherever Claude Code points next).
	env = dropGatewayHeader(env, state.Prior)
	if len(env) == 0 {
		fields = deleteField(fields, "env")
	} else {
		fields = setField(fields, "env", encodeFields(env))
	}
	if err := writeClaudeSettings(path, fields, mode); err != nil {
		return err
	}
	// The gateway address and the user's own values stay known after release,
	// for Heal.
	return t.persistState(claudeTakeoverState{SettingsPath: t.settingsPath, BaseURL: state.BaseURL, Prior: state.Prior, BackupPath: state.BackupPath})
}

// Heal gives Claude Code its own values back when, with the takeover off, its
// settings point at Mewla's gateway again: another tool (Magpie) restoring the
// address it saw while it was connected. A value naming anything else is never
// touched. With the takeover on, it puts Mewla's gateway token line back
// should it go missing or go stale.
func (t *ClaudeTakeover) Heal() {
	if t == nil || t.settingsPath == "" {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	state, err := t.loadState()
	if err != nil || strings.TrimSpace(state.BaseURL) == "" {
		return
	}
	if state.Enabled {
		t.healTokenLine(state)
		return
	}
	path := resolveSettingsPath(t.settingsPath)
	fields, mode, err := readClaudeSettings(path)
	if err != nil {
		return
	}
	env, err := settingsEnv(fields)
	if err != nil {
		return
	}
	ours := encodeJSONString(state.BaseURL)
	current, has := fieldValue(env, EnvAnthropicBaseURL)
	if !has || !bytes.Equal(compactJSON(current), compactJSON(ours)) {
		return
	}
	stale := claudeTakeoverState{
		Written: map[string]json.RawMessage{EnvAnthropicBaseURL: ours, EnvAnthropicAuthToken: encodeJSONString(LoopbackAuthPlaceholder)},
		Prior:   state.Prior,
	}
	for _, key := range []string{EnvAnthropicBaseURL, EnvAnthropicAuthToken} {
		env = restoreField(env, key, stale)
	}
	env = dropGatewayHeader(env, state.Prior)
	if len(env) == 0 {
		fields = deleteField(fields, "env")
	} else {
		fields = setField(fields, "env", encodeFields(env))
	}
	if err := writeClaudeSettings(path, fields, mode); err != nil {
		logger.Warn("claude settings point at Mewla's gateway while it is off; could not give them back", applog.Err(err))
		return
	}
	logger.Info("claude settings pointed at Mewla's gateway while it is off (another tool put it back); gave its own values back")
}

// backupSettings keeps the exact pre-takeover bytes (0600, daemon state dir).
// A missing settings file has nothing to back up.
func (t *ClaudeTakeover) backupSettings(path string) (string, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return "", nil
		}
		return "", fmt.Errorf("%w: read claude settings: %v", ErrInvalid, err)
	}
	backup := filepath.Join(t.stateDir, "backups", "claude-settings-"+time.Now().UTC().Format("20060102T150405.000000000Z")+".json")
	if err := writeAtomicFile(backup, raw, 0o600); err != nil {
		return "", err
	}
	return backup, nil
}

// resolveSettingsPath follows a dotfiles symlink so the atomic rewrite
// replaces the target file, never the link itself.
func resolveSettingsPath(path string) string {
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return resolved
	}
	return path
}

// restoreField puts back the prior value of key when the current value is
// still exactly what Mewla wrote.
func restoreField(env []jsonField, key string, state claudeTakeoverState) []jsonField {
	current, has := fieldValue(env, key)
	if !has || !bytes.Equal(compactJSON(current), compactJSON(state.Written[key])) {
		return env
	}
	if prior, ok := state.Prior[key]; ok {
		return setField(env, key, prior)
	}
	return deleteField(env, key)
}

func (t *ClaudeTakeover) loadState() (claudeTakeoverState, error) {
	if t == nil {
		return claudeTakeoverState{}, nil
	}
	raw, err := os.ReadFile(t.statePath)
	if err != nil {
		if os.IsNotExist(err) {
			return claudeTakeoverState{}, nil
		}
		return claudeTakeoverState{}, err
	}
	var state claudeTakeoverState
	if err := json.Unmarshal(raw, &state); err != nil {
		return claudeTakeoverState{}, fmt.Errorf("%w: claude takeover state: %v", ErrRouteSnapshotInvalid, err)
	}
	return state, nil
}

func (t *ClaudeTakeover) persistState(state claudeTakeoverState) error {
	raw, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	// Prior values may hold the user's own token: daemon-private file.
	return writeAtomicFile(t.statePath, raw, 0o600)
}

func readClaudeSettings(path string) ([]jsonField, os.FileMode, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, 0o600, nil
		}
		return nil, 0, fmt.Errorf("%w: read claude settings: %v", ErrInvalid, err)
	}
	mode := os.FileMode(0o600)
	if info, statErr := os.Stat(path); statErr == nil {
		mode = info.Mode().Perm()
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil, mode, nil
	}
	fields, err := decodeFields(raw)
	if err != nil {
		// Malformed user settings fail safe: never rewrite what we cannot parse.
		return nil, 0, fmt.Errorf("%w: claude settings is not a JSON object: %v", ErrInvalid, err)
	}
	return fields, mode, nil
}

func writeClaudeSettings(path string, fields []jsonField, mode os.FileMode) error {
	var out bytes.Buffer
	if err := json.Indent(&out, encodeFields(fields), "", "  "); err != nil {
		return err
	}
	out.WriteByte('\n')
	if current, err := os.ReadFile(path); err == nil && bytes.Equal(current, out.Bytes()) {
		return nil
	}
	return writeAtomicFile(path, out.Bytes(), mode)
}

func settingsEnv(fields []jsonField) ([]jsonField, error) {
	raw, ok := fieldValue(fields, "env")
	if !ok || string(bytes.TrimSpace(raw)) == "null" {
		return nil, nil
	}
	env, err := decodeFields(raw)
	if err != nil {
		return nil, fmt.Errorf("%w: claude settings env is not an object: %v", ErrInvalid, err)
	}
	return env, nil
}

// jsonField keeps object members in their original order so a settings
// rewrite only moves the keys it changes.
type jsonField struct {
	Key   string
	Value json.RawMessage
}

func decodeFields(raw []byte) ([]jsonField, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	if delim, ok := tok.(json.Delim); !ok || delim != '{' {
		return nil, errors.New("expected an object")
	}
	var fields []jsonField
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return nil, err
		}
		key, ok := tok.(string)
		if !ok {
			return nil, errors.New("expected an object key")
		}
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			return nil, err
		}
		fields = append(fields, jsonField{Key: key, Value: value})
	}
	if _, err := dec.Token(); err != nil {
		return nil, err
	}
	if _, err := dec.Token(); err == nil {
		return nil, errors.New("trailing data after object")
	}
	return fields, nil
}

func encodeFields(fields []jsonField) json.RawMessage {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, field := range fields {
		if i > 0 {
			b.WriteByte(',')
		}
		b.Write(encodeJSONString(field.Key))
		b.WriteByte(':')
		b.Write(field.Value)
	}
	b.WriteByte('}')
	return b.Bytes()
}

func fieldValue(fields []jsonField, key string) (json.RawMessage, bool) {
	for _, field := range fields {
		if field.Key == key {
			return field.Value, true
		}
	}
	return nil, false
}

func setField(fields []jsonField, key string, value json.RawMessage) []jsonField {
	for i := range fields {
		if fields[i].Key == key {
			fields[i].Value = value
			return fields
		}
	}
	return append(fields, jsonField{Key: key, Value: value})
}

func deleteField(fields []jsonField, key string) []jsonField {
	out := fields[:0]
	for _, field := range fields {
		if field.Key != key {
			out = append(out, field)
		}
	}
	return out
}

func encodeJSONString(s string) json.RawMessage {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(s)
	return bytes.TrimRight(b.Bytes(), "\n")
}

func compactJSON(raw json.RawMessage) []byte {
	var b bytes.Buffer
	if err := json.Compact(&b, raw); err != nil {
		return raw
	}
	return b.Bytes()
}

// claudeTakeoverKeys are the settings env keys the takeover writes.
var claudeTakeoverKeys = []string{EnvAnthropicBaseURL, EnvAnthropicAuthToken, EnvAnthropicCustomHeaders}

// withoutGatewayHeader is a JSON string value of ANTHROPIC_CUSTOM_HEADERS
// without Mewla's token line (and blank lines). isString is false for a value
// that is not a JSON string, which Claude Code does not read as headers.
func withoutGatewayHeader(raw json.RawMessage) (rest string, isString bool) {
	var value string
	if err := json.Unmarshal(raw, &value); err != nil {
		return "", false
	}
	var kept []string
	for _, line := range strings.Split(value, "\n") {
		name, _, _ := strings.Cut(line, ":")
		if strings.TrimSpace(line) == "" || strings.EqualFold(strings.TrimSpace(name), GatewayTokenHeader) {
			continue
		}
		kept = append(kept, strings.TrimRight(line, "\r"))
	}
	return strings.Join(kept, "\n"), true
}

// dropGatewayHeader takes Mewla's token line out of ANTHROPIC_CUSTOM_HEADERS:
// the rest stays; a value that held only Mewla's line goes back to the
// person's prior value, or away.
func dropGatewayHeader(env []jsonField, prior map[string]json.RawMessage) []jsonField {
	current, has := fieldValue(env, EnvAnthropicCustomHeaders)
	if !has {
		return env
	}
	rest, isString := withoutGatewayHeader(current)
	if !isString {
		return env
	}
	if rest != "" {
		if !bytes.Equal(compactJSON(current), compactJSON(encodeJSONString(rest))) {
			env = setField(env, EnvAnthropicCustomHeaders, encodeJSONString(rest))
		}
		return env
	}
	if value, ok := prior[EnvAnthropicCustomHeaders]; ok {
		return setField(env, EnvAnthropicCustomHeaders, value)
	}
	return deleteField(env, EnvAnthropicCustomHeaders)
}

// tightenFileMode makes path readable by its owner only.
func tightenFileMode(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("%w: claude settings: %v", ErrInvalid, err)
	}
	if info.Mode().Perm()&0o077 == 0 {
		return nil
	}
	if err := os.Chmod(path, info.Mode().Perm()&0o700); err != nil {
		return fmt.Errorf("%w: claude settings: make it private: %v", ErrInvalid, err)
	}
	return nil
}

// healTokenLine re-adds Mewla's token line to ANTHROPIC_CUSTOM_HEADERS while
// ANTHROPIC_BASE_URL is still the one Mewla wrote (an edit, a dotfiles tool or
// another switcher may have dropped it); the person's own lines stay. Nothing
// else is written: a base URL the person removed or changed stays theirs.
func (t *ClaudeTakeover) healTokenLine(state claudeTakeoverState) {
	headerLine := t.gatewayHeaderLine()
	if headerLine == "" {
		return
	}
	path := resolveSettingsPath(t.settingsPath)
	fields, mode, err := readClaudeSettings(path)
	if err != nil {
		return
	}
	env, err := settingsEnv(fields)
	if err != nil {
		return
	}
	base, has := fieldValue(env, EnvAnthropicBaseURL)
	written, owned := state.Written[EnvAnthropicBaseURL]
	if !has || !owned || !bytes.Equal(compactJSON(base), compactJSON(written)) {
		return
	}
	own := ""
	if current, ok := fieldValue(env, EnvAnthropicCustomHeaders); ok {
		rest, isString := withoutGatewayHeader(current)
		if !isString {
			return
		}
		own = rest
	}
	want := headerLine
	if own != "" {
		want = own + "\n" + headerLine
	}
	raw := encodeJSONString(want)
	if current, ok := fieldValue(env, EnvAnthropicCustomHeaders); ok && bytes.Equal(compactJSON(current), compactJSON(raw)) {
		return
	}
	if state.Prior == nil {
		state.Prior = map[string]json.RawMessage{}
	}
	if state.Written == nil {
		state.Written = map[string]json.RawMessage{}
	}
	if own != "" {
		state.Prior[EnvAnthropicCustomHeaders] = encodeJSONString(own)
	} else {
		delete(state.Prior, EnvAnthropicCustomHeaders)
	}
	state.Written[EnvAnthropicCustomHeaders] = raw
	if err := writeClaudeSettings(path, setField(fields, "env", encodeFields(setField(env, EnvAnthropicCustomHeaders, raw))), mode&0o600); err != nil {
		logger.Warn("claude settings: could not put the gateway token back", applog.Err(err))
		return
	}
	if err := tightenFileMode(path); err != nil {
		logger.Warn("claude settings: could not make them private", applog.Err(err))
	}
	if err := t.persistState(state); err != nil {
		logger.Warn("claude takeover state could not be saved", applog.Err(err))
		return
	}
	logger.Info("claude settings had lost Mewla's gateway token line; put it back")
}
