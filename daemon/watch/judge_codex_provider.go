package watch

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
)

// A judgment run of codex ignores the person's config.toml
// (--ignore-user-config), so their hooks, MCP servers and instructions stay
// out. The provider is the one part of that config it must keep: without it
// codex falls back to its built-in OpenAI endpoint, and a person who reaches
// models through a gateway or another provider (Mewla's own gateway is one)
// would have their Work text sent to api.openai.com. So the provider the
// config names, its table and its model are read here and passed back on the
// command line; a config that names no provider codex can use stops the run.

// codexProvider is what a judgment's codex run is told about the provider.
type codexProvider struct {
	// Args are the -c overrides that name the provider (and its table).
	Args []string
	// Env carries the table's literal http_headers, which Args name through
	// env_http_headers: a header value (Mewla's gateway token, a gateway's
	// key) must not sit on a command line any user of the machine can read.
	Env []string
	// Model is the config's model, used when routing.md names none.
	Model string
	// Name is the provider the config names ("openai" when it names none).
	Name string
}

// codexQuiet keeps a judgment run from reaching any host besides its
// provider: no analytics or metrics export (ab.chatgpt.com), no update check,
// no plugin sync (github.com).
var codexQuiet = []string{
	"-c", "analytics.enabled=false",
	"-c", `otel.metrics_exporter="none"`,
	"-c", "check_for_update_on_startup=false",
	"-c", "features.plugins=false",
}

// codexBuiltinProviders are the providers codex knows without a table.
var codexBuiltinProviders = map[string]bool{"openai": true, "ollama": true, "lmstudio": true, "oss": true}

// codexHome is CODEX_HOME, else ~/.codex.
func codexHome() (string, error) {
	if home := strings.TrimSpace(os.Getenv("CODEX_HOME")); home != "" {
		return home, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("no CODEX_HOME and no home directory: %w", err)
	}
	return filepath.Join(home, ".codex"), nil
}

// resolveCodexProvider reads the provider the person's Codex config names.
// It fails, so codex is not run, when the config cannot be read, names a
// provider with no table, or leaves codex on OpenAI with no sign-in (codex
// would still send the prompt there and be refused).
func resolveCodexProvider() (codexProvider, error) {
	return codexProviderAt("")
}

func codexProviderAt(home string) (codexProvider, error) {
	var err error
	if home == "" {
		home, err = codexHome()
	}
	if err != nil {
		return codexProvider{}, err
	}
	path := filepath.Join(home, "config.toml")
	config := map[string]any{}
	if _, err := toml.DecodeFile(path, &config); err != nil && !errors.Is(err, os.ErrNotExist) {
		return codexProvider{}, fmt.Errorf("Codex config %s cannot be read, so its provider is unknown: %w", path, err)
	}
	name, _ := config["model_provider"].(string)
	model, _ := config["model"].(string)
	baseURL, _ := config["openai_base_url"].(string)
	if profileName, _ := config["profile"].(string); profileName != "" {
		profiles, _ := config["profiles"].(map[string]any)
		profile, ok := profiles[profileName].(map[string]any)
		if !ok {
			return codexProvider{}, fmt.Errorf("Codex config %s selects profile %q, which it does not define", path, profileName)
		}
		if value, _ := profile["model_provider"].(string); value != "" {
			name = value
		}
		if value, _ := profile["model"].(string); value != "" {
			model = value
		}
		if value, _ := profile["openai_base_url"].(string); value != "" {
			baseURL = value
		}
	}
	name = strings.TrimSpace(name)
	if name == "" {
		name = "openai"
	}
	provider := codexProvider{Name: name, Model: strings.TrimSpace(model)}
	tables, _ := config["model_providers"].(map[string]any)
	if table, ok := tables[name].(map[string]any); ok {
		table, env := headersThroughEnv(table)
		provider.Env = env
		value, err := tomlInline(table)
		if err != nil {
			return codexProvider{}, fmt.Errorf("Codex provider %q in %s: %w", name, path, err)
		}
		provider.Args = []string{"-c", "model_provider=" + tomlString(name), "-c", "model_providers={" + tomlString(name) + "=" + value + "}"}
		return provider, nil
	}
	if !codexBuiltinProviders[name] {
		return codexProvider{}, fmt.Errorf("Codex config %s names model_provider %q but has no [model_providers.%s] table", path, name, name)
	}
	provider.Args = []string{"-c", "model_provider=" + tomlString(name)}
	if name != "openai" {
		return provider, nil
	}
	// openai_base_url moves OpenAI's endpoint to a gateway; the ignored config
	// would drop it, so it is passed on.
	if baseURL = strings.TrimSpace(baseURL); baseURL != "" {
		provider.Args = append(provider.Args, "-c", "openai_base_url="+tomlString(baseURL))
		return provider, nil
	}
	// OPENAI_BASE_URL says the person meant another endpoint, but codex no
	// longer reads it and would go to OpenAI; which endpoint is meant is
	// theirs to say in the config.
	if env := strings.TrimSpace(os.Getenv("OPENAI_BASE_URL")); env != "" {
		return codexProvider{}, fmt.Errorf("OPENAI_BASE_URL is %s, but codex does not read it and would send to OpenAI; name the endpoint in %s (openai_base_url or model_provider)", env, path)
	}
	if !codexSignedIn(home, config) {
		return codexProvider{}, fmt.Errorf("Codex uses OpenAI (no model_provider in %s) and is not signed in: no auth.json and no OPENAI_API_KEY", path)
	}
	return provider, nil
}

// codexSignedIn says whether codex has OpenAI credentials: an API key in the
// environment, auth.json, or a keyring store this cannot look into.
func codexSignedIn(home string, config map[string]any) bool {
	for _, key := range []string{"OPENAI_API_KEY", "CODEX_API_KEY"} {
		if strings.TrimSpace(os.Getenv(key)) != "" {
			return true
		}
	}
	if store, _ := config["cli_auth_credentials_store"].(string); store == "keyring" || store == "auto" {
		return true
	}
	info, err := os.Stat(filepath.Join(home, "auth.json"))
	return err == nil && info.Size() > 0
}

// tomlInline writes a decoded TOML value as one inline TOML value, the form
// codex's -c takes.
func tomlInline(value any) (string, error) {
	switch v := value.(type) {
	case string:
		return tomlString(v), nil
	case bool:
		return strconv.FormatBool(v), nil
	case int64:
		return strconv.FormatInt(v, 10), nil
	case float64:
		return strconv.FormatFloat(v, 'g', -1, 64), nil
	case time.Time:
		return v.Format(time.RFC3339Nano), nil
	case []any:
		parts := make([]string, 0, len(v))
		for _, item := range v {
			part, err := tomlInline(item)
			if err != nil {
				return "", err
			}
			parts = append(parts, part)
		}
		return "[" + strings.Join(parts, ",") + "]", nil
	case []map[string]any:
		parts := make([]string, 0, len(v))
		for _, item := range v {
			part, err := tomlInline(item)
			if err != nil {
				return "", err
			}
			parts = append(parts, part)
		}
		return "[" + strings.Join(parts, ",") + "]", nil
	case map[string]any:
		keys := make([]string, 0, len(v))
		for key := range v {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		parts := make([]string, 0, len(keys))
		for _, key := range keys {
			part, err := tomlInline(v[key])
			if err != nil {
				return "", err
			}
			parts = append(parts, tomlString(key)+"="+part)
		}
		return "{" + strings.Join(parts, ",") + "}", nil
	}
	return "", fmt.Errorf("unsupported value %T", value)
}

// tomlString is a TOML basic string.
func tomlString(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch {
		case r == '"':
			b.WriteString(`\"`)
		case r == '\\':
			b.WriteString(`\\`)
		case r == '\n':
			b.WriteString(`\n`)
		case r == '\t':
			b.WriteString(`\t`)
		case r == '\r':
			b.WriteString(`\r`)
		case r < 0x20 || r == 0x7f:
			fmt.Fprintf(&b, `\u%04X`, r)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}

// headersThroughEnv moves a provider table's literal http_headers to
// env_http_headers (header name to environment variable), returning the
// variables to set. The table itself is not changed.
func headersThroughEnv(table map[string]any) (map[string]any, []string) {
	headers, _ := table["http_headers"].(map[string]any)
	if len(headers) == 0 {
		return table, nil
	}
	out := make(map[string]any, len(table))
	for key, value := range table {
		out[key] = value
	}
	delete(out, "http_headers")
	fromEnv := map[string]any{}
	if existing, ok := table["env_http_headers"].(map[string]any); ok {
		for name, variable := range existing {
			fromEnv[name] = variable
		}
	}
	names := make([]string, 0, len(headers))
	for name := range headers {
		names = append(names, name)
	}
	sort.Strings(names)
	var env []string
	for i, name := range names {
		value, ok := headers[name].(string)
		if !ok {
			continue
		}
		variable := "MEWLA_JUDGE_CODEX_HEADER_" + strconv.Itoa(i)
		fromEnv[name] = variable
		env = append(env, variable+"="+value)
	}
	out["env_http_headers"] = fromEnv
	return out, env
}
