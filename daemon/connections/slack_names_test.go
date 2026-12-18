package connections

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
)

// slackPeople answers Slack as a workspace with a few people does, counting
// each method so a test can prove how many calls a read made.
type slackPeople struct {
	scopes  string
	noUsers bool // users.* answer missing_scope
	mu      sync.Mutex
	calls   map[string]int
	// extra people beyond the fixed three, for the directory path.
	extra int
}

func (p *slackPeople) count(name string) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.calls[name]
}

func (p *slackPeople) RoundTrip(r *http.Request) (*http.Response, error) {
	p.mu.Lock()
	if p.calls == nil {
		p.calls = map[string]int{}
	}
	p.calls[strings.TrimPrefix(r.URL.Path, "/api/")]++
	p.mu.Unlock()
	if r.Header.Get("Authorization") != "Bearer "+slackTestToken {
		return reply(401, `{}`), nil
	}
	switch r.URL.Path {
	case "/api/auth.test":
		res := reply(200, `{"ok":true,"team":"Team","user":"paul","user_id":"U1"}`)
		res.Header.Set("X-OAuth-Scopes", p.scopes)
		return res, nil
	case "/api/conversations.history":
		return reply(200, `{"ok":true,"messages":[
			{"type":"message","user":"U1","text":"hi <@U2>","ts":"3.0"},
			{"type":"message","user":"U2","text":"ping <@U3|ana> and <@U1>","ts":"2.0"},
			{"type":"message","user":"U2","text":"second","ts":"1.5","reply_users":["U3"]},
			{"type":"message","bot_id":"B1","username":"deploybot","text":"shipped","ts":"1.0","subtype":"bot_message"}]}`), nil
	case "/api/users.info":
		if p.noUsers {
			return reply(200, `{"ok":false,"error":"missing_scope"}`), nil
		}
		switch r.URL.Query().Get("user") {
		case "U1":
			return reply(200, `{"ok":true,"user":{"id":"U1","name":"paul","real_name":"Paul Real","profile":{"display_name":"Paul","real_name":"Paul Real","title":"Founder"}}}`), nil
		case "U2":
			return reply(200, `{"ok":true,"user":{"id":"U2","name":"sam","real_name":"Sam Smith","profile":{"display_name":"","real_name":"Sam Smith"}}}`), nil
		case "U3":
			return reply(200, `{"ok":true,"user":{"id":"U3","name":"ana","deleted":true,"profile":{"display_name":"ana"}}}`), nil
		}
		return reply(200, `{"ok":false,"error":"user_not_found"}`), nil
	case "/api/users.list":
		if p.noUsers {
			return reply(200, `{"ok":false,"error":"missing_scope"}`), nil
		}
		var members []string
		members = append(members, `{"id":"U1","name":"paul","profile":{"display_name":"Paul","real_name":"Paul Real"}}`,
			`{"id":"U2","name":"sam","real_name":"Sam Smith","profile":{"display_name":"","real_name":"Sam Smith"}}`,
			`{"id":"U3","name":"ana","deleted":true,"profile":{"display_name":"ana"}}`)
		for i := 0; i < p.extra; i++ {
			id := "U9" + itoa(i)
			members = append(members, `{"id":"`+id+`","name":"extra`+itoa(i)+`","profile":{"display_name":"Extra `+itoa(i)+`"}}`)
		}
		return reply(200, `{"ok":true,"members":[`+strings.Join(members, ",")+`],"response_metadata":{"next_cursor":""}}`), nil
	}
	return reply(404, `{}`), nil
}

func addPeople(t *testing.T, p *slackPeople) (*Manager, *Account) {
	t.Helper()
	m := testManager(t, p.RoundTrip)
	a := mustHandle(t, m, Request{Action: "add", Input: &Input{Integration: "slack", Name: "S", Credential: slackTestToken}}).Account
	return m, a
}

func readHistory(t *testing.T, m *Manager, id string) map[string]any {
	t.Helper()
	args, _ := json.Marshal(map[string]any{"query": map[string]any{"channel": "D1"}})
	res, err := m.Handle(context.Background(), Request{Action: "invoke", ID: id, Tool: "channel_history", Arguments: args})
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal(res.Result, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func messageNames(out map[string]any) []any {
	var names []any
	for _, v := range out["messages"].([]any) {
		names = append(names, v.(map[string]any)["user_name"])
	}
	return names
}

func TestSlackReadsNameTheirPeople(t *testing.T) {
	p := &slackPeople{scopes: strings.Join(append(append([]string(nil), slackReadScopes...), "users:read"), ",")}
	m, a := addPeople(t, p)
	out := readHistory(t, m, a.ID)
	// Display name, then full name, a deactivated person says so, a bot keeps its own label.
	got := messageNames(out)
	want := []any{"Paul", "Sam Smith", "Sam Smith", "deploybot"}
	if len(got) != len(want) {
		t.Fatalf("names %v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("names %v, want %v", got, want)
		}
	}
	names := out["names"].(map[string]any)
	// Mentions in the text (plain and with a label) and reply_users are named too.
	if names["U1"] != "Paul" || names["U2"] != "Sam Smith" || names["U3"] != "ana (deactivated)" || len(names) != 3 {
		t.Fatalf("names map %v", names)
	}
	// Slack's own fields stay as they were.
	first := out["messages"].([]any)[0].(map[string]any)
	if first["user"] != "U1" || first["text"] != "hi <@U2>" {
		t.Fatalf("message changed: %v", first)
	}
}

func TestSlackNamesAreCachedPerAccount(t *testing.T) {
	p := &slackPeople{scopes: "im:history,users:read"}
	m, a := addPeople(t, p)
	readHistory(t, m, a.ID)
	first := p.count("users.info")
	if first != 3 {
		t.Fatalf("a read naming 3 people made %d users.info calls", first)
	}
	readHistory(t, m, a.ID)
	readHistory(t, m, a.ID)
	if got := p.count("users.info"); got != first {
		t.Fatalf("repeat reads asked Slack again: %d calls, was %d", got, first)
	}
	// After the TTL a name is asked again.
	m.slackNames.now = func() time.Time { return time.Now().Add(2 * slackNameTTL) }
	readHistory(t, m, a.ID)
	if got := p.count("users.info"); got != first*2 {
		t.Fatalf("after the TTL: %d calls, want %d", got, first*2)
	}
}

func TestSlackManyPeopleReadTheDirectoryOnce(t *testing.T) {
	p := &slackPeople{scopes: "im:history,users:read", extra: 20}
	m, a := addPeople(t, p)
	var ids []string
	for i := 0; i < 20; i++ {
		ids = append(ids, "U9"+itoa(i))
	}
	r := m.records[a.ID]
	people := m.slackResolve(context.Background(), r, slackTestToken, append(ids, "U1"))
	if len(people) != 21 || people["U95"] == nil || people["U95"].Name != "Extra 5" {
		t.Fatalf("resolved %d people", len(people))
	}
	if p.count("users.list") != 1 || p.count("users.info") != 0 {
		t.Fatalf("directory %d, users.info %d", p.count("users.list"), p.count("users.info"))
	}
	m.slackResolve(context.Background(), r, slackTestToken, ids)
	if p.count("users.list") != 1 {
		t.Fatal("a second read read the directory again")
	}
}

// A token without users:read: ids as today, no error, and Slack is not asked
// again for each read.
func TestSlackWithoutUsersReadKeepsIds(t *testing.T) {
	p := &slackPeople{scopes: "im:history", noUsers: true}
	m, a := addPeople(t, p)
	before := readHistory(t, m, a.ID)
	if _, has := before["names"]; has {
		t.Fatalf("names without the scope: %v", before["names"])
	}
	for _, v := range before["messages"].([]any)[:3] {
		if _, has := v.(map[string]any)["user_name"]; has {
			t.Fatalf("user_name without the scope: %v", v)
		}
	}
	// A bot's own label does not need the scope.
	if got := messageNames(before)[3]; got != "deploybot" {
		t.Fatalf("bot name %v", got)
	}
	if p.count("users.info") != 1 {
		t.Fatalf("first read made %d users.info calls, want the one that learns the scope is missing", p.count("users.info"))
	}
	readHistory(t, m, a.ID)
	if p.count("users.info") != 1 {
		t.Fatal("the missing scope was asked about again on the next read")
	}
	if a.Access.ReadUpgrade {
		t.Fatal("a pasted token has no Reconnect to offer")
	}
	// The call that names people says why it cannot.
	args, _ := json.Marshal(map[string]any{"query": map[string]any{"user": "U1"}})
	if _, err := m.Handle(context.Background(), Request{Action: "invoke", ID: a.ID, Tool: "get_user", Arguments: args}); err == nil {
		t.Fatal("get_user answered without users:read")
	}
}

func TestSlackGetUserAndFindUser(t *testing.T) {
	p := &slackPeople{scopes: "im:history,users:read"}
	m, a := addPeople(t, p)
	call := func(tool string, q map[string]any) map[string]any {
		t.Helper()
		args, _ := json.Marshal(map[string]any{"query": q})
		res, err := m.Handle(context.Background(), Request{Action: "invoke", ID: a.ID, Tool: tool, Arguments: args})
		if err != nil {
			t.Fatalf("%s: %v", tool, err)
		}
		var out map[string]any
		if err := json.Unmarshal(res.Result, &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	u := call("get_user", map[string]any{"user": "U1"})
	if u["name"] != "Paul" || u["real_name"] != "Paul Real" || u["title"] != "Founder" {
		t.Fatalf("get_user %v", u)
	}
	found := call("find_user", map[string]any{"name": "sam"})["users"].([]any)
	if len(found) != 1 || found[0].(map[string]any)["id"] != "U2" {
		t.Fatalf("find_user %v", found)
	}
	if again := call("find_user", map[string]any{"name": "@ANA"})["users"].([]any); len(again) != 1 || again[0].(map[string]any)["deleted"] != true {
		t.Fatalf("find_user by handle %v", again)
	}
	if p.count("users.list") != 1 {
		t.Fatalf("find_user read the directory %d times", p.count("users.list"))
	}
	// An id Slack does not know is a refusal, not a crash.
	args, _ := json.Marshal(map[string]any{"query": map[string]any{"user": "U404"}})
	if _, err := m.Handle(context.Background(), Request{Action: "invoke", ID: a.ID, Tool: "get_user", Arguments: args}); err == nil {
		t.Fatal("an unknown user answered")
	}
}

// The existing tools' definitions are what accounts hold: unchanged bytes.
func TestSlackNamesChangeNoExistingToolDefinition(t *testing.T) {
	want := map[string]string{}
	for _, tool := range slackTools() {
		want[tool.Name] = fingerprint(tool)
	}
	for _, name := range []string{"get_me", "list_channels", "channel_history", "thread_replies", "search_messages", "get_file", "send_message", "update_message", "send_files"} {
		if want[name] == "" {
			t.Fatalf("%s is gone", name)
		}
	}
}

// The sign-in asks for users:read, but a card without it keeps every read and
// is not "Needs Reconnect": it offers one Reconnect for names, and after that
// Reconnect it is clean.
func TestSlackReconnectAddsNames(t *testing.T) {
	setSlackNamesInApp(t, true)
	withPublicSlack(t)
	m, wire := publicSlack(t, t.TempDir())
	before := append(append([]string(nil), slackReadScopes...), "chat:write")
	id, _ := slackSignInGranting(t, m, wire, &Input{Integration: "slack", AllowWrites: true}, func([]string) []string { return before })
	card := m.projection(m.records[id])
	if !card.Access.ReadUpgrade || card.Access.ReadConsent {
		t.Fatalf("old card access %+v", card.Access)
	}
	if toolAllowed(card)["get_user"] || !toolAllowed(card)["channel_history"] {
		t.Fatalf("old card tools %v", toolAllowed(card))
	}
	_, asked := slackSignInGranting(t, m, wire, appReconnect(card), func(asked []string) []string { return asked })
	if !contains(asked, "users:read") {
		t.Fatalf("Reconnect asked Slack for %v", asked)
	}
	card = m.projection(m.records[id])
	if card.Access.ReadUpgrade || !toolAllowed(card)["get_user"] || !toolAllowed(card)["find_user"] || len(card.DeclinedScopes) != 0 {
		t.Fatalf("after Reconnect: access %+v, tools %v, declined %v", card.Access, toolAllowed(card), card.DeclinedScopes)
	}
	// Asked and not granted: the card says so and keeps working.
	declined, _ := slackSignInGranting(t, m, wire, appReconnect(card), func(asked []string) []string {
		var out []string
		for _, s := range asked {
			if s != "users:read" {
				out = append(out, s)
			}
		}
		return out
	})
	card = m.projection(m.records[declined])
	if !card.Access.ReadUpgrade || strings.Join(card.DeclinedScopes, ",") != "users:read" || !toolAllowed(card)["channel_history"] {
		t.Fatalf("declined: access %+v, declined %v", card.Access, card.DeclinedScopes)
	}
}

// An OAuth sign-in known to lack users:read makes no users.* call at all.
type slackWireWithHistory struct {
	*slackSignInWire
	users int
}

func (w *slackWireWithHistory) RoundTrip(req *http.Request) (*http.Response, error) {
	switch req.URL.Path {
	case "/api/users.info", "/api/users.list":
		w.users++
		return reply(200, `{"ok":false,"error":"missing_scope"}`), nil
	case "/api/conversations.history":
		return reply(200, `{"ok":true,"messages":[{"user":"U2","text":"hello","ts":"1.0"}]}`), nil
	}
	return w.slackSignInWire.RoundTrip(req)
}

func TestSlackOAuthCardWithoutUsersReadMakesNoNameCalls(t *testing.T) {
	withPublicSlack(t)
	m, wire := publicSlack(t, t.TempDir())
	w := &slackWireWithHistory{slackSignInWire: wire}
	m.http = &http.Client{Transport: w}
	id := slackSignIn(t, m, &Input{Integration: "slack"}).AccountID
	args, _ := json.Marshal(map[string]any{"query": map[string]any{"channel": "D1"}})
	res, err := m.Handle(context.Background(), Request{Action: "invoke", ID: id, Tool: "channel_history", Arguments: args})
	if err != nil {
		t.Fatal(err)
	}
	if w.users != 0 || strings.Contains(string(res.Result), "user_name") {
		t.Fatalf("users calls %d, result %s", w.users, res.Result)
	}
}

// While the app lacks users:read, no sign-in asks for it and no card offers
// the Reconnect that would fail at Slack's consent screen.
func TestSlackNamesWaitForTheApp(t *testing.T) {
	setSlackNamesInApp(t, false)
	if contains(lookup("slack").OAuth.Scopes(true), "users:read") || len(lookup("slack").OAuth.LaterReadScopes()) != 0 {
		t.Fatal("a sign-in asks Slack for users:read before the app has it")
	}
	withPublicSlack(t)
	m, wire := publicSlack(t, t.TempDir())
	id, asked := slackSignInGranting(t, m, wire, &Input{Integration: "slack", AllowWrites: true}, func(asked []string) []string { return asked })
	if contains(asked, "users:read") || m.projection(m.records[id]).Access.ReadUpgrade {
		t.Fatalf("asked %v, access %+v", asked, m.projection(m.records[id]).Access)
	}
}

// Naming never takes the read's own time: with little left, it is skipped.
func TestSlackNamesLeaveTheReadItsDeadline(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	named, stop := slackNamesContext(ctx)
	defer stop()
	if named.Err() == nil {
		t.Fatal("a read with 1 s left still waits on names")
	}
	long, cancelLong := context.WithTimeout(context.Background(), time.Minute)
	defer cancelLong()
	named, stop2 := slackNamesContext(long)
	defer stop2()
	if d, _ := named.Deadline(); time.Until(d) > slackNameBudget || named.Err() != nil {
		t.Fatalf("budget %v", time.Until(d))
	}
}

// setSlackNamesInApp sets the gate for one test and puts back what it was.
func setSlackNamesInApp(t *testing.T, on bool) {
	t.Helper()
	previous := slackNamesInApp
	slackNamesInApp = on
	t.Cleanup(func() { slackNamesInApp = previous })
}

// slackNamingWire answers a read and the people lookup after the sign-in's own
// calls, counting users.info.
type slackNamingWire struct {
	*slackSignInWire
	infos int
}

func (w *slackNamingWire) RoundTrip(req *http.Request) (*http.Response, error) {
	switch req.URL.Path {
	case "/api/users.info":
		w.infos++
		return reply(200, `{"ok":true,"user":{"id":"U2","name":"sam","profile":{"display_name":"Sam","real_name":"Sam Smith"}}}`), nil
	case "/api/conversations.history":
		return reply(200, `{"ok":true,"messages":[{"user":"U2","text":"hello","ts":"1.0"}]}`), nil
	}
	return w.slackSignInWire.RoundTrip(req)
}

// The sequence the owner ran on 12-18: a card signed in before names, a
// Reconnect that grants users:read, then reads by the same account id. The id
// still answers, the new token's scope is on the card, and the read names people.
func TestSlackReadsAfterReconnectNamePeopleUnderTheSameID(t *testing.T) {
	setSlackNamesInApp(t, true)
	withPublicSlack(t)
	m, wire := publicSlack(t, t.TempDir())
	w := &slackNamingWire{slackSignInWire: wire}
	m.http = &http.Client{Transport: w}
	var account string
	read := func() (map[string]any, error) {
		args, _ := json.Marshal(map[string]any{"query": map[string]any{"channel": "D1"}})
		res, err := m.Handle(context.Background(), Request{Action: "invoke", ID: account, Tool: "channel_history", Arguments: args})
		if err != nil {
			return nil, err
		}
		var out map[string]any
		return out, json.Unmarshal(res.Result, &out)
	}
	before := append(append([]string(nil), slackReadScopes...), "chat:write")
	first, _ := slackSignInGranting(t, m, wire, &Input{Integration: "slack", AllowWrites: true}, func([]string) []string { return before })
	account = first
	if out, err := read(); err != nil || out["names"] != nil || w.infos != 0 {
		t.Fatalf("before: err %v, names %v, users.info calls %d", err, out["names"], w.infos)
	}
	card := m.projection(m.records[first])
	again, _ := slackSignInGranting(t, m, wire, appReconnect(card), func(asked []string) []string { return asked })
	if again != first {
		t.Fatalf("Reconnect moved the account from %s to %s", first, again)
	}
	out, err := read()
	if err != nil {
		t.Fatalf("read by the same id after Reconnect: %v", err)
	}
	names, _ := out["names"].(map[string]any)
	if names["U2"] != "Sam" || w.infos != 1 {
		t.Fatalf("names %v, users.info calls %d", names, w.infos)
	}
}

// The Slack triggers read through ReadTool, not the CLI's invoke: the same
// names come back, and by the account's old id too.
func TestSlackReadToolNamesPeople(t *testing.T) {
	p := &slackPeople{scopes: "im:history,users:read"}
	m, a := addPeople(t, p)
	res, err := m.ReadTool(context.Background(), a.ID, "channel_history", map[string]any{"query": map[string]any{"channel": "D1"}})
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal(res.Body, &out); err != nil {
		t.Fatal(err)
	}
	if names, _ := out["names"].(map[string]any); names["U1"] != "Paul" || names["U2"] != "Sam Smith" {
		t.Fatalf("ReadTool names %v", out["names"])
	}
}
