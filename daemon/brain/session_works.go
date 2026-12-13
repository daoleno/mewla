package brain

import (
	"strings"
	"time"

	"github.com/daoleno/mewla/daemon/lifecycle"
)

// SessionWorksMax is how many Sessions one SessionWorks call may name.
const SessionWorksMax = 200

// SessionWork is the Work a Session last took a prompt for, as a computer's
// list of Workers shows it: enough to title the row and open the Work's own
// page. Read only; a Session no Work of this Brain prompted has none.
type SessionWork struct {
	SessionID string     `json:"session_id"`
	WorkID    string     `json:"work_id"`
	Title     string     `json:"title"`
	Status    WorkStatus `json:"status"`
	// Reviewing: Brain has its result and is deciding on it (the page's
	// "Reviewing"); ReviewQueued: a result waits to reach Brain (the page's
	// "Ready"), as current_work's attention_state says them.
	Reviewing    bool `json:"reviewing,omitempty"`
	ReviewQueued bool `json:"review_queued,omitempty"`
	// Asks: Brain asks the person something about it (its question).
	Asks      bool      `json:"asks,omitempty"`
	UpdatedAt time.Time `json:"updated_at"`
}

// SessionWorks names, for each Session this Brain prompted, the Work its last
// prompt belonged to (WorkOfSession), in one pass over the ledger. Sessions it
// never prompted (another computer's Brain lent one here, a plain terminal)
// are left out: their Work is not this Brain's to show.
func (s *Store) SessionWorks(sessionIDs []string) []SessionWork {
	if s == nil || s.fsm == nil {
		return nil
	}
	want := make(map[string]bool, len(sessionIDs))
	for _, id := range sessionIDs {
		if id = strings.TrimSpace(id); id != "" && len(want) < SessionWorksMax {
			want[id] = true
		}
	}
	if len(want) == 0 {
		return nil
	}
	type found struct {
		workID string
		at     time.Time
	}
	latest := map[string]found{}
	s.fsm.Each(func(st *lifecycle.State) {
		for _, admission := range st.Admissions {
			if !want[admission.SessionID] {
				continue
			}
			if prior, ok := latest[admission.SessionID]; !ok || admission.AttemptedAt.After(prior.at) {
				latest[admission.SessionID] = found{workID: string(st.ID), at: admission.AttemptedAt}
			}
		}
	})
	out := make([]SessionWork, 0, len(latest))
	for _, id := range sessionIDs {
		id = strings.TrimSpace(id)
		hit, ok := latest[id]
		if !ok {
			continue
		}
		delete(latest, id)
		item, err := s.Work(hit.workID)
		if err != nil {
			// Deleted since: the Session has no Work to open.
			continue
		}
		open := item.Review != nil && item.Review.Resolution == ""
		title := item.Title
		if item.Shown != nil && strings.TrimSpace(item.Shown.Title) != "" {
			title = item.Shown.Title
		}
		out = append(out, SessionWork{
			SessionID: id, WorkID: item.ID, Title: title, Status: item.Status,
			Reviewing:    open && reviewDeliveredAwaitingDisposition(item.Review),
			ReviewQueued: open && !reviewDeliveredAwaitingDisposition(item.Review),
			Asks:         strings.TrimSpace(item.Question) != "",
			UpdatedAt:    item.UpdatedAt,
		})
	}
	return out
}

// SessionWorks is Store.SessionWorks for the server.
func (s *Service) SessionWorks(sessionIDs []string) []SessionWork {
	if s == nil || s.store == nil {
		return nil
	}
	return s.store.SessionWorks(sessionIDs)
}
