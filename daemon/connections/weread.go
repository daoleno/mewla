package connections

// WeRead (微信读书) through Tencent's gateway for agents, as its official skill
// documents it (https://github.com/Tencent/WeChatReading, version 1.0.7): every
// call is one POST whose flat JSON names the API (api_name) and the skill
// version, with the person's own key as the Bearer token.
//
// What the driver adds over a plain POST: one tool per question rather than per
// call (a book's highlights and thoughts under their chapter names), pages for
// lists the gateway returns whole (the shelf, a table of contents), and
// pictures, rich-text copies and version notices left out of what a model reads.
// A list whose shape is not the documented one is passed on as it came, so a
// change at WeRead reads as more text, never as an empty shelf.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"path"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

const (
	wereadAPI     = "https://i.weread.qq.com"
	wereadGateway = "/api/agent/gateway"
	// WeReadKeyURL is WeRead's own page where a person signs in by scanning
	// and copies (or resets) their key.
	WeReadKeyURL = "https://weread.qq.com/r/weread-skills"
	// The documented version these tools were written against. WeRead answers
	// an older one in full and attaches a notice (upgrade_info); see wereadCall.
	wereadSkillVersion = "1.0.7"
	// The shelf comes whole, so a call may read far more than it passes on.
	wereadMaxResponse = 16 << 20
)

// wereadKeyError is a key WeRead no longer takes: reset on its page, or
// expired. It is errAuth to the account's status, in words that say the fix.
type wereadKeyError struct{}

func (wereadKeyError) Error() string {
	return "WeRead no longer accepts this key (reset or expired). Copy the current one at " + WeReadKeyURL + " and paste it in Extensions, WeRead"
}
func (wereadKeyError) Unwrap() error { return errAuth }

var (
	wereadVersionPattern = regexp.MustCompile(`^\d{1,4}\.\d{1,4}\.\d{1,4}$`)
	wereadUpgradeNoted   sync.Once
)

// wereadCall calls one gateway API with the reviewed version. Should WeRead one
// day refuse an old version instead of only noting it, a read is asked once
// more as the version the refusal names; a write is never sent twice.
func (m *Manager) wereadCall(ctx context.Context, r *record, secret, api string, params map[string]any) (map[string]any, error) {
	out, latest, err := m.wereadPost(ctx, r, secret, api, params, wereadSkillVersion)
	if err != nil && api != "/file/import" && latest != "" && latest != wereadSkillVersion {
		out, _, err = m.wereadPost(ctx, r, secret, api, params, latest)
	}
	return out, err
}

func (m *Manager) wereadPost(ctx context.Context, r *record, secret, api string, params map[string]any, version string) (out map[string]any, latest string, err error) {
	// The gateway reads parameters at the top level only.
	body := map[string]any{}
	for k, v := range params {
		body[k] = v
	}
	body["api_name"], body["skill_version"] = api, version
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, "", errors.New("invalid request")
	}
	answer, err := m.requestLimited(ctx, r, wereadMaxResponse, r.Account.Endpoint, secret, "POST", wereadGateway, bytes.NewReader(raw))
	if errors.Is(err, errAuth) {
		return nil, "", wereadKeyError{}
	}
	if err != nil {
		return nil, "", err
	}
	decoder := json.NewDecoder(bytes.NewReader(answer))
	decoder.UseNumber()
	if decoder.Decode(&out) != nil || out == nil {
		return nil, "", errors.New("WeRead answered with something that is not JSON")
	}
	if notice, ok := out["upgrade_info"]; ok {
		// Its message tells an agent to download and install a newer skill:
		// that is for Mewla, not for whoever reads this answer.
		delete(out, "upgrade_info")
		if v := wText(wMap(notice), "latest_version"); wereadVersionPattern.MatchString(v) {
			latest = v
			wereadUpgradeNoted.Do(func() {
				logger.Info("WeRead offers a newer skill version", slog.String("latest", v), slog.String("sent", version))
			})
		}
	}
	code, _ := wInt(out["errcode"])
	switch code {
	case 0:
		return out, latest, nil
	case -2010, -2012, -2013:
		return nil, "", wereadKeyError{}
	}
	message := cutRunes(redactText(wText(out, "errmsg"), secret), 200)
	return nil, latest, requestError{"WeRead refused the call: " + message + " (errcode " + strconv.FormatInt(code, 10) + ")"}
}

// wereadWho is the signed-in person: the stable user id and the name to show.
func (m *Manager) wereadWho(ctx context.Context, r *record, secret string) (subject, name string, err error) {
	user, err := m.wereadCall(ctx, r, secret, "/user", nil)
	if err != nil {
		return "", "", err
	}
	if id, ok := user["userVid"]; ok {
		subject = wString(id)
	}
	name = strings.TrimSpace(wText(user, "name"))
	if subject == "" {
		return "", "", errors.New("WeRead did not say whose key this is")
	}
	if name == "" {
		name = "WeRead " + subject
	}
	return subject, name, nil
}

// wereadCredential takes the key as pasted: alone, or inside the line WeRead's
// instructions show (export WEREAD_API_KEY=wrk-…). Anything else is refused
// here, so a wrong paste (another service's secret) is never sent to WeRead.
var wereadKeyPattern = regexp.MustCompile(`wrk-[A-Za-z0-9._~+/=-]+`)

func wereadCredential(pasted string) (string, error) {
	if key := wereadKeyPattern.FindString(pasted); key != "" && len(key) <= 4096 {
		return key, nil
	}
	return "", errors.New("A WeRead key starts with wrk-. Copy it at " + WeReadKeyURL)
}

// addWeRead tries the key with a real read, then saves it: on the account that
// already belongs to the same person (a new key after a reset keeps the card,
// its name and its tool choices), else on a new one.
func addWeRead(m *Manager, ctx context.Context, in *Input) (Response, error) {
	key, err := wereadCredential(in.Credential)
	if err != nil {
		return Response{}, err
	}
	probe := &record{Account: Account{ID: uuid.NewString(), Integration: "weread", Endpoint: lookup("weread").Endpoint}}
	subject, name, err := m.wereadWho(ctx, probe, key)
	if errors.Is(err, errAuth) {
		return Response{}, errors.New("WeRead did not accept this key. Copy the current one at " + WeReadKeyURL)
	}
	if err != nil {
		return Response{}, err
	}
	if strings.Contains(subject+name, key) {
		return Response{}, errors.New("service echoed credential in account metadata")
	}

	var r *record
	ids := make([]string, 0, len(m.records))
	for id := range m.records {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		other := m.records[id]
		if other.Account.Integration != "weread" || other.Subject != subject {
			continue
		}
		if r == nil || r.Account.Status == "disconnected" {
			r = other
		}
	}
	added := r == nil
	var before record
	if added {
		if len(m.records) >= 50 {
			return Response{}, errors.New("maximum of 50 accounts reached")
		}
		r = probe
		r.Subject, r.Grants = subject, map[string]string{}
		r.Account.History = []Event{}
		r.Account.Name = m.wereadAccountName(strings.TrimSpace(in.Name), name)
	} else {
		before = r.detached()
	}
	restored := !added && r.Account.Status == "disconnected"

	// A new tool starts allowed when it reads; one the account had keeps the
	// person's choice.
	had := map[string]bool{}
	if !restored {
		for _, t := range r.Account.Tools {
			had[t.Name] = true
		}
	}
	grants := map[string]string{}
	tools := wereadTools()
	for _, t := range tools {
		_, allowed := r.Grants[t.Name]
		if had[t.Name] && allowed || !had[t.Name] && t.Read {
			grants[t.Name] = fingerprint(t)
		}
	}
	now := time.Now().UTC()
	r.Grants, r.Updates = grants, nil
	r.Account.Tools, r.Account.Identity = tools, name
	r.Account.Endpoint = probe.Account.Endpoint
	r.Account.Enabled, r.Account.Status, r.Account.StatusReason = true, "connected", ""
	r.Account.CredentialRemovalPending = false
	r.Account.VerifiedAt = &now

	ref := "integration:" + r.Account.ID
	previous, hadSecret, err := m.vault.Get(ref)
	if err != nil {
		hadSecret = false
	}
	undo := func() {
		if added {
			delete(m.records, r.Account.ID)
		} else {
			*r = before
		}
		if hadSecret {
			_ = m.vault.Set(ref, previous)
		} else {
			_ = m.vault.Delete(ref)
		}
	}
	if err := m.vault.Set(ref, key); err != nil {
		undo()
		return Response{}, errors.New("credential could not be stored")
	}
	m.records[r.Account.ID] = r
	if err := m.save(); err != nil {
		undo()
		return Response{}, err
	}
	a := m.projection(r)
	return Response{Account: &a}, nil
}

// wereadAccountName is the given name or the person's nickname, told apart
// from another WeRead account of the same name.
func (m *Manager) wereadAccountName(given, nickname string) string {
	base := given
	if base == "" {
		base = nickname
	}
	base = cutText(base, 70)
	taken := func(name string) bool {
		for _, r := range m.records {
			if r.Account.Integration == "weread" && r.Account.Status != "disconnected" && r.Account.Name == name {
				return true
			}
		}
		return false
	}
	name := base
	for n := 2; taken(name); n++ {
		name = base + " " + strconv.Itoa(n)
	}
	return name
}

func discoverWeRead(m *Manager, ctx context.Context, r *record, secret string) ([]Tool, error) {
	_, name, err := m.wereadWho(ctx, r, secret)
	if err != nil {
		return nil, err
	}
	r.Account.Identity = name
	return wereadTools(), nil
}

// ---- tools ----

// wereadTool is one reviewed tool: its definition and how it answers.
type wereadTool struct {
	name, api, description string
	write                  bool
	params                 map[string]any
	required               []string
	run                    func(c wereadRun, args map[string]any) (any, error)
}

// wereadRun is one tool call's way to the gateway.
type wereadRun struct {
	call func(api string, params map[string]any) (map[string]any, error)
}

func wStr(max int) map[string]any {
	return map[string]any{"type": "string", "minLength": 1, "maxLength": max}
}
func wInteger(min, max int) map[string]any {
	s := map[string]any{"type": "integer", "minimum": min}
	if max > 0 {
		s["maximum"] = max
	}
	return s
}
func wEnum(values ...string) map[string]any {
	return map[string]any{"type": "string", "enum": values}
}

var wereadSearchScopes = map[string]int{
	"books": 10, "all": 0, "web_novels": 16, "audiobooks": 14, "authors": 6,
	"full_text": 12, "booklists": 13, "official_accounts": 2, "articles": 4,
}

var wereadReviewFilters = map[string]int{"all": 0, "recommended": 1, "negative": 2, "latest": 3, "neutral": 4}

func wereadCatalog() []wereadTool {
	bookID := wStr(64)
	// WeRead asks agents to say what the person asked (its search and
	// recommendations record it).
	question := wStr(1000)
	contextNote := " context is the person's own question, plus only what is needed to understand it; never credentials."
	return []wereadTool{
		{
			name: "get_reading_now", api: "/shelf/sync",
			description: "What the person is reading in WeRead now: the books and audiobooks read most recently, each book with progress (percent 0-100; 1 means 1%, only 100 is finished), total reading time (seconds), last read (unix seconds) and links",
			params:      map[string]any{"limit": wInteger(1, 10)},
			run:         wereadReadingNow,
		},
		{
			name: "get_shelf", api: "/shelf/sync",
			description: "The WeRead bookshelf, most recently read first, with counts. Books and audiobooks (albums) are separate lists, both paged by offset and limit (default 50); pass next_offset for more. query filters by title or author. finishReading 1 means finished; times are unix seconds",
			params:      map[string]any{"query": wStr(200), "offset": wInteger(0, 0), "limit": wInteger(1, 200)},
			run:         wereadShelf,
		},
		{
			name: "search_books", api: "/store/search",
			description: "Search the WeRead store for books by title, author or subject, and find the book_id other tools need. type defaults to books (ebooks); all returns grouped results; full_text searches inside books. has_more with next_offset pages. Rating is 0-100, price is in fen." + contextNote,
			params: map[string]any{"keyword": wStr(200), "context": question,
				"type":  wEnum("books", "all", "web_novels", "audiobooks", "authors", "full_text", "booklists", "official_accounts", "articles"),
				"limit": wInteger(1, 50), "offset": wInteger(0, 0)},
			required: []string{"keyword", "context"},
			run:      wereadSearch,
		},
		{
			name: "get_book", api: "/book/info",
			description: "One book: title, author, introduction, publisher, ISBN, word count, rating (0-100), links, and the person's progress in it (percent 0-100, reading time in seconds, times in unix seconds)",
			params:      map[string]any{"book_id": bookID}, required: []string{"book_id"},
			run: wereadBook,
		},
		{
			name: "get_book_chapters", api: "/book/chapterinfo",
			description: "A book's table of contents: chapterUid, title, level and word count, paged by offset and limit (default 200)",
			params:      map[string]any{"book_id": bookID, "offset": wInteger(0, 0), "limit": wInteger(1, 500)}, required: []string{"book_id"},
			run: wereadChapters,
		},
		{
			name: "get_book_notes", api: "/book/bookmarklist",
			description: "Everything the person underlined (highlighted) and wrote in one book: highlights with their thoughts, and their own reviews, grouped by chapter name in reading order. created is unix seconds. Paged by offset and limit (default 100); pass next_offset for more. Bookmarks are only counted, not exported",
			params:      map[string]any{"book_id": bookID, "offset": wInteger(0, 0), "limit": wInteger(1, 300)}, required: []string{"book_id"},
			run: wereadNotes,
		},
		{
			name: "list_notebooks", api: "/user/notebooks",
			description: "Which books the person has highlights, thoughts or bookmarks in, most recently noted first, with the count of each and the totals. Start here for notes across books. Pass next_cursor as cursor for more (default 20 a page)",
			params:      map[string]any{"limit": wInteger(1, 100), "cursor": wInteger(0, 0)},
			run:         wereadNotebooks,
		},
		{
			name: "get_reading_stats", api: "/readdata/detail",
			description: "How much the person read: total time, days, daily or monthly buckets, most read books, preferred categories and authors, books read and finished. All durations are seconds. period is weekly, monthly (default), annually or overall; base_time (unix seconds) picks an earlier week, month or year; there are no other date ranges, so add periods up",
			params:      map[string]any{"period": wEnum("weekly", "monthly", "annually", "overall"), "base_time": wInteger(0, 0)},
			run:         wereadStats,
		},
		{
			name: "get_book_reading_history", api: "/book/readinfo",
			description: "When the person read one book: start and finish dates, total days and time, and each day's time (readDate unix seconds, readTime seconds), newest first, paged by offset and limit (default 120 days). Missing fields mean unknown, not zero",
			params:      map[string]any{"book_id": bookID, "offset": wInteger(0, 0), "limit": wInteger(1, 366)}, required: []string{"book_id"},
			run: wereadHistory,
		},
		{
			name: "get_popular_highlights", api: "/book/bestbookmarks",
			description: "The 20 passages most readers underlined in a book, or in one chapter (chapter_uid from get_book_chapters), with how many underlined each",
			params:      map[string]any{"book_id": bookID, "chapter_uid": wInteger(0, 0)}, required: []string{"book_id"},
			run: wereadPopular,
		},
		{
			name: "get_book_reviews", api: "/review/list",
			description: "Other readers' public reviews of a book. filter: all, recommended, negative, neutral or latest. star is 20-100 (20 a star); createTime unix seconds. At most 100 reviews: pass next_offset and synckey for more",
			params: map[string]any{"book_id": bookID, "filter": wEnum("all", "recommended", "negative", "latest", "neutral"),
				"limit": wInteger(1, 20), "offset": wInteger(0, 99), "synckey": wInteger(0, 0)},
			required: []string{"book_id"},
			run:      wereadReviews,
		},
		{
			name: "get_thought", api: "/review/single",
			description: "One thought or review by review_id, with its comments",
			params:      map[string]any{"review_id": wStr(128), "comments": wInteger(0, 50)}, required: []string{"review_id"},
			run: func(c wereadRun, args map[string]any) (any, error) {
				params := map[string]any{"reviewId": args["review_id"]}
				wCopy(params, "commentsCount", args, "comments")
				out, err := c.call("/review/single", params)
				return wSlim(out, 0), err
			},
		},
		{
			name: "get_friends_reading", api: "/discover/interact/type3",
			description: "What the person's WeRead friends are reading lately, newest first (updateTime unix seconds). Only friends visible to them. Pass nextMaxIdx as cursor while hasMore is 1",
			params:      map[string]any{"limit": wInteger(1, 50), "cursor": wInteger(0, 0)},
			run: func(c wereadRun, args map[string]any) (any, error) {
				params := map[string]any{}
				wCopy(params, "count", args, "limit")
				wCopy(params, "maxIdx", args, "cursor")
				out, err := c.call("/discover/interact/type3", params)
				// score is not a book rating, showUsers not a reader count.
				return wSlim(out, 160, "score", "showUsers"), err
			},
		},
		{
			name: "recommend_books", api: "/book/recommend",
			description: "Books WeRead recommends to this person from their reading, with why. Pass next_offset for more." + contextNote,
			params:      map[string]any{"context": question, "limit": wInteger(1, 30), "offset": wInteger(0, 0)},
			required:    []string{"context"},
			run: func(c wereadRun, args map[string]any) (any, error) {
				params := map[string]any{"context": args["context"]}
				wCopy(params, "count", args, "limit")
				wCopy(params, "maxIdx", args, "offset")
				out, err := c.call("/book/recommend", params)
				if err != nil {
					return nil, err
				}
				wNextFrom(out, wList(out, "books"), "searchIdx", nil)
				return wSlim(out, 160), nil
			},
		},
		{
			name: "find_similar_books", api: "/book/similar",
			description: "Books like one book (default 12). For more, pass next_offset and the returned sessionId as session_id." + contextNote,
			params:      map[string]any{"book_id": bookID, "context": question, "limit": wInteger(1, 30), "offset": wInteger(0, 0), "session_id": wStr(256)},
			required:    []string{"book_id", "context"},
			run: func(c wereadRun, args map[string]any) (any, error) {
				// The gateway needs both, even on the first page.
				params := map[string]any{"bookId": args["book_id"], "context": args["context"], "count": 12, "maxIdx": 0}
				wCopy(params, "count", args, "limit")
				wCopy(params, "maxIdx", args, "offset")
				wCopy(params, "sessionId", args, "session_id")
				out, err := c.call("/book/similar", params)
				if err != nil {
					return nil, err
				}
				wNextFrom(out, wList(wMap(out["booksimilar"]), "books"), "idx", nil)
				return wSlim(out, 160), nil
			},
		},
		{
			name: "get_album", api: "/album/info",
			description: "An audiobook or album (album_id from get_shelf): its details and the person's listening (listenTime seconds; trackProgress is the last track's percent, not the album's)",
			params:      map[string]any{"album_id": wStr(64)}, required: []string{"album_id"},
			run: func(c wereadRun, args map[string]any) (any, error) {
				out, err := c.call("/album/info", map[string]any{"albumId": args["album_id"]})
				return wSlim(out, 300), err
			},
		},
		{
			name: "get_profile", api: "/user",
			description: "The person's own WeRead nickname, user id and signature",
			run: func(c wereadRun, _ map[string]any) (any, error) {
				out, err := c.call("/user", nil)
				return wSlim(out, 0), err
			},
		},
		{
			name: "import_document", api: "/file/import", write: true,
			description: "Put an HTML or Markdown document on the person's WeRead shelf to read there. content is the whole file, file_name its name ending .html, .md or .markdown (the rest becomes the title). status 0: added; 3: already there; 1: Markdown submitted, not yet confirmed; 2: failed. Every call makes a new upload: never call again to check, look for bookId with get_shelf",
			params:      map[string]any{"file_name": wStr(200), "content": map[string]any{"type": "string", "minLength": 1}},
			required:    []string{"file_name", "content"},
			run:         wereadImport,
		},
	}
}

func wereadTools() []Tool {
	out := []Tool{}
	for _, t := range wereadCatalog() {
		params := t.params
		if params == nil {
			params = map[string]any{}
		}
		schema, _ := json.Marshal(object(params, t.required...))
		out = append(out, Tool{Name: t.name, Description: t.description, InputSchema: schema, Method: "POST", Path: t.api, Read: !t.write})
	}
	return out
}

func invokeWeRead(m *Manager, ctx context.Context, r *record, secret string, tool Tool, args map[string]any, _ ...*http.Header) ([]byte, error) {
	reviewed := wereadTools()
	i := slices.IndexFunc(reviewed, func(t Tool) bool { return t.Name == tool.Name })
	if i < 0 || fingerprint(reviewed[i]) != fingerprint(tool) {
		return nil, errors.New("tool definition changed; refresh this account, then confirm the update in Extensions")
	}
	run := wereadRun{call: func(api string, params map[string]any) (map[string]any, error) {
		return m.wereadCall(ctx, r, secret, api, params)
	}}
	result, err := wereadCatalog()[i].run(run, args)
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false) // links keep their &
	if err := encoder.Encode(result); err != nil {
		return nil, errors.New("WeRead answer could not be written")
	}
	return bytes.TrimSpace(out.Bytes()), nil
}

// invokeWeReadAccount runs a WeRead call outside the manager lock: one answer
// can take many requests (a book's notes, what is being read), and no other
// plugin waits for them.
func (m *Manager) invokeWeReadAccount(parent context.Context, q Request) (Response, bool, error) {
	m.mu.Lock()
	r, ok := m.records[q.ID]
	if !ok || m.isPending(q.ID) || r.Account.Integration != "weread" {
		m.mu.Unlock()
		return Response{}, false, nil
	}
	ref := "integration:" + r.Account.ID
	tool, args, err := checkInvoke(r, q)
	secret := ""
	if err == nil {
		secret, err = m.accountToken(parent, r)
	}
	snapshot := r.detached()
	m.mu.Unlock()
	if err != nil {
		return Response{}, true, err
	}

	ctx, cancel := context.WithTimeout(parent, 20*time.Second)
	defer cancel()
	var result []byte
	if secret == "" {
		err = wereadKeyError{}
	} else {
		result, err = invokeWeRead(m, ctx, &snapshot, secret, tool, args)
	}
	if ctx.Err() != nil {
		err = safeError(ctx.Err())
	}
	if err == nil && len(result) > MaxResultBytes {
		err = errors.New("integration result exceeds 1 MiB; request a smaller page")
	}
	if err == nil {
		result = redactValues(result, []string{secret})
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	// The account may have been disconnected, or given a new key, meanwhile:
	// what the old call found says nothing about it then.
	if r, ok = m.records[q.ID]; ok && r.Account.Status != "disconnected" {
		if current, _, vaultErr := m.vault.Get(ref); vaultErr == nil && current == secret {
			if err == nil {
				recordSuccess(r)
				now := time.Now().UTC()
				r.Account.VerifiedAt = &now
			} else {
				recordFailure(r, err)
			}
		}
		m.event(r, q.Tool, err)
		if saveErr := m.save(); saveErr != nil {
			return Response{}, true, errors.New("call finished but history could not be saved; inspect before retrying")
		}
	}
	if err != nil {
		return Response{}, true, err
	}
	return Response{Result: result}, true, nil
}

func wereadSearch(c wereadRun, args map[string]any) (any, error) {
	kind, _ := args["type"].(string)
	scope, ok := wereadSearchScopes[kind]
	if !ok {
		scope = wereadSearchScopes["books"]
	}
	params := map[string]any{"keyword": args["keyword"], "context": args["context"], "scope": scope}
	wCopy(params, "count", args, "limit")
	wCopy(params, "maxIdx", args, "offset")
	out, err := c.call("/store/search", params)
	if err != nil {
		return nil, err
	}
	var found []any
	for _, group := range wList(out, "results") {
		found = append(found, wList(wMap(group), "books")...)
	}
	wNextFrom(out, found, "searchIdx", out["hasMore"])
	return wSlim(out, 160), nil
}

// wNextFrom names the offset of the next page: the last item's own index,
// unless the answer says nothing more follows.
func wNextFrom(out map[string]any, items []any, key string, hasMore any) {
	if more, ok := wInt(hasMore); ok && more == 0 || len(items) == 0 {
		return
	}
	if idx, ok := wMap(items[len(items)-1])[key]; ok {
		out["next_offset"] = idx
	}
}

// wereadShelfLists are the shelf's books and audiobooks, most recent first.
func wereadShelfLists(out map[string]any) (books, albums []any) {
	books, albums = slices.Clone(wList(out, "books")), slices.Clone(wList(out, "albums"))
	sort.SliceStable(books, func(i, j int) bool {
		return wNumber(wMap(books[i])["readUpdateTime"]) > wNumber(wMap(books[j])["readUpdateTime"])
	})
	listened := func(a any) int64 {
		return wNumber(wMap(wMap(a)["albumInfoExtra"])["lectureReadUpdateTime"])
	}
	sort.SliceStable(albums, func(i, j int) bool { return listened(albums[i]) > listened(albums[j]) })
	return books, albums
}

var wereadBookFields = []string{"bookId", "title", "author", "category", "readUpdateTime", "finishReading", "isTop", "secret", "readerLink", "deepLink"}

func wereadAlbum(a any) map[string]any {
	info, extra := wMap(wMap(a)["albumInfo"]), wMap(wMap(a)["albumInfoExtra"])
	out := wPick(info, "albumId", "name", "authorName", "trackCount", "finishStatus")
	for _, key := range []string{"lectureReadUpdateTime", "secret", "isTop"} {
		wCopy(out, key, extra, key)
	}
	return out
}

func wereadShelf(c wereadRun, args map[string]any) (any, error) {
	out, err := c.call("/shelf/sync", nil)
	if err != nil {
		return nil, err
	}
	if _, ok := out["books"].([]any); !ok {
		return wSlim(out, 100), nil
	}
	books, albums := wereadShelfLists(out)
	mp := 0
	if !wEmpty(out["mp"]) {
		mp = 1
	}
	answer := map[string]any{
		// WeRead's own count of a shelf: books, audiobooks and the one
		// article collection.
		"total_entries": len(books) + len(albums) + mp, "books_total": len(books), "albums_total": len(albums), "article_collection": mp == 1,
	}
	if query, _ := args["query"].(string); query != "" {
		query = strings.ToLower(query)
		matches := func(values ...string) bool {
			return strings.Contains(strings.ToLower(strings.Join(values, " ")), query)
		}
		books = slices.DeleteFunc(books, func(b any) bool { return !matches(wText(wMap(b), "title"), wText(wMap(b), "author")) })
		albums = slices.DeleteFunc(albums, func(a any) bool {
			info := wMap(wMap(a)["albumInfo"])
			return !matches(wText(info, "name"), wText(info, "authorName"))
		})
		answer["books_matched"], answer["albums_matched"] = len(books), len(albums)
	}
	offset, limit := wArg(args, "offset", 0), wArg(args, "limit", 50)
	page := []any{}
	for _, b := range wPage(books, offset, limit) {
		page = append(page, wPick(wMap(b), wereadBookFields...))
	}
	listened := []any{}
	for _, a := range wPage(albums, offset, limit) {
		listened = append(listened, wereadAlbum(a))
	}
	answer["books"], answer["albums"] = page, listened
	if offset+limit < max(len(books), len(albums)) {
		answer["next_offset"] = offset + limit
	}
	return answer, nil
}

func wereadReadingNow(c wereadRun, args map[string]any) (any, error) {
	out, err := c.call("/shelf/sync", nil)
	if err != nil {
		return nil, err
	}
	if _, ok := out["books"].([]any); !ok {
		return wSlim(out, 100), nil
	}
	books, albums := wereadShelfLists(out)
	books = wPage(books, 0, wArg(args, "limit", 5))
	page := make([]any, len(books))
	var wait sync.WaitGroup
	for i, b := range books {
		book := wPick(wMap(b), wereadBookFields...)
		page[i] = book
		wait.Add(1)
		go func() {
			defer wait.Done()
			progress, err := c.call("/book/getprogress", map[string]any{"bookId": book["bookId"]})
			if err != nil {
				book["progress_error"] = err.Error()
				return
			}
			mine := wMap(progress["book"])
			for _, key := range []string{"progress", "recordReadingTime", "updateTime", "finishTime"} {
				wCopy(book, key, mine, key)
			}
		}()
	}
	wait.Wait()
	listened := []any{}
	for _, a := range wPage(albums, 0, 3) {
		if wNumber(wMap(wMap(a)["albumInfoExtra"])["lectureReadUpdateTime"]) > 0 {
			listened = append(listened, wereadAlbum(a))
		}
	}
	return map[string]any{"reading": page, "listening": listened}, nil
}

func wereadBook(c wereadRun, args map[string]any) (any, error) {
	params := map[string]any{"bookId": args["book_id"]}
	info, err := c.call("/book/info", params)
	if err != nil {
		return nil, err
	}
	answer := map[string]any{"book": wSlim(info, 2000)}
	progress, err := c.call("/book/getprogress", params)
	switch {
	case errors.Is(err, errAuth):
		return nil, err
	case err != nil:
		answer["my_progress_error"] = err.Error()
	default:
		answer["my_progress"] = wSlim(progress["book"], 0)
	}
	return answer, nil
}

func wereadChapters(c wereadRun, args map[string]any) (any, error) {
	out, err := c.call("/book/chapterinfo", map[string]any{"bookId": args["book_id"]})
	if err != nil {
		return nil, err
	}
	chapters, ok := out["chapters"].([]any)
	if !ok {
		return wSlim(out, 0), nil
	}
	offset, limit := wArg(args, "offset", 0), wArg(args, "limit", 200)
	page := []any{}
	for _, chapter := range wPage(chapters, offset, limit) {
		page = append(page, wPick(wMap(chapter), "chapterUid", "chapterIdx", "title", "level", "wordCount", "price", "paid"))
	}
	answer := map[string]any{"bookId": args["book_id"], "total": len(chapters), "chapters": page}
	if offset+limit < len(chapters) {
		answer["next_offset"] = offset + limit
	}
	return answer, nil
}

// wereadNote is one highlight, thought or review, placed in its chapter.
type wereadNote struct {
	chapter  string
	uid      any // chapterUid as WeRead sent it
	start    int64
	created  int64
	rangeKey string
	fields   map[string]any
}

// wereadMyReviewPages bounds how far one call follows a book's thoughts.
const wereadMyReviewPages = 20

func wereadNotes(c wereadRun, args map[string]any) (any, error) {
	bookID := args["book_id"]
	marks, err := c.call("/book/bookmarklist", map[string]any{"bookId": bookID})
	if err != nil {
		return nil, err
	}
	var reviews []any
	var mine map[string]any
	cursor, unfinished := int64(0), false
	for page := 0; ; page++ {
		// This API spells it bookid.
		params := map[string]any{"bookid": bookID, "count": 100}
		if cursor != 0 {
			params["synckey"] = cursor
		}
		if mine, err = c.call("/review/list/mine", params); err != nil {
			return nil, err
		}
		reviews = append(reviews, wList(mine, "reviews")...)
		more, next := wNumber(mine["hasMore"]) == 1, wNumber(mine["synckey"])
		if !more {
			break
		}
		if next == 0 || next == cursor || page+1 == wereadMyReviewPages {
			unfinished = true
			break
		}
		cursor = next
	}
	highlights, knownMarks := marks["updated"].([]any)
	_, knownReviews := mine["reviews"]
	if !knownMarks && marks["chapters"] == nil && marks["book"] == nil || !knownReviews && mine["totalCount"] == nil {
		return map[string]any{"highlights": wSlim(marks, 0), "thoughts": wSlim(mine, 0)}, nil
	}

	type chapter struct {
		idx   int64
		title string
	}
	chapters := map[string]chapter{}
	for _, item := range wList(marks, "chapters") {
		c := wMap(item)
		chapters[wString(c["chapterUid"])] = chapter{wNumber(c["chapterIdx"]), wText(c, "title")}
	}
	start := func(rangeText string) int64 {
		from, _, _ := strings.Cut(rangeText, "-")
		n, _ := strconv.ParseInt(from, 10, 64)
		return n
	}
	notes := []*wereadNote{}
	byRange := map[string]*wereadNote{}
	for _, item := range highlights {
		h := wMap(item)
		n := &wereadNote{chapter: wString(h["chapterUid"]), uid: h["chapterUid"], start: start(wText(h, "range")), created: wNumber(h["createTime"]),
			fields: map[string]any{"highlight": h["markText"], "created": h["createTime"], "range": h["range"]}}
		notes = append(notes, n)
		if r := wText(h, "range"); r != "" {
			byRange[n.chapter+"/"+r] = n
		}
	}
	for _, item := range reviews {
		review := wMap(wMap(item)["review"])
		if review == nil {
			review = wMap(item)
		}
		uid := wString(review["chapterUid"])
		rangeText := wText(review, "range")
		thought := wPick(review, "reviewId", "content", "createTime")
		if star, ok := wInt(review["star"]); ok && star >= 0 {
			thought["star"] = star
		}
		// A thought on a highlighted passage sits with its highlight.
		if h := byRange[uid+"/"+rangeText]; h != nil && rangeText != "" {
			list, _ := h.fields["thoughts"].([]any)
			h.fields["thoughts"] = append(list, thought)
			continue
		}
		wCopy(thought, "quote", review, "abstract")
		if _, known := chapters[uid]; !known && uid != "" {
			chapters[uid] = chapter{wNumber(review["chapterIdx"]), wText(review, "chapterName")}
		}
		notes = append(notes, &wereadNote{chapter: uid, uid: review["chapterUid"], start: start(rangeText), created: wNumber(review["createTime"]), fields: thought})
	}
	// Reading order: whole-book reviews first, then chapter by chapter.
	sort.SliceStable(notes, func(i, j int) bool {
		a, b := notes[i], notes[j]
		if x, y := chapters[a.chapter].idx, chapters[b.chapter].idx; x != y {
			return x < y
		}
		if a.chapter != b.chapter {
			return a.chapter < b.chapter
		}
		if a.start != b.start {
			return a.start < b.start
		}
		return a.created < b.created
	})

	offset, limit := wArg(args, "offset", 0), wArg(args, "limit", 100)
	grouped := []map[string]any{}
	last := ""
	for i := offset; i < len(notes) && i < offset+limit; i++ {
		n := notes[i]
		if len(grouped) == 0 || n.chapter != last {
			group := map[string]any{"chapter": "Whole book", "notes": []any{}}
			if n.chapter != "" && n.chapter != "0" {
				group["chapter"], group["chapterUid"] = chapters[n.chapter].title, n.uid
			}
			grouped, last = append(grouped, group), n.chapter
		}
		group := grouped[len(grouped)-1]
		group["notes"] = append(group["notes"].([]any), wSlim(n.fields, 0))
	}
	answer := map[string]any{"bookId": bookID, "total": len(notes), "highlights_total": len(highlights), "chapters": grouped}
	if offset+limit < len(notes) {
		answer["next_offset"] = offset + limit
	}
	if unfinished {
		answer["incomplete"] = "Not every thought could be read."
	}
	// The book's name and links, when WeRead gives them.
	book := wPick(wMap(marks["book"]), "title", "author", "readerLink", "deepLink")
	if info, err := c.call("/book/info", map[string]any{"bookId": bookID}); err == nil {
		for _, key := range []string{"title", "author", "readerLink", "deepLink"} {
			wCopy(book, key, info, key)
		}
	}
	answer["book"] = book
	return answer, nil
}

func wereadNotebooks(c wereadRun, args map[string]any) (any, error) {
	params := map[string]any{"count": wArg(args, "limit", 20)}
	wCopy(params, "lastSort", args, "cursor")
	out, err := c.call("/user/notebooks", params)
	if err != nil {
		return nil, err
	}
	books, ok := out["books"].([]any)
	if !ok {
		return wSlim(out, 100), nil
	}
	page := []any{}
	for _, item := range books {
		n := wMap(item)
		entry := wPick(wMap(n["book"]), "title", "author", "readerLink", "deepLink")
		wCopy(entry, "bookId", n, "bookId")
		// noteCount is WeRead's name for highlights, not for all notes.
		highlights, thoughts, bookmarks := wNumber(n["noteCount"]), wNumber(n["reviewCount"]), wNumber(n["bookmarkCount"])
		entry["highlights"], entry["thoughts"], entry["bookmarks"], entry["notes_total"] = highlights, thoughts, bookmarks, highlights+thoughts+bookmarks
		wCopy(entry, "progress", n, "readingProgress")
		if status, ok := wInt(n["markedStatus"]); ok {
			entry["finished"] = status == 1
		}
		wCopy(entry, "last_noted", n, "sort")
		page = append(page, entry)
	}
	answer := wPick(out, "totalBookCount", "totalNoteCount")
	answer["books"] = page
	if wNumber(out["hasMore"]) == 1 && len(books) > 0 {
		if sort, ok := wMap(books[len(books)-1])["sort"]; ok {
			answer["next_cursor"] = sort
		}
	}
	return answer, nil
}

func wereadStats(c wereadRun, args map[string]any) (any, error) {
	params := map[string]any{}
	wCopy(params, "mode", args, "period")
	wCopy(params, "baseTime", args, "base_time")
	out, err := c.call("/readdata/detail", params)
	if err != nil {
		return nil, err
	}
	// Badges are pictures.
	return wSlim(out, 100, "medals"), nil
}

func wereadHistory(c wereadRun, args map[string]any) (any, error) {
	out, err := c.call("/book/readinfo", map[string]any{"bookId": args["book_id"]})
	if err != nil {
		return nil, err
	}
	detail := wMap(out["readDetail"])
	if days, ok := detail["data"].([]any); ok {
		days = slices.Clone(days)
		sort.SliceStable(days, func(i, j int) bool { return wNumber(wMap(days[i])["readDate"]) > wNumber(wMap(days[j])["readDate"]) })
		offset, limit := wArg(args, "offset", 0), wArg(args, "limit", 120)
		detail["data"] = wPage(days, offset, limit)
		out["days_recorded"] = len(days)
		if offset+limit < len(days) {
			out["next_offset"] = offset + limit
		}
	}
	return wSlim(out, 0), nil
}

func wereadPopular(c wereadRun, args map[string]any) (any, error) {
	params := map[string]any{"bookId": args["book_id"]}
	wCopy(params, "chapterUid", args, "chapter_uid")
	out, err := c.call("/book/bestbookmarks", params)
	if err != nil {
		return nil, err
	}
	items, ok := out["items"].([]any)
	if !ok {
		return wSlim(out, 0), nil
	}
	titles := map[string]any{}
	for _, item := range wList(out, "chapters") {
		titles[wString(wMap(item)["chapterUid"])] = wMap(item)["title"]
	}
	page := []any{}
	for _, item := range items {
		h := wMap(item)
		entry := wPick(h, "chapterUid", "range")
		wCopy(entry, "text", h, "markText")
		wCopy(entry, "readers", h, "totalCount")
		if title, ok := titles[wString(h["chapterUid"])]; ok {
			entry["chapter"] = title
		}
		page = append(page, entry)
	}
	return map[string]any{"bookId": args["book_id"], "highlights": page}, nil
}

func wereadReviews(c wereadRun, args map[string]any) (any, error) {
	filter, _ := args["filter"].(string)
	params := map[string]any{"bookId": args["book_id"], "reviewListType": wereadReviewFilters[filter]}
	wCopy(params, "count", args, "limit")
	wCopy(params, "maxIdx", args, "offset")
	wCopy(params, "synckey", args, "synckey")
	out, err := c.call("/review/list", params)
	if err != nil {
		return nil, err
	}
	items, ok := out["reviews"].([]any)
	if !ok {
		return wSlim(out, 0), nil
	}
	page := []any{}
	for _, item := range items {
		// The list wraps each review twice.
		review := wMap(wMap(wMap(item)["review"])["review"])
		if review == nil {
			page = append(page, wSlim(item, 0))
			continue
		}
		entry := wPick(review, "content", "star", "isFinish", "createTime", "chapterName")
		if text := wText(review, "content"); text != "" {
			entry["content"] = cutRunes(text, 1000)
		}
		wCopy(entry, "reviewId", wMap(wMap(item)["review"]), "reviewId")
		wCopy(entry, "author", wMap(review["author"]), "name")
		page = append(page, entry)
	}
	answer := wPick(out, "reviewsCnt", "recentTotalCnt", "deepVRecommendValue", "friendCommentCount", "synckey")
	answer["reviews"] = page
	wNextFrom(answer, items, "idx", out["reviewsHasMore"])
	return answer, nil
}

func wereadImport(c wereadRun, args map[string]any) (any, error) {
	name, _ := args["file_name"].(string)
	content, _ := args["content"].(string)
	name = path.Base(strings.ReplaceAll(name, `\`, "/"))
	format := ""
	switch strings.ToLower(path.Ext(name)) {
	case ".html":
		format = "html"
	case ".md", ".markdown":
		format = "markdown"
	}
	if format == "" || strings.TrimSpace(strings.TrimSuffix(name, path.Ext(name))) == "" {
		return nil, requestError{"file_name must be a name ending .html, .md or .markdown"}
	}
	if strings.TrimSpace(content) == "" {
		return nil, requestError{"content is empty"}
	}
	out, err := c.call("/file/import", map[string]any{"fileName": name, "format": format, "content": content})
	return wSlim(out, 0), err
}

// ---- reading WeRead's JSON ----

func wMap(v any) map[string]any { m, _ := v.(map[string]any); return m }

func wList(m map[string]any, key string) []any { l, _ := m[key].([]any); return l }

func wText(m map[string]any, key string) string { s, _ := m[key].(string); return s }

// wString is an id as text, whether it came as a number or a string.
func wString(v any) string {
	switch v := v.(type) {
	case string:
		return v
	case json.Number:
		return v.String()
	}
	return ""
}

func wInt(v any) (int64, bool) {
	switch v := v.(type) {
	case json.Number:
		n, err := v.Int64()
		return n, err == nil
	case float64:
		return int64(v), true
	case int:
		return int64(v), true
	case bool:
		if v {
			return 1, true
		}
		return 0, true
	}
	return 0, false
}

func wNumber(v any) int64 { n, _ := wInt(v); return n }

// wArg is a validated integer argument, or its default.
func wArg(args map[string]any, key string, fallback int) int {
	if n, ok := wInt(args[key]); ok {
		return int(n)
	}
	return fallback
}

// wCopy copies from[key] into to[name] when there is one.
func wCopy(to map[string]any, name string, from map[string]any, key string) {
	if v, ok := from[key]; ok && v != nil {
		to[name] = v
	}
}

func wPick(from map[string]any, keys ...string) map[string]any {
	out := map[string]any{}
	for _, key := range keys {
		wCopy(out, key, from, key)
	}
	return out
}

func wEmpty(v any) bool {
	switch v := v.(type) {
	case nil:
		return true
	case map[string]any:
		return len(v) == 0
	case []any:
		return len(v) == 0
	case bool:
		return !v
	case json.Number:
		return v.String() == "0"
	case string:
		return v == ""
	}
	return false
}

func wPage(items []any, offset, limit int) []any {
	if offset >= len(items) {
		return []any{}
	}
	return items[offset:min(len(items), offset+limit)]
}

// wSlim copies an answer without what costs a model its context and tells it
// nothing: pictures and rich-text copies. introLimit shortens introductions;
// drop names more keys to leave out.
func wSlim(v any, introLimit int, drop ...string) any {
	switch v := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(v))
		for key, value := range v {
			switch {
			case key == "cover" || key == "avatar" || key == "htmlContent" || slices.Contains(drop, key):
				continue
			case introLimit > 0 && key == "intro":
				if text, ok := value.(string); ok {
					out[key] = cutRunes(text, introLimit)
					continue
				}
			}
			out[key] = wSlim(value, introLimit, drop...)
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i, value := range v {
			out[i] = wSlim(value, introLimit, drop...)
		}
		return out
	case string:
		return cutRunes(v, 8000)
	}
	return v
}
