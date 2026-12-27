package connections

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

const (
	wereadTestKey  = "wrk-test-not-a-real-key"
	wereadTestKey2 = "wrk-test-after-reset"
)

// wereadFixture is a stand-in for WeRead's gateway, made from the official
// skill's documented requests and answers (version 1.0.7). Its refusal of an
// unknown key is the real gateway's: HTTP 401 with errcode -2013.
type wereadFixture struct {
	mu    sync.Mutex
	key   string
	vid   int64
	calls []map[string]any
	// answers replace an API's documented answer.
	answers map[string]func(params map[string]any) string
}

func newWeReadFixture() *wereadFixture {
	return &wereadFixture{key: wereadTestKey, vid: 424242, answers: map[string]func(map[string]any) string{}}
}

func (f *wereadFixture) RoundTrip(r *http.Request) (*http.Response, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.Method != "POST" || r.URL.String() != "https://i.weread.qq.com/api/agent/gateway" {
		return reply(404, `{}`), nil
	}
	if r.Header.Get("Authorization") != "Bearer "+f.key {
		return reply(401, `{"errcode":-2013,"errlog":"C3xuBZa","errmsg":"鉴权失败"}`), nil
	}
	raw, _ := io.ReadAll(r.Body)
	params := map[string]any{}
	if err := json.Unmarshal(raw, &params); err != nil {
		return reply(400, ``), nil
	}
	f.calls = append(f.calls, params)
	api, _ := params["api_name"].(string)
	if answer := f.answers[api]; answer != nil {
		return reply(200, answer(params)), nil
	}
	if answer, ok := wereadDocumented[api]; ok {
		return reply(200, strings.ReplaceAll(answer, `"$vid"`, itoa(int(f.vid)))), nil
	}
	return reply(200, `{"errcode":-1,"errmsg":"unknown api"}`), nil
}

func (f *wereadFixture) sent(api string) []map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []map[string]any
	for _, call := range f.calls {
		if call["api_name"] == api {
			out = append(out, call)
		}
	}
	return out
}

var wereadDocumented = map[string]string{
	"/user": `{"userVid":"$vid","name":"Lin","avatar":"https://pic.example/a.jpg","signature":""}`,
	"/shelf/sync": `{"books":[
		{"bookId":"100","title":"Older","author":"A","cover":"https://pic.example/1.jpg","readUpdateTime":1000,"finishReading":1,"secret":0,"readerLink":"https://weread.qq.com/web/reader/a?x=1&y=2"},
		{"bookId":"200","title":"Three Body","author":"Liu","cover":"https://pic.example/2.jpg","readUpdateTime":3000,"finishReading":0,"secret":0,"deepLink":"weread://reading?bId=200"},
		{"bookId":"300","title":"Middle","author":"B","readUpdateTime":2000,"secret":1}],
		"albums":[{"albumInfo":{"albumId":"al1","name":"Heard","authorName":"N","cover":"x","trackCount":9,"intro":"long"},"albumInfoExtra":{"lectureReadUpdateTime":2500,"secret":0}}],
		"mp":{"title":"Articles"},"bookCount":3}`,
	"/book/getprogress": `{"bookId":"200","book":{"chapterUid":7,"progress":1,"recordReadingTime":600,"updateTime":3000,"isStartReading":1},"timestamp":3100}`,
	"/book/info":        `{"bookId":"200","title":"Three Body","author":"Liu","cover":"x","intro":"A story","newRating":920,"readerLink":"https://weread.qq.com/web/reader/abc","deepLink":"weread://reading?bId=200"}`,
	"/book/chapterinfo": `{"bookId":"200","chapters":[{"chapterUid":1,"chapterIdx":1,"title":"One","level":1,"wordCount":10,"anchors":[]},{"chapterUid":2,"chapterIdx":2,"title":"Two","level":1,"wordCount":20}]}`,
	"/book/bookmarklist": `{"book":{"bookId":"200","title":"Three Body","author":"Liu","cover":"x"},
		"chapters":[{"chapterUid":2,"chapterIdx":2,"title":"Two"},{"chapterUid":1,"chapterIdx":1,"title":"One"}],
		"updated":[
		{"bookmarkId":"b2","chapterUid":2,"range":"10-20","markText":"second chapter line","createTime":30,"type":1},
		{"bookmarkId":"b1","chapterUid":1,"range":"300-310","markText":"later in one","createTime":20,"type":1},
		{"bookmarkId":"b0","chapterUid":1,"range":"5-9","markText":"early in one","createTime":25,"type":1}]}`,
	"/review/list/mine": `{"reviews":[
		{"review":{"reviewId":"r1","content":"a thought on it","abstract":"early in one","range":"5-9","chapterUid":1,"chapterIdx":1,"createTime":26,"star":-1}},
		{"review":{"reviewId":"r2","content":"the whole book","createTime":40,"star":5}}],"totalCount":2,"hasMore":0,"synckey":5}`,
	"/user/notebooks":          `{"totalBookCount":2,"totalNoteCount":9,"hasMore":1,"books":[{"bookId":"200","book":{"bookId":"200","title":"Three Body","author":"Liu","cover":"x"},"noteCount":3,"reviewCount":2,"bookmarkCount":1,"readingProgress":1,"markedStatus":0,"sort":1778312777}]}`,
	"/store/search":            `{"sid":"s","hasMore":1,"results":[{"title":"Ebooks","scope":17,"books":[{"searchIdx":15,"newRating":900,"bookInfo":{"bookId":"200","title":"Three Body","author":"Liu","cover":"x","intro":"` + strings.Repeat("字", 400) + `"}}]}]}`,
	"/readdata/detail":         `{"baseTime":1,"totalReadTime":3600,"readDays":2,"medals":[{"x":1}],"readLongest":[{"book":{"bookId":"200","title":"Three Body","cover":"x"},"readTime":3000}]}`,
	"/book/readinfo":           `{"showDetail":1,"readingTime":900,"readDetail":{"totalReadDay":3,"data":[{"readDate":1,"readTime":100},{"readDate":3,"readTime":300},{"readDate":2,"readTime":200}]}}`,
	"/book/bestbookmarks":      `{"totalCount":1,"items":[{"bookmarkId":"p","chapterUid":1,"range":"1-2","markText":"popular","totalCount":99,"userVid":1}],"chapters":[{"chapterUid":1,"title":"One"}]}`,
	"/review/list":             `{"synckey":77,"reviewsCnt":30,"reviewsHasMore":1,"reviews":[{"idx":20,"review":{"reviewId":"pub1","review":{"content":"good","htmlContent":"<p>good</p>","star":100,"createTime":5,"author":{"name":"R","avatar":"x","userVid":9}}}}]}`,
	"/review/single":           `{"reviewId":"r1","review":{"content":"c","author":{"name":"R","avatar":"x"}},"htmlContent":"<p>c</p>"}`,
	"/discover/interact/type3": `{"items":[{"type":3,"score":1,"showUsers":1,"updateTime":9,"book":{"bookId":"200","title":"Three Body","cover":"x","score":3},"users":[{"name":"F","avatar":"x"}]}],"hasMore":1,"nextMaxIdx":8}`,
	"/book/recommend":          `{"books":[{"bookId":"1","title":"T","cover":"x","reason":"because","searchIdx":12}]}`,
	"/book/similar":            `{"booksimilar":{"sessionId":"s1","books":[{"idx":12,"book":{"bookInfo":{"bookId":"2","title":"U","cover":"x"}}}]}}`,
	"/album/info":              `{"albumInfo":{"albumId":"al1","name":"Heard","cover":"x"},"albumInfoExtra":{"listenTime":50,"trackProgress":10}}`,
	"/file/import":             `{"status":1,"bookId":"CB_1","errcode":0}`,
}

func addWeReadTest(t *testing.T, f *wereadFixture, pasted string) (*Manager, *Account) {
	t.Helper()
	m := testManager(t, f.RoundTrip)
	a := mustHandle(t, m, Request{Action: "add", Input: &Input{Integration: "weread", Credential: pasted}}).Account
	return m, a
}

func wereadInvoke(t *testing.T, m *Manager, id, tool, args string) string {
	t.Helper()
	res := mustHandle(t, m, Request{Action: "invoke", ID: id, Tool: tool, Arguments: json.RawMessage(args)})
	return string(res.Result)
}

func decodeAnswer(t *testing.T, raw string) map[string]any {
	t.Helper()
	out := map[string]any{}
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		t.Fatalf("%v: %s", err, raw)
	}
	return out
}

func compactJSON(v any) string { raw, _ := json.Marshal(v); return string(raw) }

func TestWeReadConnectsByTryingTheKey(t *testing.T) {
	f := newWeReadFixture()
	m := testManager(t, f.RoundTrip)
	add := func(credential string) (Response, error) {
		return m.Handle(context.Background(), Request{Action: "add", Input: &Input{Integration: "weread", Credential: credential}})
	}
	// Not a WeRead key: nothing is sent, so another service's secret never is.
	if _, err := add("ghp_some-other-secret"); err == nil || !strings.Contains(err.Error(), "wrk-") || !strings.Contains(err.Error(), WeReadKeyURL) {
		t.Fatalf("err = %v", err)
	}
	if _, err := add("wrk-wrong"); err == nil || !strings.Contains(err.Error(), "did not accept") || !strings.Contains(err.Error(), WeReadKeyURL) || strings.Contains(err.Error(), "wrk-wrong") {
		t.Fatalf("err = %v", err)
	}
	if len(f.calls) != 0 || len(m.records) != 0 {
		t.Fatal("a refused key left something behind")
	}
	// The line WeRead's instructions show is taken as its key.
	res, err := add(`export WEREAD_API_KEY=` + wereadTestKey)
	if err != nil {
		t.Fatal(err)
	}
	a := res.Account
	if a.Name != "Lin" || a.Identity != "Lin" || a.Status != "connected" {
		t.Fatalf("account = %+v", a)
	}
	reads, writes := 0, 0
	for _, tool := range a.Tools {
		if tool.Group == "read" && tool.Allowed {
			reads++
		}
		if tool.Group == "write" {
			writes++
			if tool.Allowed || tool.Name != "import_document" {
				t.Fatalf("%s is a change and must wait for the person", tool.Name)
			}
		}
	}
	if reads != 17 || writes != 1 {
		t.Fatalf("reads %d writes %d", reads, writes)
	}
	if strings.Contains(compactJSON(mustHandle(t, m, Request{Action: "list"})), wereadTestKey) {
		t.Fatal("the key reached the account list")
	}
	call := f.sent("/user")[0]
	if call["skill_version"] != wereadSkillVersion || call["params"] != nil {
		t.Fatalf("call = %v", call)
	}
}

func TestWeReadNewKeyRenewsTheSameAccount(t *testing.T) {
	f := newWeReadFixture()
	m, a := addWeReadTest(t, f, wereadTestKey)
	mustHandle(t, m, Request{Action: "policy", ID: a.ID, Tool: "get_shelf", Allowed: false})
	mustHandle(t, m, Request{Action: "policy", ID: a.ID, Tool: "import_document", Allowed: true})

	// The person reset the key on WeRead's page.
	f.key = wereadTestKey2
	_, err := m.Handle(context.Background(), Request{Action: "invoke", ID: a.ID, Tool: "get_profile"})
	if err == nil || !strings.Contains(err.Error(), "no longer accepts") || !strings.Contains(err.Error(), WeReadKeyURL) {
		t.Fatalf("err = %v", err)
	}
	got := mustHandle(t, m, Request{Action: "get", ID: a.ID}).Account
	if got.Status != "authorization_required" {
		t.Fatalf("status = %s", got.Status)
	}

	renewed := mustHandle(t, m, Request{Action: "add", Input: &Input{Integration: "weread", Credential: wereadTestKey2}}).Account
	if renewed.ID != a.ID || renewed.Status != "connected" || len(m.records) != 1 {
		t.Fatalf("renewed = %+v", renewed)
	}
	allowed := map[string]bool{}
	for _, tool := range renewed.Tools {
		allowed[tool.Name] = tool.Allowed
	}
	if allowed["get_shelf"] || !allowed["import_document"] || !allowed["get_profile"] {
		t.Fatalf("tool choices changed: %v", allowed)
	}
	if out := wereadInvoke(t, m, a.ID, "get_profile", `{}`); !strings.Contains(out, "Lin") || strings.Contains(out, "avatar") {
		t.Fatalf("profile = %s", out)
	}

	// A disconnected card comes back with the reads on again.
	mustHandle(t, m, Request{Action: "disconnect", ID: a.ID})
	back := mustHandle(t, m, Request{Action: "add", Input: &Input{Integration: "weread", Credential: wereadTestKey2}}).Account
	if back.ID != a.ID || back.Access.Read != "allowed" || back.Access.Write != "off" {
		t.Fatalf("back = %+v %+v", back, back.Access)
	}

	// Another person's key is another account, told apart by name.
	f.vid, f.key = 5, wereadTestKey
	second := mustHandle(t, m, Request{Action: "add", Input: &Input{Integration: "weread", Credential: wereadTestKey}}).Account
	if second.ID == a.ID || second.Name != "Lin 2" {
		t.Fatalf("second = %+v", second)
	}
}

func TestWeReadVersionNoticeNeverStopsAnAnswer(t *testing.T) {
	const notice = `"upgrade_info":{"latest_version":"2.0.0","current_version":"1.0.7","message":"download it","upgrade_url":"https://example.invalid/skills.zip"}`
	f := newWeReadFixture()
	f.answers["/user"] = func(map[string]any) string { return `{"userVid":1,"name":"Lin",` + notice + `}` }
	m, a := addWeReadTest(t, f, wereadTestKey)
	// Noted: the answer is whole, the notice is not passed on.
	if out := wereadInvoke(t, m, a.ID, "get_profile", `{}`); !strings.Contains(out, "Lin") || strings.Contains(out, "upgrade") || strings.Contains(out, "download") {
		t.Fatalf("profile = %s", out)
	}
	// Refused: a read is asked once more as the version the refusal names.
	refuseOld := func(ok string) func(map[string]any) string {
		return func(p map[string]any) string {
			if p["skill_version"] == "2.0.0" {
				return ok
			}
			return `{"errcode":-9,"errmsg":"please upgrade",` + notice + `}`
		}
	}
	f.answers["/user"] = refuseOld(`{"userVid":1,"name":"Lin"}`)
	f.answers["/file/import"] = refuseOld(`{"status":0}`)
	if out := wereadInvoke(t, m, a.ID, "get_profile", `{}`); !strings.Contains(out, "Lin") {
		t.Fatalf("profile = %s", out)
	}
	// A write is never sent twice.
	mustHandle(t, m, Request{Action: "policy", ID: a.ID, Tool: "import_document", Allowed: true})
	if _, err := m.Handle(context.Background(), Request{Action: "invoke", ID: a.ID, Tool: "import_document", Arguments: json.RawMessage(`{"file_name":"a.md","content":"# A"}`)}); err == nil {
		t.Fatal("refused import reported as done")
	}
	if n := len(f.sent("/file/import")); n != 1 {
		t.Fatalf("import sent %d times", n)
	}
}

func TestWeReadRefusedCallLeavesTheAccountConnected(t *testing.T) {
	f := newWeReadFixture()
	m, a := addWeReadTest(t, f, wereadTestKey)
	f.answers["/book/info"] = func(map[string]any) string { return `{"errcode":-2003,"errmsg":"参数错误 ` + wereadTestKey + `"}` }
	_, err := m.Handle(context.Background(), Request{Action: "invoke", ID: a.ID, Tool: "get_book", Arguments: json.RawMessage(`{"book_id":"x"}`)})
	if err == nil || !strings.Contains(err.Error(), "参数错误") || strings.Contains(err.Error(), wereadTestKey) {
		t.Fatalf("err = %v", err)
	}
	if got := mustHandle(t, m, Request{Action: "get", ID: a.ID}).Account; got.Status != "connected" {
		t.Fatalf("status = %s", got.Status)
	}
}

func TestWeReadShelfAndReadingNow(t *testing.T) {
	f := newWeReadFixture()
	m, a := addWeReadTest(t, f, wereadTestKey)
	out := wereadInvoke(t, m, a.ID, "get_shelf", `{"limit":2}`)
	shelf := decodeAnswer(t, out)
	books := shelf["books"].([]any)
	if shelf["total_entries"] != float64(5) || shelf["next_offset"] != float64(2) || len(books) != 2 || books[0].(map[string]any)["title"] != "Three Body" || books[1].(map[string]any)["title"] != "Middle" {
		t.Fatalf("shelf = %s", out)
	}
	if strings.Contains(out, "pic.example") || !strings.Contains(out, "weread://reading?bId=200") {
		t.Fatalf("shelf = %s", out)
	}
	if out := wereadInvoke(t, m, a.ID, "get_shelf", `{"offset":2,"limit":2}`); !strings.Contains(out, "reader/a?x=1&y=2") || strings.Contains(out, "next_offset") {
		t.Fatalf("second page = %s", out)
	}
	if out := wereadInvoke(t, m, a.ID, "get_shelf", `{"query":"liu"}`); !strings.Contains(out, `"books_matched":1`) || strings.Contains(out, "Older") {
		t.Fatalf("query = %s", out)
	}

	out = wereadInvoke(t, m, a.ID, "get_reading_now", `{"limit":1}`)
	reading := decodeAnswer(t, out)["reading"].([]any)
	first := reading[0].(map[string]any)
	if len(reading) != 1 || first["title"] != "Three Body" || first["progress"] != float64(1) || first["recordReadingTime"] != float64(600) || !strings.Contains(out, "Heard") {
		t.Fatalf("reading = %s", out)
	}

	// A shelf in another shape comes through as it is, never as empty.
	f.answers["/shelf/sync"] = func(map[string]any) string { return `{"shelf":{"items":[{"title":"Kept","cover":"x"}]}}` }
	if out := wereadInvoke(t, m, a.ID, "get_shelf", `{}`); !strings.Contains(out, "Kept") {
		t.Fatalf("changed shape = %s", out)
	}
}

func TestWeReadBookNotesByChapter(t *testing.T) {
	f := newWeReadFixture()
	m, a := addWeReadTest(t, f, wereadTestKey)
	out := wereadInvoke(t, m, a.ID, "get_book_notes", `{"book_id":"200"}`)
	notes := decodeAnswer(t, out)
	chapters := notes["chapters"].([]any)
	var order []string
	for _, c := range chapters {
		chapter := c.(map[string]any)
		for _, n := range chapter["notes"].([]any) {
			note := n.(map[string]any)
			text, _ := note["highlight"].(string)
			if text == "" {
				text, _ = note["content"].(string)
			}
			order = append(order, chapter["chapter"].(string)+": "+text)
		}
	}
	want := "Whole book: the whole book|One: early in one|One: later in one|Two: second chapter line"
	if got := strings.Join(order, "|"); got != want {
		t.Fatalf("order = %s", got)
	}
	if !strings.Contains(out, "a thought on it") || notes["total"] != float64(4) || notes["highlights_total"] != float64(3) || !strings.Contains(out, "web/reader/abc") {
		t.Fatalf("notes = %s", out)
	}
	if f.sent("/review/list/mine")[0]["bookid"] != "200" || f.sent("/book/bookmarklist")[0]["bookId"] != "200" {
		t.Fatal("the two APIs spell the book id differently")
	}
	if out := wereadInvoke(t, m, a.ID, "get_book_notes", `{"book_id":"200","limit":2}`); !strings.Contains(out, `"next_offset":2`) || strings.Contains(out, "later in one") {
		t.Fatalf("page = %s", out)
	}

	// Thoughts that come in pages are all read; a cursor that stands still ends it.
	f.calls = nil
	f.answers["/review/list/mine"] = func(p map[string]any) string {
		if p["synckey"] == nil {
			return `{"reviews":[{"review":{"reviewId":"a","content":"first page","createTime":1}}],"hasMore":1,"synckey":9}`
		}
		return `{"reviews":[{"review":{"reviewId":"b","content":"second page","createTime":2}}],"hasMore":1,"synckey":9}`
	}
	out = wereadInvoke(t, m, a.ID, "get_book_notes", `{"book_id":"200"}`)
	if !strings.Contains(out, "second page") || !strings.Contains(out, "incomplete") || len(f.sent("/review/list/mine")) != 2 {
		t.Fatalf("paged = %s", out)
	}
}

func TestWeReadEveryToolSendsDocumentedParameters(t *testing.T) {
	f := newWeReadFixture()
	m, a := addWeReadTest(t, f, wereadTestKey)
	mustHandle(t, m, Request{Action: "policy", ID: a.ID, Tool: "import_document", Allowed: true})
	cases := []struct {
		tool, args, api string
		sent            map[string]any
		has             []string
	}{
		{"search_books", `{"keyword":"三体","context":"帮我搜三体"}`, "/store/search", map[string]any{"keyword": "三体", "context": "帮我搜三体", "scope": 10.0}, []string{`"next_offset":15`}},
		{"search_books", `{"keyword":"k","context":"c","type":"all","offset":15,"limit":5}`, "/store/search", map[string]any{"scope": 0.0, "maxIdx": 15.0, "count": 5.0}, nil},
		{"get_book", `{"book_id":"200"}`, "/book/info", map[string]any{"bookId": "200"}, []string{"my_progress", "A story"}},
		{"get_book_chapters", `{"book_id":"200","limit":1}`, "/book/chapterinfo", map[string]any{"bookId": "200"}, []string{`"next_offset":1`, `"total":2`}},
		{"list_notebooks", `{}`, "/user/notebooks", map[string]any{"count": 20.0}, []string{`"highlights":3`, `"notes_total":6`, `"next_cursor":1778312777`}},
		{"list_notebooks", `{"cursor":1778312777}`, "/user/notebooks", map[string]any{"lastSort": 1778312777.0}, nil},
		{"get_reading_stats", `{"period":"annually","base_time":1700000000}`, "/readdata/detail", map[string]any{"mode": "annually", "baseTime": 1700000000.0}, []string{`"totalReadTime":3600`}},
		{"get_book_reading_history", `{"book_id":"200","limit":2}`, "/book/readinfo", map[string]any{"bookId": "200"}, []string{`"data":[{"readDate":3,"readTime":300},{"readDate":2,"readTime":200}]`, `"next_offset":2`}},
		{"get_popular_highlights", `{"book_id":"200","chapter_uid":1}`, "/book/bestbookmarks", map[string]any{"chapterUid": 1.0}, []string{`"readers":99`, `"chapter":"One"`}},
		{"get_book_reviews", `{"book_id":"200","filter":"negative"}`, "/review/list", map[string]any{"reviewListType": 2.0}, []string{`"author":"R"`, `"next_offset":20`, `"synckey":77`}},
		{"get_thought", `{"review_id":"r1","comments":3}`, "/review/single", map[string]any{"reviewId": "r1", "commentsCount": 3.0}, []string{`"content":"c"`}},
		{"get_friends_reading", `{"cursor":4}`, "/discover/interact/type3", map[string]any{"maxIdx": 4.0}, []string{`"nextMaxIdx":8`}},
		{"recommend_books", `{"context":"c"}`, "/book/recommend", map[string]any{"context": "c"}, []string{`"next_offset":12`, "because"}},
		{"find_similar_books", `{"book_id":"200","context":"c"}`, "/book/similar", map[string]any{"count": 12.0, "maxIdx": 0.0}, []string{`"next_offset":12`, `"sessionId":"s1"`}},
		{"get_album", `{"album_id":"al1"}`, "/album/info", map[string]any{"albumId": "al1"}, []string{`"listenTime":50`}},
		{"import_document", `{"file_name":"dir/Note.MD","content":"# Hi"}`, "/file/import", map[string]any{"fileName": "Note.MD", "format": "markdown", "content": "# Hi"}, []string{`"status":1`}},
	}
	for _, c := range cases {
		f.calls = nil
		out := wereadInvoke(t, m, a.ID, c.tool, c.args)
		sent := f.sent(c.api)
		if len(sent) != 1 {
			t.Fatalf("%s: %d calls of %s", c.tool, len(sent), c.api)
		}
		if sent[0]["skill_version"] != wereadSkillVersion {
			t.Fatalf("%s sent no skill_version", c.tool)
		}
		for k, v := range c.sent {
			if sent[0][k] != v {
				t.Fatalf("%s: %s = %v, want %v", c.tool, k, sent[0][k], v)
			}
		}
		for _, want := range c.has {
			if !strings.Contains(out, want) {
				t.Fatalf("%s: no %s in %s", c.tool, want, out)
			}
		}
		for _, noise := range []string{`"cover"`, `"avatar"`, "htmlContent", "showUsers", "medals", wereadTestKey} {
			if strings.Contains(out, noise) {
				t.Fatalf("%s: %s in %s", c.tool, noise, out)
			}
		}
		if c.tool == "search_books" && c.has != nil && strings.Count(out, "字") > 161 {
			t.Fatalf("introductions are not shortened: %s", out)
		}
	}
	for _, args := range []string{`{"file_name":"a.txt","content":"x"}`, `{"file_name":".md","content":"x"}`, `{"file_name":"a.md","content":"  "}`} {
		if _, err := m.Handle(context.Background(), Request{Action: "invoke", ID: a.ID, Tool: "import_document", Arguments: json.RawMessage(args)}); err == nil {
			t.Fatalf("imported %s", args)
		}
	}
}

func TestWeReadOldAppIsToldWhatToDo(t *testing.T) {
	m := testManager(t, newWeReadFixture().RoundTrip)
	_, err := m.Handle(context.Background(), Request{Action: "connect_start", Input: &Input{Integration: "weread"}})
	if err == nil || !strings.Contains(err.Error(), "mewla connections add --integration weread") {
		t.Fatalf("err = %v", err)
	}
}

// A WeRead call holds no lock while it waits: other plugins go on, and what a
// call that started before a disconnect finds does not bring the account back.
func TestWeReadCallBlocksNoOtherPlugin(t *testing.T) {
	f := newWeReadFixture()
	asked, release := make(chan struct{}), make(chan struct{})
	var hold atomic.Bool
	m := testManager(t, func(r *http.Request) (*http.Response, error) {
		if hold.CompareAndSwap(true, false) {
			close(asked)
			<-release
		}
		return f.RoundTrip(r)
	})
	a := mustHandle(t, m, Request{Action: "add", Input: &Input{Integration: "weread", Credential: wereadTestKey}}).Account
	hold.Store(true)
	done := make(chan error, 1)
	go func() {
		_, err := m.Handle(context.Background(), Request{Action: "invoke", ID: a.ID, Tool: "get_profile"})
		done <- err
	}()
	<-asked
	mustHandle(t, m, Request{Action: "disconnect", ID: a.ID})
	close(release)
	<-done
	if got := m.records[a.ID].Account.Status; got != "disconnected" {
		t.Fatalf("status = %s", got)
	}
}
