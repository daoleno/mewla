package brain

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
)

// Thing is one matter of the person's: what they would call done on its own.
// Its Works take one row on the Work page. Brain says which thing a Work
// belongs to when it hands the Work out (ThingRef, required) and names it in
// the person's language; the person may move a Work or rename a thing, and
// what they set Brain cannot change. It is a label: no lifecycle reads it.
type Thing struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// NameByPerson: the person named it. Before is the name it had then, which
	// it has again once they clear theirs.
	NameByPerson bool        `json:"name_by_person,omitempty"`
	Before       string      `json:"name_before,omitempty"`
	Works        []ThingWork `json:"works"`
	CreatedAt    time.Time   `json:"created_at"`
	// ClosedAt is when Brain called it done, or the person closed its last
	// open Work. A thing of one Work ends with that Work; one of several stays
	// until it is closed, or its next Work.
	ClosedAt *time.Time `json:"closed_at,omitempty"`
	// ListedAt is when Brain was last told that every Work of it is closed.
	ListedAt *time.Time `json:"listed_at,omitempty"`
	// Said is how the whole thing reads (progress judge).
	Said *ThingSaid `json:"said,omitempty"`
}

// ThingWork is one Work in a thing; ByPerson says the person put it there.
type ThingWork struct {
	ID       string `json:"id"`
	ByPerson bool   `json:"by_person,omitempty"`
}

// ThingSaid is where a thing of several Works stands in a sentence and a
// word. Of is where its open Works stood then (thingStanding): once one has
// moved, the words are no longer the thing's.
type ThingSaid struct {
	Line  string `json:"line"`
	State string `json:"state,omitempty"`
	Of    string `json:"of"`
}

// ThingRef says which thing a Work goes to: one there is, by its id, or a new
// one by its name.
type ThingRef struct {
	ID   string `json:"id,omitempty"`
	Name string `json:"name,omitempty"`
}

var (
	// ErrThingRequired: a Work was handed out with no thing, or with one that
	// does not exist. Its message lists the open things.
	ErrThingRequired = errors.New("say which thing this Work belongs to")
	// ErrThingByPerson: the person set it, so Brain does not change it.
	ErrThingByPerson = errors.New("the person set this themselves")
	ErrThingNotFound = errors.New("no such thing")
	// ErrThingKept: a Worker was sent on a Work there already is, with a thing
	// named too. Moving a Work is its own command.
	ErrThingKept = errors.New("the Work keeps the thing it is in")
	ErrThingOpen     = errors.New("the thing still has open Works")
)

const (
	thingNameMax = 60
	// thingsKept is how long a finished thing keeps its record.
	thingsKept = 90 * 24 * time.Hour

	// unsortedWorkPrefix starts the read-once Work that asks Brain to sort the
	// open Works no thing has (those from before things).
	unsortedWorkPrefix = "unsorted:"
	unsortedEventKind  = "work.unsorted"

	// calendarWorkPrefix starts every Calendar occurrence's Work ID (calendarWorkID).
	calendarWorkPrefix = "calendar-"
)

// thingsFile is a state file of its own: a field in brain.db's rows would be
// lost by a daemon rolled back to an older build, a table would stop it.
type thingsFile struct {
	Things []Thing `json:"things"`
	// Merged: the Works the person had shown under another (WorkShown before
	// things) have become things.
	Merged bool `json:"merged,omitempty"`
}

func (s *Store) thingsPath() string { return filepath.Join(s.statePath(), "things.json") }

func cloneThings(things []Thing) []Thing {
	out := make([]Thing, len(things))
	for index, thing := range things {
		thing.Works = slices.Clone(thing.Works)
		thing.ClosedAt, thing.ListedAt = cloneTimePointer(thing.ClosedAt), cloneTimePointer(thing.ListedAt)
		if thing.Said != nil {
			said := *thing.Said
			thing.Said = &said
		}
		out[index] = thing
	}
	return out
}

func (s *Store) loadThingsLocked() error {
	if s.things != nil {
		return nil
	}
	raw, err := os.ReadFile(s.thingsPath())
	if errors.Is(err, os.ErrNotExist) {
		s.things = &thingsFile{}
		return nil
	}
	if err != nil {
		return err
	}
	var file thingsFile
	if err := json.Unmarshal(raw, &file); err != nil {
		return fmt.Errorf("decode things: %w", err)
	}
	s.things = &file
	return nil
}

// Things lists every thing, oldest first.
func (s *Store) Things() ([]Thing, error) {
	s.thingsMu.Lock()
	defer s.thingsMu.Unlock()
	if err := s.loadThingsLocked(); err != nil {
		return nil, err
	}
	return cloneThings(s.things.Things), nil
}

// changeThings applies change to a copy of the things and saves it whole.
// change returns whether anything a client draws moved.
func (s *Store) changeThings(change func(file *thingsFile) (visible bool, err error)) error {
	s.thingsMu.Lock()
	if err := s.loadThingsLocked(); err != nil {
		s.thingsMu.Unlock()
		return err
	}
	next := thingsFile{Things: cloneThings(s.things.Things), Merged: s.things.Merged}
	visible, err := change(&next)
	if err == nil {
		// A thing nobody is in is not one.
		next.Things = slices.DeleteFunc(next.Things, func(thing Thing) bool { return len(thing.Works) == 0 })
		err = writeJSONFile(s.thingsPath(), next)
	}
	if err == nil {
		s.things = &next
	}
	s.thingsMu.Unlock()
	if err == nil && visible {
		s.broadcastWorkChange("")
	}
	return err
}

// thingOf is the index of the thing a Work is in, else -1.
func thingOf(things []Thing, workID string) int {
	return slices.IndexFunc(things, func(thing Thing) bool { return thing.has(workID) >= 0 })
}

func (t Thing) has(workID string) int {
	return slices.IndexFunc(t.Works, func(work ThingWork) bool { return work.ID == workID })
}

func thingName(name string) string { return clipShown(name, thingNameMax) }

// nameByPerson gives the thing the person's name, and with none the one it had
// before theirs, which Brain may change again.
func (t *Thing) nameByPerson(name string) {
	if name = thingName(name); name == "" {
		t.Name, t.NameByPerson, t.Before = firstNonEmpty(t.Before, t.Name), false, ""
		return
	}
	if !t.NameByPerson {
		t.Before = t.Name
	}
	t.Name, t.NameByPerson = name, true
}

// put places a Work in a thing, out of any other.
func (file *thingsFile) put(workID string, ref ThingRef, byPerson bool, now time.Time) (Thing, error) {
	at := -1
	if ref.ID != "" {
		if at = slices.IndexFunc(file.Things, func(thing Thing) bool { return thing.ID == ref.ID }); at < 0 {
			return Thing{}, fmt.Errorf("%w: %s", ErrThingNotFound, ref.ID)
		}
	}
	if from := thingOf(file.Things, workID); from >= 0 {
		old := &file.Things[from]
		index := old.has(workID)
		if old.Works[index].ByPerson && !byPerson {
			return Thing{}, fmt.Errorf("%w: Work %s is in %q", ErrThingByPerson, workID, old.Name)
		}
		if from == at {
			old.Works[index].ByPerson = old.Works[index].ByPerson || byPerson
			return *old, nil
		}
		old.Works = slices.Delete(old.Works, index, index+1)
		old.Said = nil
	}
	if at < 0 {
		file.Things = append(file.Things, Thing{ID: "t-" + uuid.NewString()[:8], Name: thingName(ref.Name), CreatedAt: now})
		at = len(file.Things) - 1
	}
	thing := &file.Things[at]
	thing.Works = append(thing.Works, ThingWork{ID: workID, ByPerson: byPerson})
	thing.ClosedAt, thing.ListedAt, thing.Said = nil, nil, nil
	return *thing, nil
}

// checkThingRef refuses a Work handed out without its thing, and says which
// there are.
func (s *Store) checkThingRef(ref ThingRef) (ThingRef, error) {
	ref.ID, ref.Name = strings.TrimSpace(ref.ID), thingName(ref.Name)
	open, err := s.OpenThings()
	if err != nil {
		return ref, err
	}
	why := ""
	switch {
	case ref.ID == "" && ref.Name == "":
		why = "pass -thing <id> of an open one, or -new-thing \"<its name>\" (in the person's language, the outcome they want)"
	case ref.ID != "" && ref.Name != "":
		why = "pass -thing or -new-thing, not both"
	case ref.ID != "" && !slices.ContainsFunc(open, func(thing OpenThing) bool { return thing.ID == ref.ID }):
		// A finished thing goes on by its id too: its next Work opens it again.
		things, err := s.Things()
		if err != nil {
			return ref, err
		}
		if slices.ContainsFunc(things, func(thing Thing) bool { return thing.ID == ref.ID }) {
			return ref, nil
		}
		why = "there is no thing " + ref.ID
	default:
		return ref, nil
	}
	var b strings.Builder
	b.WriteString(why + ". A review or a fix belongs to the thing it checks or fixes. Open things:")
	if len(open) == 0 {
		b.WriteString(" none")
	}
	for _, thing := range open {
		fmt.Fprintf(&b, "\n  %s  %s", thing.ID, thing.Name)
	}
	return ref, fmt.Errorf("%w: %s", ErrThingRequired, b.String())
}

// CreateWorkIn is CreateWork for a Work Brain hands out: it says which thing
// the Work belongs to, or nothing is created.
func (s *Store) CreateWorkIn(item Work, ref ThingRef) (Work, error) {
	ref, err := s.checkThingRef(ref)
	if err != nil {
		return Work{}, err
	}
	created, err := s.CreateWork(item)
	if err != nil {
		return Work{}, err
	}
	err = s.changeThings(func(file *thingsFile) (bool, error) {
		_, err := file.put(created.ID, ref, false, s.nowUTC())
		return true, err
	})
	return created, err
}

// MoveWork puts a Work in another thing, or in one of its own.
func (s *Store) MoveWork(workID string, ref ThingRef, byPerson bool) (Thing, error) {
	workID = strings.TrimSpace(workID)
	item, err := s.Work(workID)
	if err != nil {
		return Thing{}, err
	}
	if s.programWork(item) {
		return Thing{}, fmt.Errorf("%w: Work %s is Mewla's own (a Trigger's, a scheduled run's or a list's)", ErrThingRequired, workID)
	}
	if ref, err = s.checkThingRef(ref); err != nil {
		return Thing{}, err
	}
	var out Thing
	err = s.changeThings(func(file *thingsFile) (bool, error) {
		out, err = file.put(workID, ref, byPerson, s.nowUTC())
		return true, err
	})
	return out, err
}

// showWorkWith is the person's "Move to…" (another row's Work) and, with no
// Work named, "Show on its own".
func (s *Store) showWorkWith(workID, withID string) error {
	workID, withID = strings.TrimSpace(workID), strings.TrimSpace(withID)
	item, err := s.Work(workID)
	if err != nil {
		return err
	}
	if withID == workID {
		return fmt.Errorf("%w: a Work into itself", ErrThingRequired)
	}
	if withID == "" {
		_, err = s.MoveWork(workID, ThingRef{Name: shownName(item)}, true)
		return err
	}
	with, err := s.Work(withID)
	if err != nil {
		return err
	}
	if s.programWork(with) {
		return fmt.Errorf("%w: Work %s is Mewla's own", ErrThingRequired, withID)
	}
	things, err := s.Things()
	if err != nil {
		return err
	}
	ref := ThingRef{}
	if at := thingOf(things, withID); at >= 0 {
		ref.ID = things[at].ID
	} else {
		// A Work from before things is one itself from now on.
		thing, err := s.MoveWork(withID, ThingRef{Name: shownName(with)}, false)
		if err != nil {
			return err
		}
		ref.ID = thing.ID
	}
	_, err = s.MoveWork(workID, ref, true)
	return err
}

func shownName(item Work) string {
	if item.Shown != nil && strings.TrimSpace(item.Shown.Title) != "" {
		return item.Shown.Title
	}
	return item.Title
}

// RenameThing names a thing; Brain leaves a name of the person's, and no name
// from the person hands it back.
func (s *Store) RenameThing(id, name string, byPerson bool) (Thing, error) {
	name = thingName(name)
	if name == "" && !byPerson {
		return Thing{}, fmt.Errorf("%w: a thing needs a name", ErrThingRequired)
	}
	var out Thing
	err := s.changeThings(func(file *thingsFile) (bool, error) {
		at := slices.IndexFunc(file.Things, func(thing Thing) bool { return thing.ID == strings.TrimSpace(id) })
		if at < 0 {
			return false, fmt.Errorf("%w: %s", ErrThingNotFound, id)
		}
		thing := &file.Things[at]
		if thing.NameByPerson && !byPerson {
			return false, fmt.Errorf("%w: its name is %q", ErrThingByPerson, thing.Name)
		}
		if byPerson {
			thing.nameByPerson(name)
		} else {
			thing.Name = name
		}
		out = *thing
		return true, nil
	})
	return out, err
}

// nameOnlyWork gives a thing of one Work the title the person gave that Work,
// or takes it back with it: to them the two are the same row.
func (s *Store) nameOnlyWork(workID, name string) error {
	return s.changeThings(func(file *thingsFile) (bool, error) {
		if at := thingOf(file.Things, workID); at >= 0 && len(file.Things[at].Works) == 1 {
			file.Things[at].nameByPerson(name)
		}
		return true, nil
	})
}

// CloseThing calls a thing done: its Works all are.
func (s *Store) CloseThing(id string) (Thing, error) {
	open, err := s.OpenThings()
	if err != nil {
		return Thing{}, err
	}
	for _, thing := range open {
		if thing.ID == strings.TrimSpace(id) && len(thing.Open) > 0 {
			return Thing{}, fmt.Errorf("%w: %s", ErrThingOpen, strings.Join(thing.Open, ", "))
		}
	}
	var out Thing
	err = s.changeThings(func(file *thingsFile) (bool, error) {
		at := slices.IndexFunc(file.Things, func(thing Thing) bool { return thing.ID == strings.TrimSpace(id) })
		if at < 0 {
			return false, fmt.Errorf("%w: %s", ErrThingNotFound, id)
		}
		now := s.nowUTC()
		file.Things[at].ClosedAt = &now
		out = file.Things[at]
		return true, nil
	})
	return out, err
}

// OpenThing is a thing not finished yet, as Brain reads the list of them.
type OpenThing struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Open are its open Works. None: all are closed, and Brain closes the
	// thing or sends its next Work.
	Open []string `json:"open_works"`
	// Since is when the last of them closed.
	Since *time.Time `json:"all_closed_since,omitempty"`

	last     string
	listedAt *time.Time
}

// OpenThings lists the things not finished yet, oldest first.
func (s *Store) OpenThings() ([]OpenThing, error) {
	things, err := s.Things()
	if err != nil {
		return nil, err
	}
	// Every snapshot asks this: of thousands of Works, only what is read of
	// those in a thing is copied.
	type standing struct {
		status WorkStatus
		at     time.Time
	}
	byID := map[string]standing{}
	for _, thing := range things {
		for _, work := range thing.Works {
			byID[work.ID] = standing{}
		}
	}
	s.mu.Lock()
	database := s.readPresentationLocked()
	for index := range database.BrainWork {
		item := &database.BrainWork[index]
		if _, in := byID[item.ID]; in {
			byID[item.ID] = standing{item.Status, item.UpdatedAt}
		}
	}
	s.mu.Unlock()
	out := []OpenThing{}
	for _, thing := range things {
		open := OpenThing{ID: thing.ID, Name: thing.Name, Open: []string{}, listedAt: thing.ListedAt}
		var closed time.Time
		several := 0
		for _, work := range thing.Works {
			item := byID[work.ID]
			if item.status != WorkCancelled {
				// One that never started (its spawn failed) makes no list of it.
				several++
			}
			switch {
			case item.status == "":
			case item.status != WorkDone && item.status != WorkCancelled:
				open.Open = append(open.Open, work.ID)
			case item.at.After(closed):
				closed, open.last = item.at, work.ID
			}
		}
		if len(open.Open) == 0 {
			// Its Works are all closed: one Work's thing ends with it, one of
			// several when Brain or the person's own last close says so.
			if thing.ClosedAt != nil || several < 2 || open.last == "" {
				continue
			}
			open.Since = &closed
		}
		out = append(out, open)
	}
	return out, nil
}

// ThingList is what `mewla brain thing list` prints.
type ThingList struct {
	Things []OpenThing `json:"things"`
	// Unsorted are the open Works no thing has yet.
	Unsorted []UnsortedWork `json:"unsorted"`
}

// UnsortedWork is one of them, as the person's page reads it.
type UnsortedWork struct {
	WorkID  string `json:"work_id"`
	Title   string `json:"title"`
	Line    string `json:"line,omitempty"`
	Project string `json:"project,omitempty"`
}

func (s *Store) ThingList() (ThingList, error) {
	things, err := s.OpenThings()
	if err != nil {
		return ThingList{}, err
	}
	works, err := s.UnsortedWorks()
	if err != nil {
		return ThingList{}, err
	}
	out := ThingList{Things: things, Unsorted: []UnsortedWork{}}
	for _, item := range works {
		row := UnsortedWork{WorkID: item.ID, Title: shownName(item)}
		if item.Shown != nil {
			row.Line, row.Project = item.Shown.Line, item.Shown.Project
		}
		out.Unsorted = append(out.Unsorted, row)
	}
	return out, nil
}

// ThingLeftOpenBy is the thing whose last open Work just closed, when the
// thing is not finished with it.
func (s *Store) ThingLeftOpenBy(workID string) (OpenThing, bool) {
	things, err := s.Things()
	if err != nil {
		return OpenThing{}, false
	}
	open, err := s.OpenThings()
	if err != nil {
		return OpenThing{}, false
	}
	at := thingOf(things, workID)
	for _, thing := range open {
		if at >= 0 && thing.ID == things[at].ID && len(thing.Open) == 0 {
			return thing, true
		}
	}
	return OpenThing{}, false
}

// programWork says Mewla made the Work itself: Brain puts it in no thing.
func (s *Store) programWork(item Work) bool {
	for _, prefix := range []string{calendarWorkPrefix, resourcePressureWorkPrefix, noteCompactionPrefix, tReviewPrefix, daemonOutageWorkPrefix} {
		if strings.HasPrefix(item.ID, prefix) {
			return true
		}
	}
	return readOnceWork(item.ID) || s.isStandingWork(item.ID) || strings.HasPrefix(item.ContextRef, "calendar:")
}

// UnsortedWorks are the open Works Brain handed out before there were things.
func (s *Store) UnsortedWorks() ([]Work, error) {
	things, err := s.Things()
	if err != nil {
		return nil, err
	}
	items, err := s.ListOpenWork()
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(items, func(item Work) bool { return thingOf(things, item.ID) >= 0 || s.programWork(item) }), nil
}

// markThingListed records that Brain was told every Work of the thing is closed.
func (s *Store) markThingListed(id string, at time.Time) error {
	return s.changeThings(func(file *thingsFile) (bool, error) {
		for index := range file.Things {
			if file.Things[index].ID == id {
				file.Things[index].ListedAt = &at
			}
		}
		return false, nil
	})
}

// sayThing keeps how the judge reads the whole thing, of the standing it read.
func (s *Store) sayThing(id string, said ThingSaid) error {
	said.Line, said.State = clipShown(said.Line, shownLineMax), stateWord(said.State)
	if said.Line == "" {
		return nil
	}
	return s.changeThings(func(file *thingsFile) (bool, error) {
		for index := range file.Things {
			if file.Things[index].ID == id {
				file.Things[index].Said = &said
			}
		}
		return true, nil
	})
}

// pruneThings forgets things finished long ago.
func (s *Store) pruneThings(now time.Time) error {
	things, err := s.Things()
	if err != nil {
		return err
	}
	open, err := s.OpenThings()
	if err != nil {
		return err
	}
	old := func(thing Thing) bool {
		return now.Sub(thing.CreatedAt) > thingsKept && (thing.ClosedAt == nil || now.Sub(*thing.ClosedAt) > thingsKept) &&
			!slices.ContainsFunc(open, func(other OpenThing) bool { return other.ID == thing.ID })
	}
	if !slices.ContainsFunc(things, old) {
		return nil
	}
	return s.changeThings(func(file *thingsFile) (bool, error) {
		file.Things = slices.DeleteFunc(file.Things, old)
		return false, nil
	})
}

// adoptMerged turns what the person had shown under another Work into things,
// once: their choice, so Brain leaves it.
func (s *Store) adoptMerged() error {
	s.thingsMu.Lock()
	err := s.loadThingsLocked()
	done := err == nil && s.things.Merged
	s.thingsMu.Unlock()
	if err != nil || done {
		return err
	}
	items, err := s.ListOpenWork()
	if err != nil {
		return err
	}
	for _, item := range items {
		if item.Shown == nil || item.Shown.MergedInto == "" {
			continue
		}
		if err := s.showWorkWith(item.ID, item.Shown.MergedInto); err != nil && !errors.Is(err, ErrWorkNotFound) && !errors.Is(err, ErrThingRequired) {
			return err
		}
	}
	return s.changeThings(func(file *thingsFile) (bool, error) {
		file.Merged = true
		return false, nil
	})
}

// askToSort hands Brain the open Works no thing has, in one read-once event,
// and again a day later while there are any.
func (s *Service) askToSort() error {
	if s == nil || s.store == nil {
		return nil
	}
	if err := s.store.adoptMerged(); err != nil {
		return err
	}
	now := s.nowUTC()
	if err := s.store.pruneThings(now); err != nil {
		return err
	}
	unsorted, err := s.store.UnsortedWorks()
	if err != nil || len(unsorted) == 0 {
		return err
	}
	items, err := s.store.ListWork()
	if err != nil {
		return err
	}
	for _, item := range items {
		if !strings.HasPrefix(item.ID, unsortedWorkPrefix) {
			continue
		}
		if item.Status != WorkDone && item.Status != WorkCancelled {
			return s.deliverNoOwnerList(item.ID)
		}
		if now.Sub(item.CreatedAt) < noOwnerRelistAfter {
			return nil
		}
	}
	id := unsortedWorkPrefix + now.Format("20060102T150405Z")
	if _, _, err := s.store.EnsureWork(Work{
		ID: id, Title: "Works to sort", CompletionPolicy: CompletionBounded,
		Objective: "Say which thing each open Work belongs to.", NextAction: "Sort the open Works into things.",
	}); err != nil {
		return err
	}
	if _, _, err := s.store.AppendWorkEvent(WorkEvent{
		WorkID: id, Kind: unsortedEventKind, DedupeKey: id, SourceName: "Work page",
		Summary:    fmt.Sprintf("%d open Works belong to no thing yet, so each takes a row of its own on the person's Work page. %s", len(unsorted), unsortedNext),
		PayloadRef: "mewla brain thing list", Actionable: true,
	}); err != nil {
		return err
	}
	return s.deliverNoOwnerList(id)
}

const unsortedNext = "Read `mewla brain thing list` (its unsorted part) and place every one: `mewla brain thing move -work <id> -to <thing id>`, or `-new \"<name>\"`. A thing is what the person would call done on its own; a review goes with what it checks. Name it in their language by the outcome they want. This changes only how the page groups them; write no message about it."

// thingStanding is where a thing's open Works stand, to tell whether words
// about the whole still hold.
func thingStanding(works map[string]WorkStatus) string {
	parts := make([]string, 0, len(works))
	for id, status := range works {
		if status != WorkDone && status != WorkCancelled {
			parts = append(parts, id+"="+shownStatus(status))
		}
	}
	slices.Sort(parts)
	return strings.Join(parts, " ")
}

// siblings are the thing a Work is in and that thing's other Works.
func (s *Store) siblings(workID string) (Thing, []Work, error) {
	things, err := s.Things()
	if err != nil {
		return Thing{}, nil, err
	}
	at := thingOf(things, workID)
	if at < 0 {
		return Thing{}, nil, nil
	}
	items, err := s.ListWork()
	if err != nil {
		return Thing{}, nil, err
	}
	return things[at], slices.DeleteFunc(items, func(item Work) bool { return item.ID == workID || things[at].has(item.ID) < 0 }), nil
}
