package feed

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/daoleno/mewla/daemon/applog"
)

//go:embed taker.md
var takerSystem string

//go:embed gate.md
var gateSystem string

const (
	takerSchema = `{"type":"object","additionalProperties":false,"required":["nothing_new","language","things"],"properties":{"nothing_new":{"type":"boolean"},"language":{"type":"string"},"things":{"type":"array","items":` +
		`{"type":"object","additionalProperties":false,"required":["headline","facts","personal","url","talk","published"],"properties":{` +
		`"headline":{"type":"string"},"facts":{"type":"string"},"personal":{"type":"boolean"},"url":{"type":"string","description":"the address or empty"},"talk":{"type":"string","description":"https address or empty"},"published":{"type":"string","description":"YYYY-MM-DD or empty"}}}}}}`
	gateSchema = `{"type":"object","additionalProperties":false,"required":["addresses"],"properties":{"addresses":{"type":"array","items":` +
		`{"type":"object","additionalProperties":false,"required":["address","is"],"properties":{"address":{"type":"integer"},"is":{"type":"string","enum":["page","personal","unclear"]}}}}}}`
)

const (
	// resultGood is how long a result waits for a computer that was off; an
	// older one goes to the chat. resultKnown is how long its round is sure to
	// be kept: before that nothing is known of it.
	resultGood  = 7 * 24 * time.Hour
	resultKnown = (daysKept - 1) * 24 * time.Hour
	// resultRunes is how much of a result is read, resultThings how many of its things are opened.
	resultRunes  = 40_000
	resultThings = 12
)

// Result is what one run of a scheduled action brought.
type Result struct {
	From
	// Task is what the person has done, in a line; Text the result, which
	// stays on this computer; At when it was finished.
	Task string
	Text string
	At   time.Time
}

// taken is a result taken apart.
type taken struct {
	NothingNew bool    `json:"nothing_new"`
	Language   string  `json:"language"`
	Things     []thing `json:"things"`
}

type thing struct {
	Find
	Personal bool `json:"personal"`
}

// takeResults makes a round of each result the feed has not taken yet. One it
// can make nothing of goes to the chat, and so does each while nobody opened the
// feed; with the feed off all that the person has not looked at: no result is lost.
func (m *Maker) takeResults(ctx context.Context, kept state, zone *time.Location) {
	if m.Results == nil {
		return
	}
	now := m.now()
	results := m.Results(now.Add(-resultKnown))
	m.dropStale(kept, results)
	for _, result := range results {
		if kept.took(result.From) {
			continue
		}
		if !kept.Enabled || kept.Unopened || now.Sub(result.At) > resultGood {
			_ = m.toChat(result.From)
			continue
		}
		if now, err := m.Store.now(); err != nil || now.Alone {
			continue // it waits until they are there again
		}
		if m.takeResult(ctx, result, zone); ctx.Err() != nil {
			return
		}
	}
	if kept.Enabled {
		return
	}
	for _, round := range kept.Rounds {
		if round.From != nil && round.SeenAt == nil && m.toChat(*round.From) == nil {
			if err := m.Store.takeOut(round.ID, now); err != nil {
				logger.Error("the feed cannot be kept", applog.Err(err))
			}
		}
	}
}

func (m *Maker) toChat(from From) error {
	err := m.ToChat(from)
	if err != nil {
		logger.Error("a result cannot be given to the chat", applog.Err(err))
	}
	return err
}

func (s state) took(from From) bool {
	return slices.ContainsFunc(s.Rounds, func(round Round) bool { return round.From != nil && round.From.Run == from.Run })
}

// takeOut removes a round and its pictures; what it cost was paid.
func (s *Store) takeOut(id string, at time.Time) error {
	var gone []Card
	err := s.change(func(kept *state) error {
		kept.Rounds = slices.DeleteFunc(kept.Rounds, func(round Round) bool {
			if round.ID != id {
				return false
			}
			gone = append(gone, round.Cards...)
			kept.lose(round.Cost, at)
			return true
		})
		return nil
	})
	if err == nil {
		s.forget(gone)
	}
	return err
}

// dropStale gives up the steps kept of a result that is not to be taken any more.
func (m *Maker) dropStale(kept state, results []Result) {
	u := m.Store.readKept(m.Store.resultPath())
	if u == nil {
		return
	}
	var err error
	switch {
	case u.From != nil && kept.took(*u.From):
		err = os.Remove(m.Store.resultPath()) // what it cost is in its round
	case u.From == nil || !slices.ContainsFunc(results, func(result Result) bool { return result.Run == u.From.Run }):
		err = m.Store.drop(m.Store.resultPath(), m.now())
	}
	if err != nil {
		logger.Error("the feed's unfinished result cannot be dropped", applog.Err(err))
	}
}

// takeResult makes a round of one result, or gives it to the chat. What was
// paid for is kept until one of the two is done.
func (m *Maker) takeResult(ctx context.Context, result Result, zone *time.Location) {
	making, done := m.begin(ctx)
	defer done()
	round, has, err := m.MakeOf(making, result, zone)
	if ctx.Err() != nil {
		// The daemon stops: the next one goes on from the steps that are done.
		m.Store.forget(round.Cards)
		return
	}
	if err == nil && has && m.Store.Enabled() {
		logger.Info("the feed took a result", "cards", len(round.Cards), "more", round.More, "dropped", len(round.Dropped), "usd", round.Cost.USD, "seconds", round.Cost.Seconds)
		// Also a round without cards is kept: it says that there was nothing new, and what that cost.
		if err := m.Store.Keep(round); err != nil {
			m.Store.forget(round.Cards)
			logger.Error("the feed cannot be kept", applog.Err(err))
		}
		return
	}
	m.Store.forget(round.Cards)
	if err != nil {
		logger.Warn("the feed could not take a result", applog.Err(err), "usd", round.Cost.USD)
	}
	if m.toChat(result.From) != nil {
		return
	}
	if err := m.Store.drop(m.Store.resultPath(), m.now()); err != nil {
		logger.Error("the feed cannot be kept", applog.Err(err))
	}
}

var (
	errResultFailed   = errors.New("it failed before")
	errResultPersonal = errors.New("it is about the person alone")
)

// MakeOf makes the round of a result, or goes on with it, and does not keep it.
// has says whether the feed answers for the result: it has cards, or there was
// nothing new to tell.
func (m *Maker) MakeOf(ctx context.Context, result Result, zone *time.Location) (round Round, has bool, err error) {
	started := m.now()
	round = Round{MadeAt: started, From: &result.From, Cards: []Card{}}
	kept, err := m.Store.now()
	if err != nil {
		return round, false, err
	}
	u := m.Store.readKept(m.Store.resultPath())
	if u == nil || u.From == nil || u.From.Run != result.Run {
		u = &unfinished{ID: started.Format("20060102T150405.000Z"), At: started, From: &result.From}
	}
	u.stopped()
	round.ID = u.ID
	before := u.Cost.Seconds
	seconds := func() int { return before + int(m.now().Sub(started).Seconds()) }
	u.keep = func() {
		u.Cost.Seconds = seconds()
		if err := m.Store.keepUnfinished(u); err != nil {
			logger.Error("a result cannot be kept while its cards are made", applog.Err(err))
		}
	}
	defer func() {
		if err != nil && ctx.Err() == nil {
			// It is for the chat, also when that cannot take it now: nothing is asked again.
			u.done(func() { u.Failed = true })
		}
		round.Cost = u.Cost
		round.Cost.Seconds = seconds()
	}()
	if u.Failed {
		return round, false, errResultFailed
	}
	if u.Taken == nil {
		text := []rune(result.Text)
		took, err := ask[taken](ctx, u, "taking apart", m.Write, takerSystem,
			fmt.Sprintf("# The task\n%s\n%s\n\n# The result\n%s", tidy(result.Title), tidy(result.Task), string(text[:min(len(text), resultRunes)])), takerSchema)
		if err != nil {
			return round, false, fmt.Errorf("taking a result apart: %w", err)
		}
		u.done(func() { u.Taken = &took })
	}
	if u.Taken.NothingNew && len(u.Taken.Things) == 0 {
		return round, true, nil
	}
	if len(u.Searches) == 0 {
		finds, dropped, err := m.gate(ctx, u, result.Text)
		if err != nil {
			return round, false, err
		}
		u.done(func() { u.Searches = []*search{{Found: true, Finds: finds, Dropped: dropped}} })
	}
	if zone == nil {
		zone = time.Local
	}
	today := started.In(zone)
	s := u.Searches[0]
	if !s.Checked {
		u.done(func() { u.Cost.Pages += len(s.Finds) })
		finds, dropped := m.open(ctx, slices.Clone(s.Finds), kept)
		if ctx.Err() != nil {
			return round, false, ctx.Err()
		}
		finds, not, err := m.check(ctx, u, finds, kept, today)
		if err != nil {
			return round, false, fmt.Errorf("checking: %w", err)
		}
		for i := range finds {
			// Their agent chose the page and the order.
			finds[i].Retold, finds[i].First = false, ""
		}
		u.done(func() { s.Checked, s.Finds, s.Dropped = true, finds, slices.Concat(s.Dropped, dropped, not) })
	}
	round.Lines = []Line{{Topic: result.Title, Because: "They have an agent bring it to them, so all of it was chosen for them: " + tidy(result.Task)}}
	finds := slices.Clone(s.Finds)
	for i := range finds {
		finds[i].because, finds[i].language = round.Lines[0].Because, u.Taken.Language
	}
	if err := m.write(ctx, u, finds, true, kept, today); err != nil {
		return round, false, err
	}
	round.Cards, round.Dropped = append(round.Cards, u.Cards...), slices.Concat(s.Dropped, u.Dropped)
	told := 0
	for _, drop := range round.Dropped {
		if drop.Why == shownBefore {
			told++
		}
	}
	round.More = max(0, len(u.Taken.Things)-len(round.Cards)-told)
	// All of it was in the feed before: that is no loss.
	return round, len(round.Cards) > 0 || told > 0 && round.More == 0, nil
}

// gate says which of a result's addresses this computer may open. The text can
// come from anywhere, the person's own mail too, and a link there may act on
// being opened: only what is an ordinary public page by its shape and by a
// reading of the address goes. One thing that is about the person alone, and
// nothing of the result is opened: it is for the chat.
func (m *Maker) gate(ctx context.Context, u *unfinished, text string) (finds []Find, dropped []Drop, err error) {
	if slices.ContainsFunc(u.Taken.Things, func(thing thing) bool { return thing.Personal }) {
		return nil, nil, errResultPersonal
	}
	drop := func(find Find, why string) {
		dropped = append(dropped, Drop{Headline: find.Headline, URL: find.URL, Why: why})
	}
	var b strings.Builder
	b.WriteString("THE ADDRESSES:\n")
	var asked []*string
	for _, thing := range u.Taken.Things {
		find := thing.Find
		find.Topic, find.URL, find.Talk = 1, strings.TrimSpace(find.URL), strings.TrimSpace(find.Talk)
		switch {
		case find.URL == "":
			drop(find, "the result gives no address")
			continue
		case !strings.Contains(text, find.URL):
			drop(find, "its address is not in the result")
			continue
		case !plainAddress(find.URL):
			drop(find, "its address is not one of an ordinary page")
			continue
		case len(finds) == resultThings:
			drop(find, "more than fits a round")
			continue
		}
		if !strings.Contains(text, find.Talk) || !plainAddress(find.Talk) {
			find.Talk = ""
		}
		finds = append(finds, find)
	}
	for i := range finds {
		for _, address := range []*string{&finds[i].URL, &finds[i].Talk} {
			if *address != "" {
				asked = append(asked, address)
				fmt.Fprintf(&b, "%d. %s\n   (said to be there: %s)\n", len(asked), *address, tidy(finds[i].Headline))
			}
		}
	}
	if len(asked) == 0 {
		return nil, dropped, nil
	}
	answer, err := ask[struct {
		Addresses []struct {
			Address int    `json:"address"`
			Is      string `json:"is"`
		} `json:"addresses"`
	}](ctx, u, "privacy", m.Hold, gateSystem, b.String(), gateSchema)
	if err != nil {
		return nil, nil, fmt.Errorf("the check of its addresses did not finish: %w", err)
	}
	is := map[int]string{}
	for _, verdict := range answer.Addresses {
		if verdict.Is == "personal" {
			return nil, nil, errResultPersonal
		}
		is[verdict.Address] = verdict.Is
	}
	for i, address := range asked {
		if is[i+1] != "page" {
			*address = ""
		}
	}
	open := finds[:0]
	for _, find := range finds {
		if find.URL == "" {
			drop(find, "its address may be more than a page")
			continue
		}
		open = append(open, find)
	}
	return open, dropped, nil
}

var (
	// acts are the names of places that do something, as a whole part of a
	// host or a path.
	acts = regexp.MustCompile(`(?i)^(un-?subscribe|subscribe|subscriptions?|confirm|confirmation|verify|verification|activate|activation|accept|decline|approve|rsvp|invites?|invitations?|redeem|claim|sign-?(in|up|out)|log-?(in|out)|sso|oauth2?|auth|authorize|callback|magic(-?link)?|reset(-?password)?|password|token|checkout|pay|payments?|cart|orders?|bookings?|cancel|delete|remove|opt-?(in|out)|track|click|redirect|accounts?|preferences|settings|mail|webmail|inbox)(\.[a-z]+)?$`)
	// code is a number of the kind that is made for one receiver.
	code = regexp.MustCompile(`(?i)[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)
	word = regexp.MustCompile(`[A-Za-z0-9]+`)
	// place is the value by which some sites name an article or a discussion.
	place = regexp.MustCompile(`^[A-Za-z0-9_-]{1,16}$`)
)

// plainAddress says whether an address has the shape of an ordinary page:
// nothing that acts, no code for one receiver, and of a query only what names
// the page (news.ycombinator.com/item?id=1).
func plainAddress(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" && u.Scheme != "http" || u.Hostname() == "" || u.Port() != "" || u.User != nil {
		return false
	}
	query := u.Query()
	for name, values := range query {
		switch {
		case slices.Contains(tracking, name):
		case (name == "id" || name == "v" || name == "p") && len(values) == 1 && place.MatchString(values[0]):
		default:
			return false
		}
	}
	for _, part := range slices.Concat(strings.Split(u.Hostname(), "."), strings.Split(u.Path, "/")) {
		if acts.MatchString(part) || code.MatchString(part) {
			return false
		}
		for _, one := range word.FindAllString(part, -1) {
			if len(one) >= 20 && strings.ContainsAny(one, "0123456789") && strings.Trim(one, "0123456789") != "" {
				return false
			}
		}
	}
	return true
}

// Unread says whether the last result of an item waits in the feed unseen.
func (m *Maker) Unread(item string) bool {
	kept, err := m.Store.now()
	if err != nil || !kept.Enabled {
		return false
	}
	for _, round := range slices.Backward(kept.Rounds) {
		if round.From != nil && round.From.Item == item {
			return round.SeenAt == nil
		}
	}
	return false
}
