package brain

import (
	"errors"
	"strings"
	"time"
)

// ShowComic puts a comic (comics/) into Brain's thread, or replaces the row it
// has. view is the comic as the apps draw it, JSON; title and body are what an
// app that does not know comics shows.
func (s *Service) ShowComic(id, title, body, view string, now time.Time) error {
	itemID := "comic:" + strings.TrimSpace(id)
	found, err := s.store.updateComic(itemID, func(item *TimelineItem) {
		item.Title, item.Body, item.ComicJSON = title, body, view
	})
	if err != nil || found {
		return err
	}
	threadID, err := s.store.ChatThreadID()
	if err != nil {
		return err
	}
	if strings.TrimSpace(threadID) == "" {
		return errors.New("Brain has no Chat thread to show a comic in")
	}
	host, _ := s.store.HostSession()
	_, err = s.store.AppendTimelineItem(TimelineItem{
		ID:         itemID,
		ThreadID:   threadID,
		SessionID:  firstNonEmpty(host.ID, "comics"),
		ExecutorID: host.ExecutorID,
		Role:       "assistant",
		Kind:       timelineKindComic,
		Title:      title,
		Body:       body,
		ComicJSON:  view,
		CreatedAt:  now,
	})
	return err
}

// updateComic changes a comic's row under the store's lock and says whether
// there is one.
func (s *Store) updateComic(id string, change func(*TimelineItem)) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	items, err := s.readAllTimelineItemsLocked()
	if err != nil {
		return false, err
	}
	for index := range items {
		if items[index].ID == id && items[index].Kind == timelineKindComic {
			change(&items[index])
			return true, s.rewriteTimelineLocked(items)
		}
	}
	return false, nil
}
