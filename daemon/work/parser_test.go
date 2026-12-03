package work

import (
	"testing"
	"time"
)

func TestParseFile_TitleFallbackFirstNonEmptyLine(t *testing.T) {
	src := `---
id: a
created: 2026-04-21T00:00:00Z
---

Plain text first line, no heading.
`

	iss, err := ParseFile("/tmp/x.md", []byte(src), time.Now())
	if err != nil {
		t.Fatalf("ParseFile: %v", err)
	}
	if iss.Title != "Plain text first line, no heading." {
		t.Fatalf("title = %q", iss.Title)
	}
}

func TestParseFile_ExtraFieldsPreserved(t *testing.T) {
	src := `---
id: a
created: 2026-04-21T00:00:00Z
started: 2026-04-21T01:00:00Z
worker_session: mewla-claude-3
friction: legacy diagnostic
labels: [keep, me]
---
Body
`

	iss, err := ParseFile("/tmp/x.md", []byte(src), time.Now())
	if err != nil {
		t.Fatalf("ParseFile: %v", err)
	}
	if iss.Frontmatter.Started == nil {
		t.Fatal("started should be set")
	}
	if iss.Frontmatter.WorkerSession != "mewla-claude-3" {
		t.Fatalf("worker_session = %q", iss.Frontmatter.WorkerSession)
	}
	if got, ok := iss.Frontmatter.Extra["friction"].(string); !ok || got != "legacy diagnostic" {
		t.Fatalf("extra friction = %#v, want generic preserved value", iss.Frontmatter.Extra["friction"])
	}
	if _, ok := iss.Frontmatter.Extra["labels"]; !ok {
		t.Fatalf("extra = %#v, want labels", iss.Frontmatter.Extra)
	}

	out, err := SerializeItem(iss)
	if err != nil {
		t.Fatalf("SerializeItem: %v", err)
	}
	reparsed, err := ParseFile("/tmp/x.md", out, time.Now())
	if err != nil {
		t.Fatalf("ParseFile(reparsed): %v", err)
	}
	if got, ok := reparsed.Frontmatter.Extra["friction"].(string); !ok || got != "legacy diagnostic" {
		t.Fatalf("reparsed extra friction = %#v, want generic preserved value", reparsed.Frontmatter.Extra["friction"])
	}
	if _, ok := reparsed.Frontmatter.Extra["labels"]; !ok {
		t.Fatalf("reparsed extra = %#v, want labels", reparsed.Frontmatter.Extra)
	}
}

func TestSerializeItem_RoundTrip(t *testing.T) {
	src := `---
id: 01HZ5K8J9X
created: 2026-04-21T14:32:15Z
done: 2026-04-22T00:00:00Z
started: 2026-04-21T15:00:00Z
worker_session: mewla-claude-3
---
# Hello

Body line.
`

	iss, err := ParseFile("/tmp/x.md", []byte(src), time.Now())
	if err != nil {
		t.Fatalf("ParseFile: %v", err)
	}
	out, err := SerializeItem(iss)
	if err != nil {
		t.Fatalf("SerializeItem: %v", err)
	}
	reparsed, err := ParseFile("/tmp/x.md", out, time.Now())
	if err != nil {
		t.Fatalf("ParseFile(reparsed): %v", err)
	}
	if reparsed.Frontmatter.ID != iss.Frontmatter.ID {
		t.Fatal("id lost")
	}
	if reparsed.Frontmatter.Done == nil || !reparsed.Frontmatter.Done.Equal(*iss.Frontmatter.Done) {
		t.Fatalf("done lost: %#v", reparsed.Frontmatter.Done)
	}
	if reparsed.Frontmatter.WorkerSession != iss.Frontmatter.WorkerSession {
		t.Fatalf("worker_session = %q", reparsed.Frontmatter.WorkerSession)
	}
	if reparsed.Body != iss.Body {
		t.Fatalf("body = %q, want %q", reparsed.Body, iss.Body)
	}
}

func TestSerializeItem_EmitsEmptyDoneField(t *testing.T) {
	iss := &Item{
		Frontmatter: Frontmatter{
			ID:      "a",
			Created: time.Date(2026, 4, 21, 0, 0, 0, 0, time.UTC),
		},
		Body: "body",
	}
	out, err := SerializeItem(iss)
	if err != nil {
		t.Fatalf("SerializeItem: %v", err)
	}
	reparsed, err := ParseFile("/tmp/x.md", out, time.Now())
	if err != nil {
		t.Fatalf("ParseFile(reparsed): %v", err)
	}
	if reparsed.Frontmatter.Done != nil {
		t.Fatalf("done = %v, want nil", reparsed.Frontmatter.Done)
	}
}
