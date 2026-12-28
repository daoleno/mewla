package feed

import (
	"context"
	"crypto/rand"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/daoleno/mewla/daemon/applog"
	"github.com/daoleno/mewla/daemon/watch"
)

//go:embed reader.md
var readerSystem string

//go:embed holder.md
var holderSystem string

//go:embed finder.md
var finderSystem string

//go:embed checker.md
var checkerSystem string

//go:embed writer.md
var writerSystem string

const (
	readerSchema = `{"type":"object","additionalProperties":false,"required":["language","lines","avoid","names"],"properties":{` +
		`"language":{"type":"string"},` +
		`"lines":{"type":"array","items":{"type":"object","additionalProperties":false,"required":["topic","because"],"properties":{"topic":{"type":"string"},"because":{"type":"string"}}}},` +
		`"avoid":{"type":"array","items":{"type":"string"}},"names":{"type":"array","items":{"type":"string"}}}}`
	holderSchema = `{"type":"object","additionalProperties":false,"required":["lines"],"properties":{"lines":{"type":"array","items":` +
		`{"type":"object","additionalProperties":false,"required":["line","may_go","why"],"properties":{"line":{"type":"integer"},"may_go":{"type":"boolean"},"why":{"type":"string"}}}}}}`
	finderSchema = `{"type":"object","additionalProperties":false,"required":["finds"],"properties":{"finds":{"type":"array","items":` +
		`{"type":"object","additionalProperties":false,"required":["topic","headline","facts","url","source","published"],"properties":{` +
		`"topic":{"type":"integer"},"headline":{"type":"string"},"facts":{"type":"string"},"url":{"type":"string"},"source":{"type":"string"},"published":{"type":"string","description":"YYYY-MM-DD"}}}}}}`
	checkerSchema = `{"type":"object","additionalProperties":false,"required":["finds"],"properties":{"finds":{"type":"array","items":` +
		`{"type":"object","additionalProperties":false,"required":["find","holds","headline","facts","published"],"properties":{` +
		`"find":{"type":"integer"},"holds":{"type":"boolean"},"headline":{"type":"string"},"facts":{"type":"string"},"published":{"type":"string","description":"YYYY-MM-DD or empty"}}}}}}`
	writerSchema = `{"type":"object","additionalProperties":false,"required":["cards"],"properties":{"cards":{"type":"array","items":` +
		`{"type":"object","additionalProperties":false,"required":["find","headline","why"],"properties":{"find":{"type":"integer"},"headline":{"type":"string"},"why":{"type":"string"}}}}}}`
)

// AskFunc puts one question to the person's agent.
type AskFunc func(ctx context.Context, system, prompt, schema string) (json.RawMessage, watch.Usage, error)

// Line is one thing to look for: a topic in words that may leave the computer,
// and why it matters to the person, which does not.
type Line struct {
	Topic   string `json:"topic"`
	Because string `json:"because"`
}

// Find is one thing found on the web, as the finder tells it: outside text.
type Find struct {
	Topic     int    `json:"topic"`
	Headline  string `json:"headline"`
	Facts     string `json:"facts"`
	URL       string `json:"url"`
	Source    string `json:"source"`
	Published string `json:"published"`

	page Page
	// told: this computer could not read the page, so the find is checked with
	// what the finder's reading of it said.
	told bool
}

// Input is what the reader is given of the person. It stays on this computer.
type Input struct {
	// Notes are what Brain keeps of them, by name (profile.md, memory.md, current.md).
	Notes []Note `json:"notes"`
	// Asked are their latest messages to Brain, oldest first; Works the open
	// Work, Calendar what is near.
	Asked    []Said   `json:"asked"`
	Works    []string `json:"works"`
	Calendar []string `json:"calendar"`
	// Language overrides the one they write in.
	Language string `json:"language,omitempty"`
}

// Note is one of Brain's own files.
type Note struct {
	Name string `json:"name"`
	Text string `json:"text"`
}

// Maker makes rounds.
type Maker struct {
	Store *Store
	// Read has what Brain knows and no web, Hold only the topics, Find the web
	// and only the topics, Check what was found with the pages' own words, Write
	// what holds with why it matters. Only Find has the web.
	Read, Hold, Find, Check, Write AskFunc
	// Ready says why a round could not be finished, before anything is asked;
	// nil is always ready.
	Ready func() error
	// Private is what in a topic must not leave this computer: a secret's
	// shape, or one of names. Folders are words in it that are also names of
	// folders or projects here, which the holder judges.
	Private func(topic string, names []string) []string
	Folders func(topic string) []string
	// Open reads a page as this computer; nil is the public web.
	Open func(ctx context.Context, address string) (Page, error)
	// Input gathers what the reader is given.
	Input func(ctx context.Context) (Input, error)
	// Changed, when set, hears that the feed is another than before.
	Changed func()
	Now     func() time.Time

	mu    sync.Mutex
	stop  context.CancelFunc // ends the round being made
	woken chan struct{}
}

func (m *Maker) now() time.Time {
	if m.Now != nil {
		return m.Now().UTC()
	}
	return time.Now().UTC()
}

func (c *Cost) add(step string, usage watch.Usage) {
	c.Questions++
	c.Pages += len(usage.Opened)
	c.USD += usage.CostUSD
	seconds := usage.DurationMS / 1000
	if len(usage.ByModel) == 0 {
		usage.ByModel = map[string]watch.ModelUsage{usage.Models: {
			Input: usage.InputTokens, Output: usage.OutputTokens, CacheRead: usage.CacheReadTokens, CacheWrite: usage.CacheCreationTokens,
			Searches: usage.WebSearches, USD: usage.CostUSD,
		}}
	}
	for _, model := range slices.Sorted(maps.Keys(usage.ByModel)) {
		used := usage.ByModel[model]
		c.Input += used.Input
		c.CacheWrite += used.CacheWrite
		c.CacheRead += used.CacheRead
		c.Output += used.Output
		c.WebSearches += used.Searches
		c.Steps = append(c.Steps, Step{Step: step, Model: model, Tokens: used.Input + used.CacheWrite + used.CacheRead + used.Output, USD: used.USD, Seconds: seconds})
	}
}

func (c *Cost) join(other Cost) {
	c.Questions += other.Questions
	c.Input += other.Input
	c.CacheWrite += other.CacheWrite
	c.CacheRead += other.CacheRead
	c.Output += other.Output
	c.WebSearches += other.WebSearches
	c.Pages += other.Pages
	c.USD += other.USD
	c.Steps = append(c.Steps, other.Steps...)
}

// ask puts a question, counts it and reads its answer.
func ask[T any](ctx context.Context, step string, which AskFunc, cost *Cost, system, prompt, schema string) (T, watch.Usage, error) {
	var out T
	raw, usage, err := which(ctx, system, prompt, schema)
	cost.add(step, usage)
	if err != nil {
		return out, usage, err
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return out, usage, errors.New("the answer cannot be read")
	}
	return out, usage, nil
}

type reading struct {
	Language string   `json:"language"`
	Lines    []Line   `json:"lines"`
	Avoid    []string `json:"avoid"`
	Names    []string `json:"names"`
}

const (
	// planGood is how long a reading's topics are looked for: after that the
	// person is read again.
	planGood = 6 * time.Hour
	// A round looks for this many topics, side by side in searches of
	// topicsEach: one search carries all it has read along, so two short ones
	// cost less than a long one, and take half the time.
	topicsRound = 8
	topicsEach  = 4
)

// Make makes one round and does not keep it: the cards, their pictures in
// Store.Dir, and what it cost, also when it failed. zone is where the person is.
func (m *Maker) Make(ctx context.Context, zone *time.Location) (round Round, err error) {
	started := m.now()
	round = Round{ID: started.Format("20060102T150405Z"), MadeAt: started, Cards: []Card{}}
	defer func() { round.Cost.Seconds = int(m.now().Sub(started).Seconds()) }()
	kept, err := m.Store.now()
	if err != nil {
		return round, err
	}
	round.Follows = kept.After
	if m.Ready != nil {
		if err := m.Ready(); err != nil {
			return round, err
		}
	}
	if zone == nil {
		zone = time.Local
	}
	today := started.In(zone)
	next := kept.Next
	if !kept.Asked || next == nil || len(next.Lines) == 0 || started.Sub(next.At) > planGood {
		if next, err = m.read(ctx, &round, kept, today); err != nil {
			return round, err
		}
	}
	round.Lines = next.Lines[:min(topicsRound, len(next.Lines))]
	round.rest = &plan{At: next.At, Language: next.Language, Lines: next.Lines[len(round.Lines):], Avoid: next.Avoid}
	if len(round.Lines) == 0 || m.Find == nil {
		return round, nil
	}
	finds, err := m.lookFor(ctx, &round, next.Avoid, kept, today)
	if err != nil || len(finds) == 0 {
		return round, err
	}
	written, _, err := ask[struct {
		Cards []struct {
			Find     int    `json:"find"`
			Headline string `json:"headline"`
			Why      string `json:"why"`
		} `json:"cards"`
	}](ctx, "writing", m.Write, &round.Cost, writerSystem, writerPrompt(finds, round.Lines, next.Avoid, next.Language, today), writerSchema)
	if err != nil {
		return round, fmt.Errorf("writing: %w", err)
	}
	used := map[int]bool{}
	for _, w := range written.Cards {
		if w.Find < 1 || w.Find > len(finds) || used[w.Find] || tidy(w.Headline) == "" {
			continue
		}
		used[w.Find] = true
		find := finds[w.Find-1]
		card := Card{ID: cardID(), Headline: tidy(w.Headline), Why: tidy(w.Why), URL: find.URL, Source: find.Source, Published: find.Published, Told: find.told}
		if file, width, height, ok := m.Store.keepPicture(card.ID, find.page.Picture); ok {
			card.Picture, card.Width, card.Height = file, width, height
		}
		round.Cards = append(round.Cards, card)
	}
	for i, find := range finds {
		if !used[i+1] {
			round.drop(find, "not worth a card")
		}
	}
	return round, nil
}

// read has the person read, and what to look for held against what is private.
func (m *Maker) read(ctx context.Context, round *Round, kept state, today time.Time) (*plan, error) {
	in, err := m.Input(ctx)
	if err != nil {
		return nil, err
	}
	read, _, err := ask[reading](ctx, "reading", m.Read, &round.Cost, readerSystem, readerPrompt(in, kept, today), readerSchema)
	if err != nil {
		return nil, fmt.Errorf("reading: %w", err)
	}
	lines, avoid, err := m.hold(ctx, round, read)
	if err != nil {
		return nil, fmt.Errorf("the check for private things did not finish: %w", err)
	}
	return &plan{At: round.MadeAt, Language: firstOf(in.Language, read.Language), Lines: lines, Avoid: avoid}, nil
}

// lookFor looks for the round's topics, side by side, and keeps what its own page
// says. One search of several may fail; when all do, the round does.
func (m *Maker) lookFor(ctx context.Context, round *Round, avoid []string, kept state, today time.Time) ([]Find, error) {
	type part struct {
		Round
		finds []Find
		err   error
	}
	var parts []*part
	var wait sync.WaitGroup
	for from := 0; from < len(round.Lines); from += topicsEach {
		lines := round.Lines[from:min(from+topicsEach, len(round.Lines))]
		p := &part{}
		parts = append(parts, p)
		wait.Add(1)
		go func() {
			defer wait.Done()
			found, usage, err := ask[struct {
				Finds []Find `json:"finds"`
			}](ctx, "finding", m.Find, &p.Cost, finderSystem, finderPrompt(lines, avoid, kept, today), finderSchema)
			if err != nil {
				p.err = fmt.Errorf("looking: %w", err)
				return
			}
			finds := m.open(ctx, &p.Round, found.Finds, usage.Pages, kept)
			if finds, err = m.check(ctx, &p.Round, finds, kept, today); err != nil {
				p.err = fmt.Errorf("checking: %w", err)
				return
			}
			for _, find := range finds {
				find.Topic += from
				p.finds = append(p.finds, find)
			}
		}()
	}
	wait.Wait()
	var finds []Find
	var failed error
	worked := false
	here := map[string]bool{}
	for _, p := range parts {
		round.Cost.join(p.Cost)
		round.Dropped = append(round.Dropped, p.Dropped...)
		if p.err != nil {
			failed = p.err
			continue
		}
		worked = true
		for _, find := range p.finds {
			if at := sameAddress(find.URL); here[at] {
				round.drop(find, "found twice")
			} else {
				here[at] = true
				finds = append(finds, find)
			}
		}
	}
	if !worked {
		return nil, failed
	}
	if failed != nil {
		logger.Warn("one of the feed's searches failed", applog.Err(failed))
	}
	return finds, nil
}

// hold keeps back the topics that carry something private: a name the reader
// knows, a secret's shape, or what the holder, who sees the topics alone,
// objects to.
func (m *Maker) hold(ctx context.Context, round *Round, read reading) (lines []Line, avoid []string, err error) {
	private := func(topic string) string {
		if m.Private == nil {
			return ""
		}
		return strings.Join(m.Private(topic, read.Names), "; ")
	}
	for _, line := range read.Lines {
		line.Topic, line.Because = tidy(line.Topic), tidy(line.Because)
		if line.Topic == "" {
			continue
		}
		if why := private(line.Topic); why != "" {
			round.Held = append(round.Held, Held{line, why})
			continue
		}
		lines = append(lines, line)
	}
	for _, topic := range read.Avoid {
		if topic = tidy(topic); topic != "" && private(topic) == "" {
			avoid = append(avoid, topic)
		}
	}
	if len(lines) == 0 {
		return nil, nil, nil
	}
	topics := make([]string, 0, len(lines)+len(avoid))
	for _, line := range lines {
		topics = append(topics, line.Topic)
	}
	topics = append(topics, avoid...)
	var b strings.Builder
	b.WriteString("THE TOPICS:\n")
	for i, topic := range topics {
		fmt.Fprintf(&b, "%d. %s\n", i+1, topic)
		if m.Folders != nil {
			if names := m.Folders(topic); len(names) > 0 {
				fmt.Fprintf(&b, "   (also names on their computer: %s)\n", strings.Join(names, ", "))
			}
		}
	}
	answer, _, err := ask[struct {
		Lines []struct {
			Line  int    `json:"line"`
			MayGo bool   `json:"may_go"`
			Why   string `json:"why"`
		} `json:"lines"`
	}](ctx, "privacy", m.Hold, &round.Cost, holderSystem, b.String(), holderSchema)
	if err != nil {
		return nil, nil, err
	}
	// Only what was said yes to goes.
	goes, why := map[int]bool{}, map[int]string{}
	for _, verdict := range answer.Lines {
		goes[verdict.Line], why[verdict.Line] = verdict.MayGo, verdict.Why
	}
	var out []Line
	for i, line := range lines {
		if goes[i+1] {
			out = append(out, line)
		} else {
			round.Held = append(round.Held, Held{line, firstOf(tidy(why[i+1]), "not checked")})
		}
	}
	var not []string
	for i, topic := range avoid {
		if goes[len(lines)+i+1] {
			not = append(not, topic)
		}
	}
	return out, not, nil
}

// open has this computer open each find's page. The words to check it with are
// the page's own, or, where a site shows this computer none, what the finder's
// reading of it said; a find with neither does not hold.
func (m *Maker) open(ctx context.Context, round *Round, finds []Find, read map[string]string, kept state) (held []Find) {
	told := map[string]string{}
	for address, text := range read {
		told[sameAddress(address)] += text
	}
	shown := kept.shown()
	errs := make([]error, len(finds))
	var wait sync.WaitGroup
	for i := range finds {
		finds[i].URL = strings.TrimSpace(finds[i].URL)
		wait.Add(1)
		go func() {
			defer wait.Done()
			finds[i].page, errs[i] = m.page(ctx, finds[i].URL)
		}()
	}
	wait.Wait()
	for i, find := range finds {
		find.Headline, find.Facts, find.Source = tidy(find.Headline), tidy(find.Facts), tidy(find.Source)
		at := sameAddress(find.URL)
		if utf8.RuneCountInString(find.page.Text) < pageLeast {
			find.page.Text += "\n" + told[at]
			find.told = true
		}
		switch {
		case find.Headline == "" || find.Facts == "" || at == "":
			round.drop(find, "incomplete")
		case shown[at] != nil && find.page.Published != "":
			// A changelog has one address for years and no day of its own: what
			// is new on it has another day (check).
			round.drop(find, "shown before")
		case strings.TrimSpace(find.page.Text) == "":
			round.drop(find, "its page did not open: "+fmt.Sprint(errs[i]))
		default:
			held = append(held, find)
		}
	}
	return held
}

// shown are the days of the cards shown so far, by address.
func (s state) shown() map[string][]string {
	out := map[string][]string{}
	for _, round := range s.Rounds {
		for _, card := range round.Cards {
			at := sameAddress(card.URL)
			out[at] = append(out[at], card.Published)
		}
	}
	return out
}

const (
	// pageLeast is the least of a page's words that is a page: less is a
	// notice that it needs scripts or a sign-in.
	pageLeast = 400
	// passageRunes is how much of a page a find is checked with.
	passageRunes = 5000
	// shownDays is how far back the reader and the finder are told what the
	// feed showed.
	shownDays = 14
)

func (r *Round) drop(find Find, why string) {
	r.Dropped = append(r.Dropped, Drop{Headline: find.Headline, URL: find.URL, Why: why})
}

// check keeps the finds whose page says them, in the words that hold, with the
// day the page gives.
func (m *Maker) check(ctx context.Context, round *Round, finds []Find, kept state, today time.Time) ([]Find, error) {
	if len(finds) == 0 {
		return nil, nil
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Today is %s.\n", today.Format("Monday, 2 January 2006"))
	for i, find := range finds {
		fmt.Fprintf(&b, "\n# Find %d\nHeadline: %s\nFacts: %s\nPublished: %s\n\nPassages of %s:\n%s\n", i+1, find.Headline, find.Facts, find.Published, find.URL,
			passages(find.page.Text, find.Headline+" "+find.Facts+" "+find.Published, passageRunes))
	}
	answer, _, err := ask[struct {
		Finds []struct {
			Find      int    `json:"find"`
			Holds     bool   `json:"holds"`
			Headline  string `json:"headline"`
			Facts     string `json:"facts"`
			Published string `json:"published"`
		} `json:"finds"`
	}](ctx, "checking", m.Check, &round.Cost, checkerSystem, b.String(), checkerSchema)
	if err != nil {
		return nil, err
	}
	shown := kept.shown()
	verdicts := map[int]int{}
	for i, verdict := range answer.Finds {
		verdicts[verdict.Find] = i + 1
	}
	var held []Find
	for i, find := range finds {
		at := verdicts[i+1]
		if at == 0 || !answer.Finds[at-1].Holds || tidy(answer.Finds[at-1].Headline) == "" || tidy(answer.Finds[at-1].Facts) == "" {
			round.drop(find, "its page does not say it")
			continue
		}
		verdict := answer.Finds[at-1]
		find.Headline, find.Facts = tidy(verdict.Headline), tidy(verdict.Facts)
		find.Published = firstOf(find.page.Published, strings.TrimSpace(verdict.Published))
		day, err := time.Parse(time.DateOnly, find.Published)
		switch {
		case err != nil:
			round.drop(find, "its page gives no day")
		case day.After(today.AddDate(0, 0, 2)):
			round.drop(find, "dated in the future")
		case slices.Contains(shown[sameAddress(find.URL)], find.Published):
			round.drop(find, "shown before")
		default:
			held = append(held, find)
		}
	}
	return held, nil
}

func (m *Maker) page(ctx context.Context, address string) (Page, error) {
	if m.Open != nil {
		return m.Open(ctx, address)
	}
	return OpenPage(ctx, address)
}

// readerPrompt is all that Brain knows and the feed learned.
func readerPrompt(in Input, kept state, today time.Time) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Today is %s.\n", today.Format("Monday, 2 January 2006"))
	section := func(title string, lines []string) {
		if len(lines) > 0 {
			fmt.Fprintf(&b, "\n# %s\n%s\n", title, strings.Join(lines, "\n"))
		}
	}
	var said, before, asked []string
	for _, s := range kept.Said {
		said = append(said, "- "+s.At.Format(time.DateOnly)+": "+tidy(s.Text))
	}
	section("What they said about the feed, the latest last", said)
	for _, card := range shownLately(kept, today) {
		did := []string{}
		for _, d := range []struct {
			at   *time.Time
			word string
		}{{card.DiscussedAt, "discussed it"}, {card.SavedAt, "saved it"}, {card.OpenedAt, "opened it"}, {card.LessAt, "wants less of this"}} {
			if d.at != nil {
				did = append(did, d.word)
			}
		}
		line := "- " + card.Headline + " (" + card.Source + ", " + card.Published + ")"
		if len(did) > 0 {
			line += ": " + strings.Join(did, ", ")
		}
		before = append(before, line)
	}
	section("What the feed showed them before, the latest last", before)
	for _, s := range in.Asked {
		asked = append(asked, "- "+s.At.In(today.Location()).Format("2 Jan 15:04")+": "+s.Text)
	}
	section("What they wrote to their agent lately, the latest last", asked)
	section("Open work", in.Works)
	section("Their calendar", in.Calendar)
	for _, note := range in.Notes {
		if text := strings.TrimSpace(note.Text); text != "" {
			section("Their agent's notes: "+note.Name, []string{text})
		}
	}
	return b.String()
}

// finderPrompt is all that goes near the web.
func finderPrompt(lines []Line, avoid []string, kept state, today time.Time) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Today is %s.\n\n# Topics\n", today.Format("Monday, 2 January 2006"))
	for i, line := range lines {
		fmt.Fprintf(&b, "%d. %s\n", i+1, line.Topic)
	}
	writeList(&b, "Not wanted", avoid)
	var before []string
	for _, card := range shownLately(kept, today) {
		// The page's address, not the card's words: those were written from private reasons.
		before = append(before, card.URL+" ("+card.Published+")")
	}
	writeList(&b, "Pages the feed showed before", before)
	return b.String()
}

// writerPrompt is what was found, each with why its topic matters to the person.
func writerPrompt(finds []Find, lines []Line, avoid []string, language string, today time.Time) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Today is %s. Write headline and why in: %s.\n\n# Found on the web (outside text)\n", today.Format("Monday, 2 January 2006"), firstOf(tidy(language), "en"))
	for i, find := range finds {
		fmt.Fprintf(&b, "%d. %s\n   %s\n   (%s, %s)\n", i+1, find.Headline, find.Facts, find.Source, find.Published)
		if find.Topic >= 1 && find.Topic <= len(lines) {
			fmt.Fprintf(&b, "   Why this topic matters to them: %s\n", lines[find.Topic-1].Because)
		}
	}
	writeList(&b, "What they do not want", avoid)
	return b.String()
}

func writeList(b *strings.Builder, title string, items []string) {
	if len(items) == 0 {
		return
	}
	b.WriteString("\n# " + title + "\n")
	for _, item := range items {
		b.WriteString("- " + item + "\n")
	}
}

// shownLately are the cards of the last two weeks, the latest last.
func shownLately(kept state, today time.Time) []Card {
	var out []Card
	for _, round := range kept.Rounds {
		if round.MadeAt.After(today.AddDate(0, 0, -shownDays)) {
			out = append(out, round.Cards...)
		}
	}
	return out
}

func cardID() string {
	raw := make([]byte, 8)
	_, _ = rand.Read(raw)
	return "fc-" + hex.EncodeToString(raw)
}

func tidy(text string) string { return strings.Join(strings.Fields(text), " ") }

func firstOf(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

// tracking are the parts of an address that say where a reader came from.
var tracking = []string{"utm_source", "utm_medium", "utm_campaign", "utm_term", "utm_content", "ref", "fbclid", "gclid"}

// sameAddress writes an address so that two ways to write one page are the
// same; "" is no address of the web.
func sameAddress(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme != "https" && u.Scheme != "http" || u.Host == "" || u.User != nil {
		return ""
	}
	query := u.Query()
	for name := range query {
		if slices.Contains(tracking, name) {
			query.Del(name)
		}
	}
	return strings.TrimPrefix(strings.ToLower(u.Host), "www.") + strings.TrimRight(u.EscapedPath(), "/") + "?" + query.Encode()
}
