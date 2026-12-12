package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/daoleno/mewla/daemon/auth"
	"github.com/daoleno/mewla/daemon/friends"
)

func TestFriendsReportsPagesThroughAndPrintsWhatAnOperatorNeeds(t *testing.T) {
	var asked []string
	service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/friends/v1/ops/reports" || !strings.HasPrefix(r.Header.Get("Authorization"), "MewlaMachine ") {
			http.Error(w, `{"error":"unexpected"}`, http.StatusBadRequest)
			return
		}
		after := r.URL.Query().Get("after")
		asked = append(asked, after)
		page := friends.ReportsPage{Reports: []friends.Report{}, Next: after}
		switch after {
		case "c0":
			page = friends.ReportsPage{Next: "1:a", More: true, Reports: []friends.Report{{
				ID: "a", Kind: "post", TargetID: "p1", Link: "mewla://friends/post/p1", Reason: "spam",
				CreatedAt: 1, Reporters: 3, Hidden: true, Exists: true, Author: "someone", Text: "buy now",
			}}}
		case "1:a":
			page = friends.ReportsPage{Next: "2:b", Reports: []friends.Report{{
				ID: "b", Kind: "comment", TargetID: "c1", Reason: "rude", CreatedAt: 2, Reporters: 1,
			}}}
		}
		_ = json.NewEncoder(w).Encode(page)
	}))
	defer service.Close()
	manager, err := auth.NewManager(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	old := friendsReportsClient
	friendsReportsClient = func(string) (*friends.Client, error) {
		return &friends.Client{BaseURL: service.URL + "/friends", Auth: manager}, nil
	}
	defer func() { friendsReportsClient = old }()

	out, err := runFriendsForTest(t, t.TempDir(), "", "reports", "-after", "c0", "-json")
	if err != nil {
		t.Fatal(err)
	}
	var all friends.ReportsPage
	if err := json.Unmarshal([]byte(out), &all); err != nil || len(all.Reports) != 2 || all.Next != "2:b" || all.More {
		t.Fatalf("json = %s, %v", out, err)
	}
	if strings.Join(asked, ",") != "c0,1:a" {
		t.Fatalf("pages asked = %v", asked)
	}

	out, err = runFriendsForTest(t, t.TempDir(), "", "reports", "-after", "c0")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`post reported p1: "spam" (3 people reported it; hidden)`, "mewla://friends/post/p1", `@someone: "buy now"`,
		`comment reported c1: "rude" (1 person reported it; not hidden)`, "already deleted"} {
		if !strings.Contains(out, want) {
			t.Errorf("text lacks %q:\n%s", want, out)
		}
	}
	out, _ = runFriendsForTest(t, t.TempDir(), "", "reports", "-after", "2:b")
	if strings.TrimSpace(out) != "No reports." {
		t.Fatalf("empty = %q", out)
	}
}

func TestFriendsReportsSaysWhenTheAccountIsNotAnOperator(t *testing.T) {
	service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"error":"not_operator"}`))
	}))
	defer service.Close()
	manager, err := auth.NewManager(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	old := friendsReportsClient
	friendsReportsClient = func(string) (*friends.Client, error) {
		return &friends.Client{BaseURL: service.URL + "/friends", Auth: manager}, nil
	}
	defer func() { friendsReportsClient = old }()
	var stdout, stderr bytes.Buffer
	err = runFriends([]string{"reports"}, strings.NewReader(""), &stdout, &stderr)
	if err == nil || !strings.Contains(err.Error(), "not one of the Friends service's operators") {
		t.Fatalf("err = %v", err)
	}
}
