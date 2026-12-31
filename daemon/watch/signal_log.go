package watch

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/daoleno/mewla/daemon/applog"
)

// The signal log only grows, and little of it is ever read again: rules look
// back a week, judgment at what it has not seen. So every signal has a
// signalRef in memory (what it is, and where its line is) and only the ones
// still in use have their body there (keepsLocked). Whatever asks for another
// one reads its line: slower, never different.

// signalKept is how long a signal's body stays in memory, whatever became of it.
const signalKept = 14 * 24 * time.Hour

// signalRef is one signal of the log.
type signalRef struct {
	id string
	// at is the signal's time in Unix nanoseconds.
	at     int64
	offset int64
	size   int32
	// source, kind, project and placedBy are Store.names; the project and who
	// placed the signal there are as the annotations have them.
	source, kind, project, placedBy uint16
	// gone: retracted. It is in the log and never collected again.
	gone bool
	// body is nil when only the log has it.
	body *Signal
}

// placeRefs is what may still tell where a signal without a project ran.
type placeRefs struct{ turn, work, session, cwd string }

// saidCount is what all of the person's messages are asked for, kept as they
// come and go: which Linear teams a project's sessions link, and how many
// messages to Mewla are Chinese.
type saidCount struct {
	links       map[string]map[string]int
	direct, han int
}

func (c *saidCount) add(signal *Signal, n int) {
	if signal.Source != SourceHuman {
		return
	}
	if signal.ProjectID != "" && strings.Contains(signal.Excerpt, "linear.app/") {
		for _, match := range linearIssueLink.FindAllStringSubmatch(signal.Excerpt, -1) {
			if c.links[signal.ProjectID] == nil {
				c.links[signal.ProjectID] = map[string]int{}
			}
			c.links[signal.ProjectID][match[1]] += n
		}
	}
	if signal.Kind == kindUserMessage && signal.Refs["author"] == "user" && signal.Refs["session_role"] == "direct" {
		c.direct += n
		if strings.ContainsFunc(signal.Excerpt, func(r rune) bool { return unicode.Is(unicode.Han, r) }) {
			c.han += n
		}
	}
}

func signalNanos(at time.Time) int64 {
	switch {
	case at.Year() < 1700:
		return math.MinInt64
	case at.Year() > 2200:
		return math.MaxInt64
	}
	return at.UnixNano()
}

func (s *Store) nameLocked(name string) uint16 {
	if at, ok := s.nameAt[name]; ok {
		return at
	}
	at := uint16(len(s.names))
	s.names, s.nameAt[name] = append(s.names, name), at
	return at
}

// addSignalLocked takes a signal of the log, annotated, into memory.
func (s *Store) addSignalLocked(signal Signal, offset int64, size int) {
	index := int32(len(s.refs))
	ref := signalRef{
		id: signal.ID, at: signalNanos(signal.Time), offset: offset, size: int32(size),
		source: s.nameLocked(signal.Source), kind: s.nameLocked(signal.Kind),
		project: s.nameLocked(signal.ProjectID), placedBy: s.nameLocked(signal.PlacedBy),
		body: &signal,
	}
	s.byID[signal.ID] = index
	if s.annotationLocked(signal.ID).Retracted != "" {
		ref.gone, ref.body = true, nil
		s.gone++
	} else {
		if signal.ProjectID == "" {
			s.unplaced[index] = placeRefs{turn: signal.Refs["turn"], work: signal.Refs["work"], session: signal.Refs["session"], cwd: signal.Refs["cwd"]}
		}
		s.said.add(&signal, 1)
	}
	s.refs = append(s.refs, ref)
}

// findLocked is the place of a signal that is not retracted.
func (s *Store) findLocked(id string) (int32, bool) {
	index, ok := s.byID[id]
	return index, ok && !s.refs[index].gone
}

// loadSignals reads the log. The annotations are read before it, so that a
// signal nobody needs is let go of at once.
func (s *Store) loadSignals() error {
	file, err := os.Open(s.signalsPath())
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer file.Close()
	used, now := s.evidenceLocked(), s.now()
	reader := bufio.NewReaderSize(file, 1<<20)
	var offset int64
	for {
		line, readErr := reader.ReadBytes('\n')
		if len(line) > 0 && line[len(line)-1] == '\n' {
			var signal Signal
			// A torn final line from a crash is ignored; its signal is
			// collected again because cursors are saved after appends.
			if json.Unmarshal(line, &signal) == nil && signal.ID != "" {
				if _, dup := s.byID[signal.ID]; !dup {
					annotate(&signal, s.annotationLocked(signal.ID))
					s.addSignalLocked(signal, offset, len(line))
					if ref := &s.refs[len(s.refs)-1]; !s.keepsLocked(ref, used, now) {
						ref.body = nil
					}
				}
			}
		}
		offset += int64(len(line))
		if readErr != nil {
			return nil
		}
	}
}

// evidenceLocked are the signals the problems rest on: every pass reads which
// Work each is of.
func (s *Store) evidenceLocked() map[string]bool {
	used := map[string]bool{}
	for _, problem := range s.problems {
		if problem.MergedInto == "" {
			for _, id := range problem.Evidence {
				used[id] = true
			}
		}
	}
	return used
}

// keepsLocked says whether a signal's body stays in memory: it is recent, not
// judged or settled yet, evidence of a problem, or a CI result, of which the
// rules read a workflow's whole red streak, however long ago it began. It
// decides only how fast a read is.
func (s *Store) keepsLocked(ref *signalRef, used map[string]bool, now time.Time) bool {
	if ref.gone {
		return false
	}
	switch s.names[ref.kind] {
	case kindCIFailed, kindCIPassed, kindCIWaiting:
		return true
	}
	return ref.at >= now.Add(-signalKept).UnixNano() || used[ref.id] || !judged(s.annotationLocked(ref.id)) ||
		s.names[ref.source] == SourceNotification && !settled(s.annotationLocked(ref.id))
}

func judged(annotation Annotation) bool { return annotation.Run != "" }

func settled(annotation Annotation) bool {
	return annotation.Notification != nil && !annotation.Notification.SettledAt.IsZero()
}

// Rest lets go of the bodies nothing uses any more.
func (s *Store) Rest() {
	s.mu.Lock()
	defer s.mu.Unlock()
	used, now := s.evidenceLocked(), s.now()
	for index := range s.refs {
		if ref := &s.refs[index]; ref.body != nil && !s.keepsLocked(ref, used, now) {
			ref.body = nil
		}
	}
}

// signalLocked is one signal, from memory or from its line.
func (s *Store) signalLocked(index int32) (Signal, bool) {
	signals := s.signalsLocked([]int32{index})
	return signals[0], signals[0].ID != ""
}

// signalWindow is how much of the log is read at a time.
const signalWindow = 128 << 10

// signalsLocked are the signals at indices, in that order. One whose line
// cannot be read is empty, and said in the log.
func (s *Store) signalsLocked(indices []int32) []Signal {
	out := make([]Signal, len(indices))
	var away []int
	for place, index := range indices {
		if body := s.refs[index].body; body != nil {
			out[place] = *body
		} else {
			away = append(away, place)
		}
	}
	if len(away) == 0 {
		return out
	}
	slices.SortFunc(away, func(a, b int) int { return int(indices[a] - indices[b]) })
	err := func() error {
		file, err := os.Open(s.signalsPath())
		if err != nil {
			return err
		}
		defer file.Close()
		var window []byte
		var from int64
		var failed error
		for _, place := range away {
			ref := &s.refs[indices[place]]
			at := ref.offset - from
			if at < 0 || at+int64(ref.size) > int64(len(window)) {
				size := int64(ref.size)
				if len(away) > 1 {
					size = max(size, signalWindow)
				}
				window = make([]byte, size)
				n, err := file.ReadAt(window, ref.offset)
				if err != nil && !errors.Is(err, io.EOF) {
					return err
				}
				window, from, at = window[:n], ref.offset, 0
			}
			var signal Signal
			if at+int64(ref.size) > int64(len(window)) {
				failed = fmt.Errorf("the log ends before signal %s", ref.id)
				continue
			}
			if err := json.Unmarshal(window[at:at+int64(ref.size)], &signal); err != nil || signal.ID != ref.id {
				failed = fmt.Errorf("signal %s is not at %d: %w", ref.id, ref.offset, errors.Join(err, errSignalMoved))
				continue
			}
			annotate(&signal, s.annotationLocked(signal.ID))
			out[place] = signal
		}
		return failed
	}()
	if err != nil {
		logger.Error("stored signals cannot be read", applog.Err(err))
	}
	return out
}

var errSignalMoved = errors.New("the line there is another one")

// Signals returns matching signals, newest first.
func (s *Store) Signals(filter Filter) []Signal {
	s.mu.Lock()
	defer s.mu.Unlock()
	since := int64(math.MinInt64)
	if !filter.Since.IsZero() {
		since = signalNanos(filter.Since)
	}
	var found []int32
	for index := len(s.refs) - 1; index >= 0; index-- {
		ref := &s.refs[index]
		if ref.gone || ref.at < since ||
			filter.ProjectID != "" && filter.ProjectID != s.names[ref.project] ||
			filter.Source != "" && filter.Source != s.names[ref.source] ||
			filter.Kind != "" && filter.Kind != s.names[ref.kind] {
			continue
		}
		found = append(found, int32(index))
	}
	slices.SortStableFunc(found, func(a, b int32) int {
		switch left, right := s.refs[a].at, s.refs[b].at; {
		case left > right:
			return -1
		case left < right:
			return 1
		}
		return 0
	})
	if len(found) == 0 {
		return nil
	}
	if filter.Limit > 0 && len(found) > filter.Limit {
		found = found[:filter.Limit]
	}
	return slices.DeleteFunc(s.signalsLocked(found), func(signal Signal) bool { return signal.ID == "" })
}

// SignalCount returns how many signals are stored.
func (s *Store) SignalCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.refs) - s.gone
}

// Signal returns one signal by ID.
func (s *Store) Signal(id string) (Signal, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	index, ok := s.findLocked(id)
	if !ok {
		return Signal{}, false
	}
	return s.signalLocked(index)
}

// Unjudged returns the signals judgment has not seen, oldest first.
func (s *Store) Unjudged() []Signal {
	return s.waiting(func(ref *signalRef, annotation Annotation) bool {
		// A notification is judged once its outcome is known.
		return !judged(annotation) && (s.names[ref.source] != SourceNotification || settled(annotation))
	})
}

// UnsettledNotifications are the notifications whose response window has not
// been closed, oldest first.
func (s *Store) UnsettledNotifications() []Signal {
	return s.waiting(func(ref *signalRef, annotation Annotation) bool {
		return s.names[ref.source] == SourceNotification && !settled(annotation)
	})
}

func (s *Store) waiting(match func(*signalRef, Annotation) bool) []Signal {
	s.mu.Lock()
	defer s.mu.Unlock()
	var found []int32
	for index := range s.refs {
		if ref := &s.refs[index]; !ref.gone && match(ref, s.annotationLocked(ref.id)) {
			found = append(found, int32(index))
		}
	}
	if len(found) == 0 {
		return nil
	}
	out := slices.DeleteFunc(s.signalsLocked(found), func(signal Signal) bool { return signal.ID == "" })
	slices.SortStableFunc(out, func(a, b Signal) int { return a.Time.Compare(b.Time) })
	return out
}

// UnplacedSignal is a signal without a project and what may tell its place.
type UnplacedSignal struct {
	ID                       string
	Time                     time.Time
	Turn, Work, Session, CWD string
}

// Unplaced returns the signals without a project, in the order of the log.
func (s *Store) Unplaced() []UnplacedSignal {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]UnplacedSignal, 0, len(s.unplaced))
	for index := range s.refs {
		if place, ok := s.unplaced[int32(index)]; ok {
			ref := &s.refs[index]
			out = append(out, UnplacedSignal{ID: ref.id, Time: time.Unix(0, ref.at).UTC(), Turn: place.turn, Work: place.work, Session: place.session, CWD: place.cwd})
		}
	}
	return out
}

// SignalTally is how many signals there are, per source: how each got its
// project, and which one that is.
type SignalTally struct {
	Total    int
	Placed   map[string]Placement
	Projects map[string]map[string]int
}

// Tally counts every signal.
func (s *Store) Tally() SignalTally {
	s.mu.Lock()
	defer s.mu.Unlock()
	type group struct{ source, project, placedBy uint16 }
	counts := map[group]int{}
	for index := range s.refs {
		if ref := &s.refs[index]; !ref.gone {
			counts[group{ref.source, ref.project, ref.placedBy}]++
		}
	}
	tally := SignalTally{Placed: map[string]Placement{}, Projects: map[string]map[string]int{}}
	for of, n := range counts {
		source, project := s.names[of.source], s.names[of.project]
		tally.Total += n
		placed := tally.Placed[source]
		placed.Total += n
		switch {
		case project == "":
		case s.names[of.placedBy] == PlacedByIndex:
			placed.ByIndex += n
		case s.names[of.placedBy] == PlacedByJudgment:
			placed.ByJudgment += n
		default:
			placed.AtCollection += n
		}
		tally.Placed[source] = placed
		if tally.Projects[source] == nil {
			tally.Projects[source] = map[string]int{}
		}
		tally.Projects[source][project] += n
	}
	return tally
}

// linearLinks is how often each project's sessions link an issue of a Linear
// team, by project and team key.
func (s *Store) linearLinks() map[string]map[string]int {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[string]map[string]int, len(s.said.links))
	for project, teams := range s.said.links {
		out[project] = map[string]int{}
		for key, n := range teams {
			out[project][key] = n
		}
	}
	return out
}

// directMessages is how many messages the person wrote in Sessions of their
// own, and how many of those are Chinese.
func (s *Store) directMessages() (total, han int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.said.direct, s.said.han
}
