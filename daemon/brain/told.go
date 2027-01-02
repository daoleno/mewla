package brain

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/daoleno/mewla/daemon/applog"
	"github.com/daoleno/mewla/daemon/asks"
)

// What is new on the Work page is what Brain told the person in Chat and they
// have not seen: Brain writes to them only for a result, trouble or a choice,
// so the page does not judge again what matters. A reply tells of a Work when
// it links it (reply_parts.go), never by the turn it was written in: a turn
// that handled one Work's event also answers whatever else came up.
//
// Seen is one state for the person, whichever app they looked on, and only
// what an app says was in front of them is: in doubt a Work stays new.

// Told is a reply that told the person of a Work and that they have not seen.
type Told struct {
	At time.Time `json:"at"`
	// MessageID is the reply's timeline row, as Chat names it.
	MessageID string `json:"message_id"`
}

// toldFile is a state file of its own, as thingsFile is.
type toldFile struct {
	// ReadTo is a timeline row up to which replies are read.
	ReadTo int64 `json:"read_to"`
	// Unseen is, for each Work, every reply about it not seen yet, the latest
	// last. It is new until none is left: a short later one says nothing of
	// whether the result before it was read.
	Unseen map[string][]Told `json:"unseen"`
	// Read is when each reply read for news was written: a rewrite of the
	// timeline gives old replies new rows, and none is news twice.
	Read map[string]time.Time `json:"read"`
}

func (file toldFile) clone() toldFile {
	next := toldFile{ReadTo: file.ReadTo, Unseen: maps.Clone(file.Unseen), Read: maps.Clone(file.Read)}
	for id, told := range next.Unseen {
		next.Unseen[id] = slices.Clone(told)
	}
	return next
}

// settle takes the replies seen of a Work out of what is new.
func (file toldFile) settle(workID string, seen func(Told) bool) {
	left := slices.DeleteFunc(file.Unseen[workID], seen)
	if len(left) == 0 {
		delete(file.Unseen, workID)
		return
	}
	file.Unseen[workID] = left
}

func (file toldFile) count() (n int) {
	for _, told := range file.Unseen {
		n += len(told)
	}
	return n
}

// toldKept is how long an unseen reply keeps its Work under New, and how long
// a reply is remembered as read: an older one is not news.
const toldKept = 30 * 24 * time.Hour

func (s *Store) toldPath() string { return filepath.Join(s.statePath(), "told.json") }

// loadToldLocked reads the file once; without one, what stands in Chat already
// is not news.
func (s *Store) loadToldLocked() error {
	if s.told != nil {
		return nil
	}
	raw, err := os.ReadFile(s.toldPath())
	if errors.Is(err, os.ErrNotExist) {
		s.told = &toldFile{ReadTo: -1, Unseen: map[string][]Told{}, Read: map[string]time.Time{}}
		return nil
	}
	if err != nil {
		return err
	}
	var file toldFile
	if err := json.Unmarshal(raw, &file); err != nil {
		return fmt.Errorf("decode what Brain told: %w", err)
	}
	if file.Unseen == nil {
		file.Unseen = map[string][]Told{}
	}
	if file.Read == nil {
		file.Read = map[string]time.Time{}
	}
	s.told = &file
	return nil
}

func (s *Store) saveToldLocked(next toldFile) error {
	if err := writeJSONFile(s.toldPath(), next); err != nil {
		return err
	}
	s.told = &next
	return nil
}

// Told is every Work Brain told the person of that they have not seen, with
// the replies that did, the latest last.
func (s *Store) Told() (map[string][]Told, error) {
	s.toldMu.Lock()
	defer s.toldMu.Unlock()
	if err := s.loadToldLocked(); err != nil {
		return nil, err
	}
	return s.told.clone().Unseen, nil
}

// readTold reads the replies that landed since the last read.
func (s *Store) readTold() {
	if s == nil {
		return
	}
	s.toldMu.Lock()
	defer s.toldMu.Unlock()
	if err := s.loadToldLocked(); err != nil {
		logger.Error("could not read what Brain told", applog.Err(err))
		return
	}
	var end int64
	if err := s.db.QueryRow(`SELECT COALESCE(MAX(seq), 0) FROM timeline`).Scan(&end); err != nil {
		logger.Warn("could not read Brain's replies for news", applog.Err(err))
		return
	}
	from := s.told.ReadTo
	if from >= end {
		return
	}
	rows, err := s.db.Query(`SELECT seq, body FROM timeline WHERE seq > ? AND seq <= ? AND body LIKE '%mewla://brain/work/%' ORDER BY seq`, from, end)
	if err != nil {
		logger.Warn("could not read Brain's replies for news", applog.Err(err))
		return
	}
	next := s.told.clone()
	next.ReadTo = end
	old := s.nowUTC().Add(-toldKept)
	var replies []TimelineItem
	if err := eachReply(rows, func(_ int64, reply TimelineItem) {
		if _, read := next.Read[reply.ID]; !read && !reply.CreatedAt.Before(old) {
			next.Read[reply.ID] = reply.CreatedAt.UTC()
			replies = append(replies, reply)
		}
	}); err != nil {
		logger.Warn("could not read Brain's replies for news", applog.Err(err))
		return
	}
	if from >= 0 {
		for _, reply := range replies {
			for _, id := range s.toldOf(reply) {
				next.Unseen[id] = append(next.Unseen[id], Told{At: reply.CreatedAt.UTC(), MessageID: reply.ID})
			}
		}
	}
	maps.DeleteFunc(next.Read, func(_ string, at time.Time) bool { return at.Before(old) })
	for id, told := range next.Unseen {
		slices.SortStableFunc(told, func(a, b Told) int { return a.At.Compare(b.At) })
		next.settle(id, func(told Told) bool { return told.At.Before(old) })
	}
	changed := !maps.EqualFunc(next.Unseen, s.told.Unseen, slices.Equal)
	if from >= 0 && len(replies) == 0 && !changed {
		// Most rows tell nothing: read again after a restart, they still do not.
		s.told.ReadTo = end
		return
	}
	if err := s.saveToldLocked(next); err != nil {
		// The cursor stays: the next reply reads these again.
		logger.Error("could not keep what Brain told", applog.Err(err))
		return
	}
	if changed {
		s.broadcastWorkChange("")
	}
}

// toldOf is the Works a reply tells of: those it links with words of its own.
// An ask is Needs you, not news, and a Work handed out since the person's last
// message with nothing back yet is Brain saying it began.
func (s *Store) toldOf(reply TimelineItem) []string {
	links := mewlaWorkLink.FindAllStringSubmatch(reply.Body, -1)
	if len(links) == 0 {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	database := s.readPresentationLocked()
	var asked time.Time
	var out []string
	for index := range database.BrainWork {
		item := &database.BrainWork[index]
		if readOnceWork(item.ID) || slices.Contains(out, item.ID) ||
			!slices.ContainsFunc(links, func(link []string) bool { return linksWork(link[1], item.ID) }) {
			continue
		}
		if text, about := replyFor(reply.Body, map[string]bool{item.ID: true}, false, nil); !about || !saysMoreThanAsks(text) {
			continue
		}
		if asked.IsZero() {
			asked = s.lastAskedBeforeLocked(reply)
		}
		if !item.CreatedAt.Before(asked) && item.Status != WorkDone {
			own, err := s.workImageLocked(item.ID)
			if err != nil {
				logger.Warn("could not read a Work's events", applog.Work(item.ID), applog.Err(err))
			}
			if !slices.ContainsFunc(own.BrainWorkEvents, func(event WorkEvent) bool {
				return event.WorkID == item.ID && isResultEvent(event.Kind)
			}) {
				continue
			}
		}
		out = append(out, item.ID)
	}
	return out
}

// saysMoreThanAsks reports words outside the ask blocks and the Works' links.
func saysMoreThanAsks(text string) bool {
	cut := cutReply(asks.Shown(text, false))
	for index, line := range cut.lines {
		if slices.ContainsFunc(cut.asks, func(ask replyHeading) bool { return index >= ask.from && index < ask.to }) || replyRule.MatchString(line) {
			continue
		}
		if _, rest, ok := workHeading(strings.TrimLeft(replyATX.ReplaceAllString(line, ""), " \t")); ok {
			line = rest
		}
		if !quiet(strings.Trim(line, "*_ \t#")) {
			return true
		}
	}
	return false
}

// lastAskedBeforeLocked is when the person last wrote in the reply's thread
// before it. The caller holds s.mu.
func (s *Store) lastAskedBeforeLocked(reply TimelineItem) time.Time {
	if err := s.loadTimelineCacheLocked(); err != nil {
		return reply.CreatedAt
	}
	for index := len(s.timelineCache.items) - 1; index >= 0; index-- {
		item := &s.timelineCache.items[index]
		if item.Kind == timelineKindUserMessage && item.ThreadID == reply.ThreadID && item.Origin != TimelineOriginProvider && !item.CreatedAt.After(reply.CreatedAt) {
			return item.CreatedAt
		}
	}
	return time.Time{}
}

// SeenTold records the replies an app says the person saw, by the Work each
// was seen for: in Chat, under New, or by opening the Work. Those words may
// carry the Work's card (chat_cards.go), so its result is read with them,
// unless it came back after they were written.
func (s *Store) SeenTold(seen map[string][]string) (changed bool, err error) {
	last := map[string]time.Time{}
	changed, err = s.settleTold(func(file toldFile) {
		for id, messages := range seen {
			id = strings.TrimSpace(id)
			file.settle(id, func(told Told) bool {
				if !slices.Contains(messages, told.MessageID) {
					return false
				}
				if told.At.After(last[id]) {
					last[id] = told.At
				}
				return true
			})
		}
	})
	if err != nil {
		return changed, err
	}
	for id, at := range last {
		_, markErr := s.markWorkCardsRead(id, at)
		err = errors.Join(err, markErr)
	}
	return changed, err
}

// SeenAllTold settles all news of one Work: an app from before SeenTold read
// its result, and cannot say which replies were in front of the person.
func (s *Store) SeenAllTold(workID string) (changed bool, err error) {
	return s.settleTold(func(file toldFile) { delete(file.Unseen, strings.TrimSpace(workID)) })
}

func (s *Store) settleTold(settle func(file toldFile)) (changed bool, err error) {
	s.toldMu.Lock()
	defer s.toldMu.Unlock()
	if err := s.loadToldLocked(); err != nil {
		return false, err
	}
	next := s.told.clone()
	settle(next)
	if next.count() == s.told.count() {
		return false, nil
	}
	return true, s.saveToldLocked(next)
}

// SeenTold records it and says whether anything was news until now.
func (s *Service) SeenTold(seen map[string][]string) (bool, error) {
	if s == nil || s.store == nil {
		return false, fmt.Errorf("brain service is not configured")
	}
	return s.store.SeenTold(seen)
}

// endedWork is a Work that ended, as New and Done need it.
type endedWork struct {
	CreatedAt time.Time  `json:"created_at,omitzero"`
	ID        string     `json:"id"`
	Title     string     `json:"title"`
	Shown     *WorkShown `json:"shown,omitempty"`
	At        time.Time  `json:"at"`
	Done      bool       `json:"done"`
	// Own: Mewla made it itself (programWork), so it is nothing the person asked for.
	Own bool `json:"own,omitempty"`
}

// doneKept is how long the Work page keeps what is done.
const doneKept = 7 * 24 * time.Hour

// endedWorks are the Works that ended since a time, and the ended ones among
// ids whenever they did.
func (s *Store) endedWorks(since time.Time, ids map[string][]Told) []endedWork {
	s.mu.Lock()
	var found []Work
	database := s.readPresentationLocked()
	for index := range database.BrainWork {
		item := &database.BrainWork[index]
		if item.Status != WorkDone && item.Status != WorkCancelled {
			continue
		}
		if _, told := ids[item.ID]; told || item.Status == WorkDone && item.UpdatedAt.After(since) {
			work := Work{ID: item.ID, Title: item.Title, Status: item.Status, ContextRef: item.ContextRef, UpdatedAt: item.UpdatedAt, CreatedAt: item.CreatedAt}
			if shown := item.Shown; shown != nil {
				// Hundreds end in a week: only what a row says is copied.
				work.Shown = &WorkShown{Title: shown.Title, State: shown.State, Line: shown.Line, Project: shown.Project}
			}
			found = append(found, work)
		}
	}
	s.mu.Unlock()
	out := make([]endedWork, 0, len(found))
	for _, item := range found {
		out = append(out, endedWork{ID: item.ID, CreatedAt: item.CreatedAt.UTC(), Title: item.Title, Shown: item.Shown, At: item.UpdatedAt.UTC(), Done: item.Status == WorkDone, Own: s.programWork(item)})
	}
	return out
}
