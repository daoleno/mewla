package asks

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var noon = time.Date(2030, 3, 4, 12, 0, 0, 0, time.UTC)

func reply(row int64, id, text string) Reply {
	return Reply{Row: row, MessageID: id, ThreadID: "chat", At: noon.Add(time.Duration(row) * time.Minute), Blocks: Blocks(text)}
}

func read(t *testing.T, b *Book, replies ...Reply) []Block {
	t.Helper()
	unknown, _, err := b.Read(replies, replies[len(replies)-1].Row)
	if err != nil {
		t.Fatal(err)
	}
	return unknown
}

func book(t *testing.T) (*Book, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), FileName)
	b, err := OpenBook(path)
	if err != nil {
		t.Fatal(err)
	}
	return b, path
}

func one(t *testing.T, b *Book, id string) Ask {
	t.Helper()
	item, err := b.Get(id)
	if err != nil {
		t.Fatalf("%s: %v", id, err)
	}
	return item
}

func TestAnAskStaysUntilItIsEnded(t *testing.T) {
	b, path := book(t)
	read(t, b, reply(1, "m1", nemo))
	for row := int64(2); row < 400; row++ {
		read(t, b, reply(row, "later", "Something else is done."))
	}
	again, err := OpenBook(path)
	if err != nil {
		t.Fatal(err)
	}
	item := one(t, again, "a1")
	if item.State != Open || item.Recommended != "Post it" || item.Places[0] != (Place{MessageID: "m1"}) {
		t.Fatalf("after a restart: %+v", item)
	}
	if note := Note(must(Lines(again.All(), noon.Add(3*time.Hour)))); !strings.Contains(note, "a1 · 2h · Post the train clip to X?") {
		t.Fatalf("Brain is told %q", note)
	}
}

func must(open []Line, dismissed []string) ([]Line, []string, time.Time) {
	return open, dismissed, noon.Add(3 * time.Hour)
}

func TestTheSameAskIsOne(t *testing.T) {
	b, _ := book(t)
	read(t, b, reply(1, "m1", nemo))
	read(t, b, reply(1, "m1", nemo), reply(2, "m2", nemo), reply(3, "m3", "```mewla-ask a1\nPost the train clip tonight?\n- Tonight\n```"))
	if all := b.All(); len(all) != 1 || len(all[0].Places) != 3 || all[0].Question != "Post the train clip tonight?" || !all[0].AskedAt.Equal(noon.Add(time.Minute)) {
		t.Fatalf("%+v", all)
	}
}

func TestBrainSettlesTheOneItNames(t *testing.T) {
	b, _ := book(t)
	read(t, b, reply(1, "m1", nemo+"\n\n```mewla-ask\nPlug the cable in\n```"))
	unknown := read(t, b, reply(2, "m2", "Posted.\n```mewla-ask a1 settled\nPost it\n```\n```mewla-ask 91d75006 settled\nBlue\n```"))
	if item := one(t, b, "a1"); item.State != Settled || item.Answer != "Post it" || len(item.Settles) != 1 {
		t.Fatalf("%+v", item)
	}
	if one(t, b, "a2").State != Open {
		t.Fatal("the other ask went too")
	}
	if len(unknown) != 1 || unknown[0].ID != "91d75006" || unknown[0].Answer != "Blue" {
		t.Fatalf("a Work's question comes back to its owner: %+v", unknown)
	}
	// Asked anew on purpose, it is open again.
	read(t, b, reply(3, "m3", "```mewla-ask a1\nPost it after all?\n```"))
	if item := one(t, b, "a1"); item.State != Open || item.Answer != "" {
		t.Fatalf("%+v", item)
	}
}

func TestThePersonEndsIt(t *testing.T) {
	b, _ := book(t)
	read(t, b, reply(1, "m1", nemo+"\n```mewla-ask\nPlug the cable in\n```"))
	if _, err := b.End("a1", Answered, "Not yet", noon); err != nil {
		t.Fatal(err)
	}
	if _, err := b.End("a1", Answered, "Post it", noon); !errors.Is(err, ErrClosed) {
		t.Fatalf("a second press: %v", err)
	}
	if _, err := b.End("a9", Answered, "x", noon); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	if _, err := b.End("a2", Dismissed, "", noon); err != nil {
		t.Fatal(err)
	}
	// Brain settling one the person already ended changes nothing.
	read(t, b, reply(2, "m2", "```mewla-ask a1 settled\nPost it\n```"))
	if item := one(t, b, "a1"); item.State != Answered || item.Answer != "Not yet" {
		t.Fatalf("%+v", item)
	}
	note := Note(must(Lines(b.All(), noon.Add(3*time.Hour))))
	if note != "The person dismissed a2: don't ask again." {
		t.Fatalf("%q", note)
	}
	if later, _ := Lines(b.All(), noon.Add(48*time.Hour)); later != nil {
		t.Fatal(later)
	}
}

func TestClosedAsksArePrunedOpenOnesNever(t *testing.T) {
	b, _ := book(t)
	read(t, b, reply(1, "m1", "```mewla-ask\nThe one that waits\n```"))
	for row := int64(2); row < closedKept+20; row++ {
		id := "m" + time.Duration(row).String()
		read(t, b, reply(row, id, "```mewla-ask\nQuestion "+id+"\n```"))
		if _, err := b.End("a"+itoa(row), Answered, "yes", noon); err != nil {
			t.Fatal(err)
		}
	}
	read(t, b, reply(9999, "last", "```mewla-ask\nNewest\n```"))
	if all := b.All(); len(all) != closedKept+2 || all[0].Question != "The one that waits" {
		t.Fatalf("%d kept, first %q", len(all), all[0].Question)
	}
}

func itoa(n int64) string { return strings.TrimSuffix(time.Duration(n).String(), "ns") }

func TestABrokenFileIsNotAnEmptyBook(t *testing.T) {
	path := filepath.Join(t.TempDir(), FileName)
	if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenBook(path); err == nil {
		t.Fatal("a file that cannot be read opened as an empty book")
	}
	if NoteFromFile(path, noon) != "" {
		t.Fatal("the hook must still say the reminder")
	}
}
