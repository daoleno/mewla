package work

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeSecrets are invented credentials in the shapes people paste into a
// shell: built at run time so no token-shaped literal sits in the source.
type fakeSecrets struct {
	github, openai, stripe, slack, aws, jwt, bearer, envKey, awsSecret, dbPassword, jsonToken, urlPassword, pemBody, cliPassword, apiKeyHeader string
}

func newFakeSecrets() fakeSecrets {
	return fakeSecrets{
		github:       "gh" + "p_" + strings.Repeat("Zq7", 12),
		openai:       "sk" + "-proj-" + strings.Repeat("Qx4w", 8),
		stripe:       "sk" + "_live_" + strings.Repeat("Lm2", 9),
		slack:        "xo" + "xb-" + strings.Repeat("71", 6) + "-" + strings.Repeat("Kp", 8),
		aws:          "AK" + "IA" + strings.Repeat("Q7ZR", 4),
		jwt:          "ey" + "JhbGciOiJIUzI1NiJ9." + "ey" + "JzdWIiOiJmYWtlLXVzZXIifQ." + strings.Repeat("Sg5", 10),
		bearer:       strings.Repeat("bEa9", 6),
		envKey:       "plain" + strings.Repeat("Vk3", 6),
		awsSecret:    "wJal" + strings.Repeat("rXUt8", 6),
		dbPassword:   "Tr0ub4dor" + strings.Repeat("&3", 3),
		jsonToken:    "tok" + strings.Repeat("Hj6", 7),
		urlPassword:  "pa55" + strings.Repeat("Wd", 5),
		pemBody:      "MIIEv" + strings.Repeat("Qw8Ab", 10),
		cliPassword:  "cl1" + strings.Repeat("Pw9", 5),
		apiKeyHeader: "hdr" + strings.Repeat("Ak2", 7),
	}
}

func (s fakeSecrets) all() map[string]string {
	return map[string]string{
		"github": s.github, "openai": s.openai, "stripe": s.stripe, "slack": s.slack, "aws": s.aws,
		"jwt": s.jwt, "bearer": s.bearer, "envKey": s.envKey, "awsSecret": s.awsSecret,
		"dbPassword": s.dbPassword, "jsonToken": s.jsonToken, "urlPassword": s.urlPassword,
		"pemBody": s.pemBody, "cliPassword": s.cliPassword, "apiKeyHeader": s.apiKeyHeader,
	}
}

// writeSecretRollout writes an invented Codex turn that puts each secret in
// each place a Codex row shows: a direct exec_command's command line and
// output, a helper cell's recorded command and output, an MCP call's
// arguments and result, a cell's script error, and a wait's output.
func writeSecretRollout(t *testing.T, s fakeSecrets) string {
	t.Helper()
	const turn = "019c0000-0000-7000-8000-00000000s001"
	ms := int64(1772442000000)
	at := func(offset int) string {
		return "2026-03-02T09:00:" + twoDigits(offset/1000) + "." + threeDigits(offset%1000) + "Z"
	}
	var lines []string
	add := func(offset int, kind string, payload map[string]any) {
		raw, err := json.Marshal(map[string]any{"timestamp": at(offset), "type": kind, "payload": payload})
		if err != nil {
			t.Fatal(err)
		}
		lines = append(lines, string(raw))
	}
	envDump := "OPENAI_API_KEY=" + s.envKey + "\nAWS_SECRET_ACCESS_KEY=" + s.awsSecret + "\nDB_PASSWORD=" + s.dbPassword +
		"\nGITHUB_TOKEN=" + s.github + "\nSTRIPE=" + s.stripe + "\nSLACK=" + s.slack + "\nAWS_ACCESS_KEY_ID=" + s.aws + "\n"
	pem := "-----BEGIN OPENSSH PRIVATE KEY-----\n" + s.pemBody + "\n" + s.pemBody + "\n-----END OPENSSH PRIVATE KEY-----\n"
	item := func(id, command, output string, exit int) map[string]any {
		return map[string]any{
			"type": "item_completed", "turn_id": turn,
			"item": map[string]any{
				"type": "CommandExecution", "id": id, "process_id": "8" + id[len(id)-3:],
				"command": []string{"/bin/zsh", "-lc", command}, "cwd": "file:///home/me/work/shop-web",
				"status": "completed", "aggregated_output": output, "exit_code": exit,
				"duration": map[string]any{"secs": 0, "nanos": 40000000},
			},
			"started_at_ms": ms, "completed_at_ms": ms + 40,
		}
	}
	cellOutput := func(call, header, body string) map[string]any {
		return map[string]any{"type": "custom_tool_call_output", "call_id": call, "output": []map[string]any{
			{"type": "input_text", "text": header + "\nWall time 0.1 seconds\nOutput:\n"},
			{"type": "input_text", "text": body},
		}}
	}

	add(0, "session_meta", map[string]any{"id": "019c0000-0000-7000-8000-0000000secrt", "cwd": "/home/me/work/shop-web"})
	add(10, "event_msg", map[string]any{"type": "task_started", "turn_id": turn})
	add(20, "event_msg", map[string]any{"type": "user_message", "message": "Check the deploy settings."})

	// A direct exec_command: the command line carries a header and a URL
	// password, the output an environment dump and a private key.
	direct := "curl -H \"Authorization: Bearer " + s.bearer + "\" -H \"X-Api-Key: " + s.apiKeyHeader +
		"\" https://deploy:" + s.urlPassword + "@deploy.example.test/v1/status"
	args, _ := json.Marshal(map[string]any{"cmd": direct})
	add(100, "response_item", map[string]any{"type": "function_call", "call_id": "call_secret_001", "name": "exec_command", "arguments": string(args)})
	add(140, "event_msg", item("call_secret_001", direct, envDump+pem, 0))
	add(150, "response_item", map[string]any{"type": "function_call_output", "call_id": "call_secret_001",
		"output": "Chunk ID: s1\nWall time: 0.0100 seconds\nProcess exited with code 0\nOriginal token count: 5\nOutput:\n" + envDump + pem})

	// A helper cell: the recorded command sets keys inline, its output holds
	// a JWT and a JSON token.
	helper := "OPENAI_API_KEY=" + s.openai + " DB_PASSWORD='" + s.dbPassword + "' psql --password " + s.cliPassword + " -c 'select 1'"
	add(200, "response_item", map[string]any{"type": "custom_tool_call", "status": "completed", "call_id": "call_secret_002", "name": "exec",
		"input": "await eval(load(\"sh\"))(`" + helper + "`, 400)"})
	jsonOut := "{\"access_token\": \"" + s.jsonToken + "\", \"id_token\": \"" + s.jwt + "\"}\n"
	add(240, "event_msg", item("exec-00000000-0000-4000-8000-0000000s0002", helper, jsonOut, 1))
	add(250, "response_item", cellOutput("call_secret_002", "Script completed", jsonOut))

	// An MCP call through a helper: secrets in its arguments and its result.
	add(300, "response_item", map[string]any{"type": "custom_tool_call", "status": "completed", "call_id": "call_secret_003", "name": "exec",
		"input": "await eval(load(\"mcp\"))(\"deploy\")"})
	add(340, "event_msg", map[string]any{
		"type": "item_completed", "turn_id": turn,
		"item": map[string]any{
			"type": "McpToolCall", "id": "exec-00000000-0000-4000-8000-0000000s0003", "server": "deploy", "tool": "set_secret",
			"arguments": map[string]any{"name": "STRIPE_KEY", "token": s.jsonToken, "api_key": s.stripe, "url": "https://ci:" + s.urlPassword + "@ci.example.test"},
			"status":    "completed",
			"result":    map[string]any{"content": []map[string]any{{"type": "text", "text": "stored {\"password\": \"" + s.dbPassword + "\", \"key\": \"" + s.github + "\"}"}}},
			"duration":  map[string]any{"secs": 0, "nanos": 30000000},
		},
		"started_at_ms": ms + 300, "completed_at_ms": ms + 340,
	})
	add(350, "response_item", cellOutput("call_secret_003", "Script completed", "stored"))

	// A cell whose script error prints a key; Codex records nothing for it.
	add(400, "response_item", map[string]any{"type": "custom_tool_call", "status": "completed", "call_id": "call_secret_004", "name": "exec",
		"input": "await eval(load(\"check\"))()"})
	add(410, "response_item", cellOutput("call_secret_004", "Script failed",
		"Script error:\nError: bad key "+s.stripe+" for Bearer "+s.bearer+"\n    at exec_main.mjs:2:7"))

	add(500, "event_msg", map[string]any{"type": "agent_message", "message": "Done."})
	add(510, "event_msg", map[string]any{"type": "task_complete", "turn_id": turn})

	dir := t.TempDir()
	path := filepath.Join(dir, "rollout-2026-03-02T09-00-00-019c0000-0000-7000-8000-0000000secrt.jsonl")
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func twoDigits(n int) string   { return string(rune('0'+n/10)) + string(rune('0'+n%10)) }
func threeDigits(n int) string { return string(rune('0'+n/100)) + twoDigits(n%100) }

func TestCodexStepsNeverShowCommonSecrets(t *testing.T) {
	secrets := newFakeSecrets()
	path := writeSecretRollout(t, secrets)
	rows, conversation := readCodeRows(t, path)
	if len(rows) < 4 {
		t.Fatalf("rows = %v, want the direct call, the helper command, the MCP call and the script error", rows)
	}
	raw, err := json.Marshal(conversation)
	if err != nil {
		t.Fatal(err)
	}
	// The JSON encoder escapes & and the like; compare against the text the
	// apps decode.
	var decoded any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	var texts []string
	collectStrings(decoded, &texts)
	all := strings.Join(texts, "\n")
	for name, secret := range secrets.all() {
		if strings.Contains(all, secret) {
			t.Errorf("%s secret reaches the apps:\n%s", name, lineWith(all, secret))
		}
		// Not even most of it: a mask that keeps a long tail still leaks.
		if core := secret[len(secret)/4 : len(secret)-len(secret)/4]; len(core) >= 8 && strings.Contains(all, core) {
			t.Errorf("%s secret partly reaches the apps:\n%s", name, lineWith(all, core))
		}
	}
	// What makes a row worth reading stays.
	for _, keep := range []string{"deploy.example.test/v1/status", "psql", "select 1", "OPENAI_API_KEY", "BEGIN OPENSSH PRIVATE KEY", "set_secret"} {
		if !strings.Contains(all, keep) {
			t.Errorf("%q no longer shows", keep)
		}
	}
}

func collectStrings(value any, out *[]string) {
	switch typed := value.(type) {
	case string:
		*out = append(*out, typed)
	case []any:
		for _, item := range typed {
			collectStrings(item, out)
		}
	case map[string]any:
		for _, item := range typed {
			collectStrings(item, out)
		}
	}
}

func lineWith(text, needle string) string {
	for _, line := range strings.Split(text, "\n") {
		if strings.Contains(line, needle) {
			return truncateRunes(line, 200)
		}
	}
	return ""
}

func TestMaskSecretsKeepsWhatNamesNoSecret(t *testing.T) {
	for _, value := range []string{
		"GH_TOKEN=$(gh auth token -u daoleno) gh pr list",
		"gh auth token -u daoleno",
		"export TOKEN=\"$TOKEN\"",
		"max_tokens=4096",
		"--token-file ~/.config/token",
		"npm test -- cart",
		"git log --oneline -3",
		"https://example.test/path?page=2",
	} {
		if got := maskSecrets(value); got != value {
			t.Errorf("maskSecrets(%q) = %q, want it unchanged", value, got)
		}
	}
}
