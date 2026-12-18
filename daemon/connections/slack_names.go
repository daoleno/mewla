package connections

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/daoleno/mewla/daemon/lazyre"
)

// Slack answers with user ids (U0BM72Z60AK) and no names. Every Slack read
// that carries people gets a "names" map (id -> name) and a user_name beside
// each user id, resolved with users.info / users.list and kept per account.
// Names are an addition: a token without users:read, a Slack that does not
// answer, or a deleted person leaves the result exactly as Slack sent it.

// slackNameScopes are the user scopes asked for to name people. They are not
// in slackReadScopes: a sign-in without them keeps every read it had, and its
// card offers one Reconnect (Access.ReadUpgrade) instead of "Needs Reconnect".
var slackNameScopes = []string{"users:read"}

// slackNamesInApp says Mewla's Slack app has users:read. While false, sign-ins
// do not ask for it and cards do not offer "Reconnect to show names": asking
// for a scope the app lacks fails the sign-in at Slack's consent screen. The
// naming below stays on and works for any token that holds the scope. Flip it
// once users:read is under the app's User Token Scopes.
var slackNamesInApp = false

// slackNamesReconnect is what a call to a user tool says when the sign-in
// predates names.
const slackNamesReconnect = "This Slack sign-in was made before Mewla could look people up, so Slack only gives their ids. Ask the person to Reconnect Slack in Extensions, then call again"

// Variables so tests can shorten them.
var (
	// slackNameTTL is how long a person's name is kept; names change rarely.
	slackNameTTL = time.Hour
	// slackNameMissTTL is how long a person Slack could not name, or a missing
	// scope, is remembered, so one history read does not ask again for each.
	slackNameMissTTL = 10 * time.Minute
	// slackNameBudget bounds the extra calls one result may wait for.
	slackNameBudget = 8 * time.Second
	// slackNameMargin is the time left for the read itself after naming.
	slackNameMargin = 3 * time.Second
)

const (
	// slackNameDirectory: with more unknown people than this in one result, the
	// workspace directory (users.list, 100 a page) is read instead of one
	// users.info each.
	slackDirectoryAbove = 5
	slackDirectoryPages = 10
	slackSingleLookups  = 12
)

var slackMention = lazyre.New(`<@([UW][A-Z0-9]+)(?:\|[^>]*)?>`)

// slackPerson is what Mewla keeps of a Slack user.
type slackPerson struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	DisplayName string `json:"display_name,omitempty"`
	RealName    string `json:"real_name,omitempty"`
	Handle      string `json:"handle,omitempty"`
	Title       string `json:"title,omitempty"`
	Bot         bool   `json:"is_bot,omitempty"`
	Deleted     bool   `json:"deleted,omitempty"`
}

type slackNameEntry struct {
	person  *slackPerson // nil: Slack has no such person (or would not say)
	expires time.Time
}

type slackNameAccount struct {
	people    map[string]slackNameEntry
	noScope   time.Time // users:read refused until
	directory time.Time // the directory was read until
}

// slackNameCache is the per-account people cache. The zero value is ready.
type slackNameCache struct {
	mu       sync.Mutex
	accounts map[string]*slackNameAccount
	now      func() time.Time
}

func (c *slackNameCache) clock() time.Time {
	if c.now != nil {
		return c.now()
	}
	return time.Now()
}

func (c *slackNameCache) account(id string) *slackNameAccount {
	if c.accounts == nil {
		c.accounts = map[string]*slackNameAccount{}
	}
	a := c.accounts[id]
	if a == nil {
		a = &slackNameAccount{people: map[string]slackNameEntry{}}
		c.accounts[id] = a
	}
	return a
}

// reset forgets what an account's cache knew: its sign-in changed.
func (c *slackNameCache) reset(id string) {
	c.mu.Lock()
	delete(c.accounts, id)
	c.mu.Unlock()
}

func (c *slackNameCache) blocked(id string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.account(id).noScope.After(c.clock())
}

func (c *slackNameCache) markNoScope(id string) {
	c.mu.Lock()
	c.account(id).noScope = c.clock().Add(slackNameMissTTL)
	c.mu.Unlock()
}

// lookup answers from the cache: known says the id is cached (person may be
// nil for a remembered miss).
func (c *slackNameCache) lookup(account, id string) (person *slackPerson, known bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	a := c.account(account)
	e, ok := a.people[id]
	if !ok || !e.expires.After(c.clock()) {
		return nil, false
	}
	return e.person, true
}

func (c *slackNameCache) store(account, id string, person *slackPerson) {
	c.mu.Lock()
	defer c.mu.Unlock()
	ttl := slackNameTTL
	if person == nil {
		ttl = slackNameMissTTL
	}
	c.account(account).people[id] = slackNameEntry{person: person, expires: c.clock().Add(ttl)}
}

func (c *slackNameCache) directoryFresh(account string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.account(account).directory.After(c.clock())
}

func (c *slackNameCache) markDirectory(account string) {
	c.mu.Lock()
	c.account(account).directory = c.clock().Add(slackNameTTL)
	c.mu.Unlock()
}

// all returns the cached, unexpired people of an account.
func (c *slackNameCache) all(account string) []*slackPerson {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []*slackPerson
	for _, e := range c.account(account).people {
		if e.person != nil && e.expires.After(c.clock()) {
			out = append(out, e.person)
		}
	}
	return out
}

// slackUserJSON is the part of a Slack user object Mewla reads.
type slackUserJSON struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	RealName string `json:"real_name"`
	Deleted  bool   `json:"deleted"`
	IsBot    bool   `json:"is_bot"`
	Profile  struct {
		DisplayName string `json:"display_name"`
		RealName    string `json:"real_name"`
		Title       string `json:"title"`
	} `json:"profile"`
}

func (u slackUserJSON) person() *slackPerson {
	if u.ID == "" {
		return nil
	}
	p := &slackPerson{ID: u.ID, Handle: u.Name, Title: u.Profile.Title, Bot: u.IsBot, Deleted: u.Deleted}
	p.DisplayName = strings.TrimSpace(u.Profile.DisplayName)
	p.RealName = strings.TrimSpace(u.Profile.RealName)
	if p.RealName == "" {
		p.RealName = strings.TrimSpace(u.RealName)
	}
	// What Slack's own apps show: the display name, then the full name, then
	// the handle.
	for _, candidate := range []string{p.DisplayName, p.RealName, p.Handle} {
		if candidate != "" {
			p.Name = candidate
			break
		}
	}
	if p.Name == "" {
		return nil
	}
	return p
}

// shown is how a result names a person: a deactivated one says so.
func (p *slackPerson) shown() string {
	if p.Deleted {
		return p.Name + " (deactivated)"
	}
	return p.Name
}

// slackNamesContext bounds the extra calls of one result without cutting the
// answer Slack already gave.
func slackNamesContext(ctx context.Context) (context.Context, context.CancelFunc) {
	budget := slackNameBudget
	if deadline, ok := ctx.Deadline(); ok {
		// The read's own deadline wins: a name lookup must never turn an answer
		// Slack already gave into a timeout.
		if left := time.Until(deadline) - slackNameMargin; left < budget {
			budget = left
		}
	}
	if budget <= 0 {
		done, cancel := context.WithCancel(ctx)
		cancel()
		return done, cancel
	}
	return context.WithTimeout(ctx, budget)
}

// slackCanName: a sign-in known to lack users:read, or one that was just
// refused, makes no calls.
func (m *Manager) slackCanName(r *record) bool {
	if r.OAuth != nil && !contains(r.Account.Scopes, "users:read") {
		return false
	}
	return !m.slackNames.blocked(r.Account.ID)
}

// slackUser asks Slack for one person. A person Slack does not know (or a
// bot id users.info refuses) is remembered as a miss.
func (m *Manager) slackUser(ctx context.Context, r *record, secret, id string) (*slackPerson, error) {
	raw, err := m.requestLimited(ctx, r, slackInfoLimit, r.Account.Endpoint, secret, "GET", "/users.info?"+url.Values{"user": {id}}.Encode(), nil)
	if err != nil {
		var refused accountFault
		if errors.As(err, &refused) {
			m.slackNames.markNoScope(r.Account.ID)
			return nil, err
		}
		var rejected requestError
		if errors.As(err, &rejected) {
			m.slackNames.store(r.Account.ID, id, nil)
		}
		return nil, err
	}
	var answer struct {
		User slackUserJSON `json:"user"`
	}
	if json.Unmarshal(raw, &answer) != nil {
		return nil, errors.New("Slack did not describe this user")
	}
	person := answer.User.person()
	m.slackNames.store(r.Account.ID, id, person)
	return person, nil
}

// slackLoadDirectory reads the workspace's people with users.list and caches
// them. It stops quietly at an error or after slackDirectoryPages pages: the
// people it did not reach are asked for one by one.
func (m *Manager) slackLoadDirectory(ctx context.Context, r *record, secret string) error {
	cursor := ""
	for page := 0; page < slackDirectoryPages; page++ {
		query := url.Values{"limit": {"100"}}
		if cursor != "" {
			query.Set("cursor", cursor)
		}
		raw, err := m.requestLimited(ctx, r, slackInfoLimit, r.Account.Endpoint, secret, "GET", "/users.list?"+query.Encode(), nil)
		if err != nil {
			var refused accountFault
			if errors.As(err, &refused) {
				m.slackNames.markNoScope(r.Account.ID)
			}
			return err
		}
		var answer struct {
			Members  []slackUserJSON `json:"members"`
			Metadata struct {
				Next string `json:"next_cursor"`
			} `json:"response_metadata"`
		}
		if json.Unmarshal(raw, &answer) != nil {
			return errors.New("Slack did not list its users")
		}
		for _, u := range answer.Members {
			if p := u.person(); p != nil {
				m.slackNames.store(r.Account.ID, p.ID, p)
			}
		}
		cursor = answer.Metadata.Next
		if cursor == "" {
			m.slackNames.markDirectory(r.Account.ID)
			return nil
		}
	}
	return nil
}

// slackResolve returns the people of ids it can name. It never fails: what it
// cannot reach is left out.
func (m *Manager) slackResolve(ctx context.Context, r *record, secret string, ids []string) map[string]*slackPerson {
	out := map[string]*slackPerson{}
	if len(ids) == 0 || !m.slackCanName(r) {
		return out
	}
	var unknown []string
	for _, id := range ids {
		if person, known := m.slackNames.lookup(r.Account.ID, id); known {
			if person != nil {
				out[id] = person
			}
			continue
		}
		unknown = append(unknown, id)
	}
	if len(unknown) == 0 {
		return out
	}
	ctx, cancel := slackNamesContext(ctx)
	defer cancel()
	if len(unknown) > slackDirectoryAbove && !m.slackNames.directoryFresh(r.Account.ID) {
		_ = m.slackLoadDirectory(ctx, r, secret)
		var rest []string
		for _, id := range unknown {
			if person, known := m.slackNames.lookup(r.Account.ID, id); known {
				if person != nil {
					out[id] = person
				}
				continue
			}
			rest = append(rest, id)
		}
		unknown = rest
	}
	for i, id := range unknown {
		if i >= slackSingleLookups || ctx.Err() != nil || !m.slackCanName(r) {
			break
		}
		if person, err := m.slackUser(ctx, r, secret, id); err == nil && person != nil {
			out[id] = person
		}
	}
	return out
}

// slackWalk finds the user ids in a decoded result and lets the caller name
// them. It collects first, resolves once, then annotates.
type slackNamer struct {
	ids  map[string]bool
	list []string
}

func (n *slackNamer) add(id string) {
	if id == "" || (id[0] != 'U' && id[0] != 'W') || n.ids[id] {
		return
	}
	if n.ids == nil {
		n.ids = map[string]bool{}
	}
	n.ids[id] = true
	n.list = append(n.list, id)
}

func (n *slackNamer) text(text string) {
	for _, match := range slackMention.FindAllStringSubmatch(text, -1) {
		n.add(match[1])
	}
}

func asMap(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}

func asList(v any) []any {
	l, _ := v.([]any)
	return l
}

func asString(v any) string {
	s, _ := v.(string)
	return s
}

// slackMessageIDs collects the people one message mentions: its author, the
// author of its thread, the people who replied, and mentions in its text.
func slackMessageIDs(n *slackNamer, msg map[string]any) {
	n.add(asString(msg["user"]))
	n.add(asString(msg["parent_user_id"]))
	for _, id := range asList(msg["reply_users"]) {
		n.add(asString(id))
	}
	n.text(asString(msg["text"]))
}

// slackNameMessage adds user_name to one message: the person's name, or for a
// bot or an app the name Slack put on the message.
func slackNameMessage(msg map[string]any, people map[string]*slackPerson) {
	if person := people[asString(msg["user"])]; person != nil {
		msg["user_name"] = person.shown()
		return
	}
	if asString(msg["user"]) != "" {
		// An id Slack gave and could not name stays an id; a bot's own label is no help.
		return
	}
	if name := strings.TrimSpace(asString(msg["username"])); name != "" {
		msg["user_name"] = name
	} else if profile := asMap(msg["bot_profile"]); profile != nil && strings.TrimSpace(asString(profile["name"])) != "" {
		msg["user_name"] = strings.TrimSpace(asString(profile["name"]))
	}
}

// slackNamed adds names to a Slack read's result. On any trouble it returns
// the result as Slack sent it.
func (m *Manager) slackNamed(ctx context.Context, r *record, secret, tool string, raw []byte) []byte {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var doc map[string]any
	if dec.Decode(&doc) != nil || doc == nil {
		return raw
	}
	var messages []map[string]any
	var channels []map[string]any
	switch tool {
	case "channel_history", "thread_replies":
		for _, v := range asList(doc["messages"]) {
			if msg := asMap(v); msg != nil {
				messages = append(messages, msg)
			}
		}
	case "search_messages":
		if found := asMap(doc["messages"]); found != nil {
			for _, v := range asList(found["matches"]) {
				if msg := asMap(v); msg != nil {
					messages = append(messages, msg)
				}
			}
		}
	case "list_channels":
		for _, v := range asList(doc["channels"]) {
			if c := asMap(v); c != nil {
				channels = append(channels, c)
			}
		}
	default:
		return raw
	}
	namer := &slackNamer{}
	for _, msg := range messages {
		slackMessageIDs(namer, msg)
	}
	for _, c := range channels {
		namer.add(asString(c["user"]))
		namer.add(asString(c["creator"]))
	}
	people := m.slackResolve(ctx, r, secret, namer.list)
	names := map[string]any{}
	for _, id := range namer.list {
		if person := people[id]; person != nil {
			names[id] = person.shown()
		}
	}
	for _, msg := range messages {
		slackNameMessage(msg, people)
	}
	for _, c := range channels {
		if person := people[asString(c["user"])]; person != nil {
			c["user_name"] = person.shown()
		}
	}
	if len(names) > 0 {
		doc["names"] = names
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	err := enc.Encode(doc)
	out := bytes.TrimRight(buf.Bytes(), "\n")
	if err != nil || len(out) > MaxResultBytes || len(names) == 0 && !bytes.Contains(out, []byte(`"user_name"`)) {
		return raw
	}
	return out
}

// invokeSlackTool is the Slack driver: Slack's reads with the people named,
// and the two user tools.
func invokeSlackTool(m *Manager, ctx context.Context, r *record, secret string, tool Tool, args map[string]any, capture ...*http.Header) ([]byte, error) {
	switch tool.Name {
	case "get_user":
		return m.slackGetUser(ctx, r, secret, args)
	case "find_user":
		return m.slackFindUser(ctx, r, secret, args)
	}
	raw, err := invokeREST(m, ctx, r, secret, tool, args, capture...)
	if err != nil {
		return nil, err
	}
	return m.slackNamed(ctx, r, secret, tool.Name, raw), nil
}

func slackQuery(args map[string]any) map[string]any {
	q, _ := args["query"].(map[string]any)
	return q
}

var slackUserIDPattern = lazyre.New(`^[UW][A-Z0-9]+$`)

func (m *Manager) slackGetUser(ctx context.Context, r *record, secret string, args map[string]any) ([]byte, error) {
	id := strings.TrimSpace(asString(slackQuery(args)["user"]))
	// A mention as it appears in message text is accepted too.
	if match := slackMention.FindStringSubmatch(id); match != nil {
		id = match[1]
	}
	if !slackUserIDPattern.MatchString(id) {
		return nil, callRefused("Pass a Slack user id (U…), as in a message's user field; find_user looks someone up by name")
	}
	if person, known := m.slackNames.lookup(r.Account.ID, id); known && person != nil {
		return json.Marshal(person)
	}
	person, err := m.slackUser(ctx, r, secret, id)
	if err != nil {
		return nil, err
	}
	if person == nil {
		return nil, callRefused("Slack has no name for that user")
	}
	return json.Marshal(person)
}

func (m *Manager) slackFindUser(ctx context.Context, r *record, secret string, args map[string]any) ([]byte, error) {
	query := slackQuery(args)
	needle := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(asString(query["name"])), "@")))
	if needle == "" {
		return nil, callRefused("Pass name: part of a person's display name, full name or handle")
	}
	limit := 20
	if n, ok := query["limit"].(float64); ok && n >= 1 {
		limit = int(n)
	}
	if !m.slackNames.directoryFresh(r.Account.ID) {
		ctx2, cancel := slackNamesContext(ctx)
		err := m.slackLoadDirectory(ctx2, r, secret)
		cancel()
		if err != nil && len(m.slackNames.all(r.Account.ID)) == 0 {
			return nil, err
		}
	}
	var found []*slackPerson
	for _, p := range m.slackNames.all(r.Account.ID) {
		for _, field := range []string{p.DisplayName, p.RealName, p.Handle} {
			if strings.Contains(strings.ToLower(field), needle) {
				found = append(found, p)
				break
			}
		}
	}
	sort.Slice(found, func(i, j int) bool {
		if found[i].Deleted != found[j].Deleted {
			return !found[i].Deleted
		}
		return strings.ToLower(found[i].Name) < strings.ToLower(found[j].Name)
	})
	truncated := len(found) > limit
	if truncated {
		found = found[:limit]
	}
	if found == nil {
		found = []*slackPerson{}
	}
	return json.Marshal(map[string]any{"users": found, "truncated": truncated})
}
