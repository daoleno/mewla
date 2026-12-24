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
// Seen is one state for the person, whichever app they looked on.

// Told is the last reply that told the person of a Work and they have not seen.
type Told struct {
	At time.Time `json:"at"`
	// MessageID is the reply's timeline row, as Chat names it.
	MessageID string `json:"message_id"`
}

// toldFile is a state file of its own, as thingsFile is.
type toldFile struct {
	// ReadTo is the last timeline row read for replies.
	ReadTo int64           `json:"read_to"`
	Unseen map[string]Told `json:"unseen"`
}

// toldKept is how long an unseen reply keeps its Work under New.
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
		s.told = &toldFile{ReadTo: -1, Unseen: map[string]Told{}}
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
		file.Unseen = map[string]Told{}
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

// Told is every Work Brain told the person of that they have not seen.
func (s *Store) Told() (map[string]Told, error) {
	s.toldMu.Lock()
	defer s.toldMu.Unlock()
	if err := s.loadToldLocked(); err != nil {
		return nil, err
	}
	return maps.Clone(s.told.Unseen), nil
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
	next := toldFile{ReadTo: end, Unseen: maps.Clone(s.told.Unseen)}
	if from >= 0 {
		rows, err := s.db.Query(`SELECT seq, body FROM timeline WHERE seq > ? AND seq <= ? AND body LIKE '%mewla://brain/work/%' ORDER BY seq`, from, end)
		if err != nil {
			logger.Warn("could not read Brain's replies for news", applog.Err(err))
			return
		}
		var replies []TimelineItem
		if err := eachReply(rows, func(_ int64, reply TimelineItem) { replies = append(replies, reply) }); err != nil {
			logger.Warn("could not read Brain's replies for news", applog.Err(err))
			return
		}
		for _, reply := range replies {
			for _, id := range s.toldOf(reply) {
				next.Unseen[id] = Told{At: reply.CreatedAt.UTC(), MessageID: reply.ID}
			}
		}
	}
	old := s.nowUTC().Add(-toldKept)
	maps.DeleteFunc(next.Unseen, func(_ string, told Told) bool { return told.At.Before(old) })
	changed := !maps.Equal(next.Unseen, s.told.Unseen)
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
		if !item.CreatedAt.Before(asked) && item.Status != WorkDone && !slices.ContainsFunc(database.BrainWorkEvents, func(event WorkEvent) bool {
			return event.WorkID == item.ID && isResultEvent(event.Kind)
		}) {
			continue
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

// SeenTold records what the person has seen. With messageID they saw that
// reply in Chat: news that came in a later one stays. Without it they opened
// the Works, or saw their rows under New: all of the things they are in.
func (s *Store) SeenTold(workIDs []string, messageID string) (changed bool, err error) {
	seen := map[string]bool{}
	for _, id := range workIDs {
		seen[strings.TrimSpace(id)] = true
	}
	if messageID == "" {
		things, err := s.Things()
		if err != nil {
			return false, err
		}
		for _, thing := range things {
			if slices.ContainsFunc(thing.Works, func(work ThingWork) bool { return seen[work.ID] }) {
				for _, work := range thing.Works {
					seen[work.ID] = true
				}
			}
		}
	}
	s.toldMu.Lock()
	defer s.toldMu.Unlock()
	if err := s.loadToldLocked(); err != nil {
		return false, err
	}
	next := toldFile{ReadTo: s.told.ReadTo, Unseen: maps.Clone(s.told.Unseen)}
	maps.DeleteFunc(next.Unseen, func(id string, told Told) bool {
		return seen[id] && (messageID == "" || told.MessageID == messageID)
	})
	if len(next.Unseen) == len(s.told.Unseen) {
		return false, nil
	}
	return true, s.saveToldLocked(next)
}

// SeenTold records it and says whether anything was news until now.
func (s *Service) SeenTold(workIDs []string, messageID string) (bool, error) {
	if s == nil || s.store == nil {
		return false, fmt.Errorf("brain service is not configured")
	}
	return s.store.SeenTold(workIDs, messageID)
}

// endedWork is a Work that ended, as New and Done need it.
type endedWork struct {
	ID    string     `json:"id"`
	Title string     `json:"title"`
	Shown *WorkShown `json:"shown,omitempty"`
	At    time.Time  `json:"at"`
	Done  bool       `json:"done"`
	// Own: Mewla made it itself (programWork), so it is nothing the person asked for.
	Own bool `json:"own,omitempty"`
}

// doneKept is how long the Work page keeps what is done.
const doneKept = 7 * 24 * time.Hour

// endedWorks are the Works that ended since a time, and the ended ones among
// ids whenever they did.
func (s *Store) endedWorks(since time.Time, ids map[string]Told) []endedWork {
	s.mu.Lock()
	var found []Work
	database := s.readPresentationLocked()
	for index := range database.BrainWork {
		item := &database.BrainWork[index]
		if item.Status != WorkDone && item.Status != WorkCancelled {
			continue
		}
		if _, told := ids[item.ID]; told || item.Status == WorkDone && item.UpdatedAt.After(since) {
			work := Work{ID: item.ID, Title: item.Title, Status: item.Status, ContextRef: item.ContextRef, UpdatedAt: item.UpdatedAt}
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
		out = append(out, endedWork{ID: item.ID, Title: item.Title, Shown: item.Shown, At: item.UpdatedAt.UTC(), Done: item.Status == WorkDone, Own: s.programWork(item)})
	}
	return out
}
