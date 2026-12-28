package brain

import (
	"strings"
	"time"
)

// PersonsWord is one message the person wrote to Brain.
type PersonsWord struct {
	At   time.Time
	Text string
}

// PersonsWords are the person's own messages to Brain since a time, oldest
// first, in whatever thread: none that Mewla or an agent wrote, and no summary
// a provider made of a conversation.
func (s *Store) PersonsWords(since time.Time) ([]PersonsWord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.loadTimelineCacheLocked(); err != nil {
		return nil, err
	}
	var out []PersonsWord
	for _, item := range s.timelineCache.items {
		if item.Kind != timelineKindUserMessage || item.Origin == TimelineOriginProvider || item.CreatedAt.Before(since) || !PersonsMessage(item.Body) {
			continue
		}
		out = append(out, PersonsWord{At: item.CreatedAt, Text: strings.TrimSpace(item.Body)})
	}
	return out, nil
}
