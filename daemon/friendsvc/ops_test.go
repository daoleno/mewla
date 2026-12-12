package friendsvc

import (
	"net/http"
	"net/url"
	"strconv"
	"testing"
	"time"
)

type opsPage struct {
	Reports []reportView `json:"reports"`
	Next    string       `json:"next"`
	More    bool         `json:"more"`
}

func TestOperatorsReadNewReportsAndNoOneElseCan(t *testing.T) {
	h := newHarness(t)
	owner := h.signIn("owner", 400*24*time.Hour)
	h.service.config.Operators = []string{owner.account.ID}
	author := h.signIn("author", 400*24*time.Hour)
	author.enable()
	post := author.post("a questionable post")
	r1 := h.signIn("r1", 400*24*time.Hour)
	r1.enable()
	r2 := h.signIn("r2", 400*24*time.Hour)
	r2.enable()
	var comment commentView
	r1.ok("POST", "/posts/"+post.ID+"/comments", map[string]string{"text": "a rude comment"}, &comment)

	report := func(u *user, kind, target, reason string) {
		t.Helper()
		h.clock.Add(time.Second)
		u.expect(http.StatusOK, "POST", "/reports", map[string]string{"kind": kind, "target_id": target, "reason": reason})
	}
	read := func(u *user, after string) opsPage {
		t.Helper()
		var page opsPage
		u.ok("GET", "/ops/reports?after="+url.QueryEscape(after), nil, &page)
		return page
	}

	// Nothing reported yet: an empty page that keeps the cursor.
	if page := read(owner, ""); len(page.Reports) != 0 || page.Next != "" || page.More {
		t.Fatalf("empty = %+v", page)
	}

	report(r1, "post", post.ID, "spam")
	report(r2, "post", post.ID, "  hateful  ")
	page := read(owner, "")
	if len(page.Reports) != 2 {
		t.Fatalf("reports = %+v", page.Reports)
	}
	first, second := page.Reports[0], page.Reports[1]
	if first.Kind != "post" || first.TargetID != post.ID || first.Reason != "spam" || second.Reason != "hateful" {
		t.Fatalf("rows = %+v", page.Reports)
	}
	// Each row counts every different reporter of its target, not only the new ones.
	if first.Reporters != 2 || second.Reporters != 2 || first.Hidden || !first.Exists {
		t.Fatalf("counts = %+v", page.Reports)
	}
	if first.Link != "mewla://friends/post/"+post.ID || first.Author != author.me.Handle || first.Text != "a questionable post" {
		t.Fatalf("target = %+v", first)
	}
	cursor := page.Next

	// After the cursor: only what is new. A third reporter hides the post.
	if page := read(owner, cursor); len(page.Reports) != 0 || page.Next != cursor {
		t.Fatalf("nothing new = %+v", page)
	}
	report(author, "comment", comment.ID, "rude")
	r3 := h.signIn("r3", 400*24*time.Hour)
	r3.enable()
	report(r3, "post", post.ID, "spam")
	page = read(owner, cursor)
	if len(page.Reports) != 2 {
		t.Fatalf("new = %+v", page.Reports)
	}
	c, p := page.Reports[0], page.Reports[1]
	if c.Kind != "comment" || c.PostID != post.ID || c.Link != "mewla://friends/post/"+post.ID || c.Reporters != 1 || c.Hidden || c.Author != r1.me.Handle {
		t.Fatalf("comment row = %+v", c)
	}
	if p.Reporters != 3 || !p.Hidden {
		t.Fatalf("third report = %+v", p)
	}
	// A bare time starts there, that millisecond included.
	since := strconv64(second.CreatedAt)
	if page := read(owner, since); len(page.Reports) != 3 || page.Reports[0].ID != second.ID {
		t.Fatalf("since = %+v", page.Reports)
	}

	// A person report links to the profile.
	h.clock.Add(time.Second)
	r1.expect(http.StatusOK, "POST", "/reports", map[string]string{"kind": "person", "target_id": author.me.ID, "reason": "impersonation"})
	page = read(owner, page.Next)
	if len(page.Reports) != 1 || page.Reports[0].Link != "mewla://friends/person/"+author.me.ID {
		t.Fatalf("person = %+v", page.Reports)
	}

	// The cursor must parse.
	owner.expect(http.StatusBadRequest, "GET", "/ops/reports?after=yesterday", nil)
	// Anyone else, Friends on or not, is refused.
	r1.expect(http.StatusForbidden, "GET", "/ops/reports", nil)
	author.expect(http.StatusForbidden, "GET", "/ops/reports", nil)
	// It is read-only: reading changed nothing.
	if again := read(owner, ""); len(again.Reports) != 5 {
		t.Fatalf("all = %d", len(again.Reports))
	}
}

func TestOperatorRoutesAreClosedWithoutOperators(t *testing.T) {
	h := newHarness(t)
	someone := h.signIn("someone", 400*24*time.Hour)
	someone.expect(http.StatusForbidden, "GET", "/ops/reports", nil)
	// Unsigned is refused before the operator check.
	response, err := http.Get(h.server.URL + apiPrefix + "/ops/reports")
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unsigned = %d", response.StatusCode)
	}
}

func TestOpsReportsPagesAtTheLimit(t *testing.T) {
	h := newHarness(t)
	owner := h.signIn("owner", 400*24*time.Hour)
	h.service.config.Operators = []string{owner.account.ID}
	author := h.signIn("author", 400*24*time.Hour)
	author.enable()
	post := author.post("p")
	now := h.clock.Now().UnixMilli()
	for i := 0; i < opsPageSize+5; i++ {
		if _, err := h.store.db.Exec(`INSERT INTO people (id, account_id, handle, created_at) VALUES (?, ?, ?, ?)`,
			"pp"+strconv64(int64(i)), "a"+strconv64(int64(i)), "h"+strconv64(int64(i)), now); err != nil {
			t.Fatal(err)
		}
		if _, err := h.store.db.Exec(`INSERT INTO reports (id, reporter_id, kind, target_id, reason, created_at) VALUES (?, ?, 'post', ?, 'x', ?)`,
			"rep"+strconv64(int64(1000+i)), "pp"+strconv64(int64(i)), post.ID, now); err != nil {
			t.Fatal(err)
		}
	}
	var page opsPage
	owner.ok("GET", "/ops/reports", nil, &page)
	if len(page.Reports) != opsPageSize || !page.More {
		t.Fatalf("first page = %d more=%v", len(page.Reports), page.More)
	}
	// Same millisecond for all: the id breaks the tie, nothing is lost or repeated.
	owner.ok("GET", "/ops/reports?after="+url.QueryEscape(page.Next), nil, &page)
	if len(page.Reports) != 5 || page.More || page.Reports[0].ID != "rep"+strconv64(int64(1000+opsPageSize)) {
		t.Fatalf("second page = %+v", page)
	}
}

func strconv64(v int64) string { return strconv.FormatInt(v, 10) }
