package brain

import (
	"context"
	"errors"
	"strings"

	"github.com/daoleno/mewla/daemon/memorysearch"
)

// ErrTimelineRowNotFound: the thread holds no row with the asked id.
var ErrTimelineRowNotFound = errors.New("message not found in thread")

// maxTimelinePageSide bounds the rows a page holds on each side of its row.
const maxTimelinePageSide = 200

// TimelinePage is a run of one thread's rows in chronological order around a
// row of it. Older and Newer report rows beyond the run on that side.
type TimelinePage struct {
	ThreadID string
	Items    []TimelineItem
	Older    bool
	Newer    bool
}

// ThreadTimelinePage returns up to before rows older than the row id, that row
// and up to after rows newer than it, oldest first. It is how a chat reads its
// history beyond the newest rows it is sent: open at a search hit, then page
// older and newer from the page's ends.
func (s *Store) ThreadTimelinePage(threadID, id string, before, after int) (TimelinePage, error) {
	threadID, id = strings.TrimSpace(threadID), strings.TrimSpace(id)
	before = min(max(before, 0), maxTimelinePageSide)
	after = min(max(after, 0), maxTimelinePageSide)
	s.mu.Lock()
	defer s.mu.Unlock()
	view, err := s.timelineThreadViewLocked(threadID)
	if err != nil {
		return TimelinePage{}, err
	}
	if !view.ids[id] {
		return TimelinePage{}, ErrTimelineRowNotFound
	}
	rows := view.window(len(view.rows))
	at := -1
	for i := range rows {
		if rows[i].ID == id {
			at = i
			break
		}
	}
	if at < 0 {
		return TimelinePage{}, ErrTimelineRowNotFound
	}
	from, to := max(at-before, 0), min(at+after+1, len(rows))
	return TimelinePage{
		ThreadID: threadID,
		Items:    append([]TimelineItem(nil), rows[from:to]...),
		Older:    from > 0,
		Newer:    to < len(rows),
	}, nil
}

// ThreadTimelinePage is Store.ThreadTimelinePage.
func (s *Service) ThreadTimelinePage(threadID, id string, before, after int) (TimelinePage, error) {
	if s == nil || s.store == nil {
		return TimelinePage{}, ErrTimelineRowNotFound
	}
	return s.store.ThreadTimelinePage(threadID, id, before, after)
}

// FindHistory searches the person's chat with Brain, every thread, through the
// memory index (memorysearch.Find). A hit's conversation is its Brain thread.
func (s *Service) FindHistory(ctx context.Context, opts memorysearch.FindOptions) (memorysearch.FindResult, error) {
	if s == nil || s.store == nil {
		return memorysearch.FindResult{}, errors.New("brain chat is not configured")
	}
	var result memorysearch.FindResult
	err := memorysearch.Use(ctx, s.store.StateDir(), s.store, func(index *memorysearch.Index) error {
		var err error
		result, err = index.Find(ctx, opts)
		return err
	})
	if err == nil {
		result = s.findWorkInputsAsWritten(result, strings.Fields(opts.Query))
	}
	return result, err
}

// findWorkInputsAsWritten shows a message the person wrote about a Work as
// they wrote it, as the chat does (annotateWorkInputs): its snippet from their
// words, never the framing Brain read. One that matched only the framing (the
// Work's title, its id) is no hit: the person never wrote that.
func (s *Service) findWorkInputsAsWritten(result memorysearch.FindResult, terms []string) memorysearch.FindResult {
	ids := map[string]bool{}
	for _, hit := range result.Hits {
		if hit.Who == memorysearch.WhoUser {
			ids[hit.ID] = true
		}
	}
	if len(ids) == 0 {
		return result
	}
	shown := s.store.workInputsShown(ids)
	if len(shown) == 0 {
		return result
	}
	hits := result.Hits[:0]
	for _, hit := range result.Hits {
		about, ok := shown[hit.ID]
		if !ok || hit.Who != memorysearch.WhoUser {
			hits = append(hits, hit)
			continue
		}
		segments, matched := memorysearch.Segments(about.text, terms)
		if !matched {
			result.Total--
			continue
		}
		hit.Segments, hit.WorkID = segments, about.workID
		hits = append(hits, hit)
	}
	result.Hits = hits
	return result
}

// WarmHistory brings a memory index left by another schema up to date at
// start, so the first search after an upgrade (Brain's or the person's) does
// not wait for it. An index of the previous schema is migrated beside itself
// and keeps answering meanwhile; an older one is rebuilt from the chat.
func (s *Service) WarmHistory(ctx context.Context) error {
	if s == nil || s.store == nil || !memorysearch.Stale(s.store.StateDir()) {
		return nil
	}
	if migrated, err := memorysearch.Migrate(ctx, s.store.StateDir()); migrated || err != nil {
		return err
	}
	return memorysearch.Use(ctx, s.store.StateDir(), s.store, func(*memorysearch.Index) error { return nil })
}
