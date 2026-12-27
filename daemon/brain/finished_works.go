package brain

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/daoleno/mewla/daemon/lazyre"
)

// FinishedWork is a Work that closed as done, as Friends' post decision reads
// it: what the person saw, what they asked, what came of it, and the pictures
// and videos it produced that still exist.
type FinishedWork struct {
	ID       string
	Title    string
	ClosedAt time.Time
	Card     string
	// Story is how it went, as the Work's card told it along the way, each
	// line with its time.
	Story   []string
	Asked   []string
	Context string
	Names   []string
	Media   []string
	// Voice is the person's latest messages to Brain, for the language a
	// post is written in.
	Voice []string
}

// finishedMediaRe finds absolute or home-relative paths of pictures and
// videos in what Workers and Brain wrote about a Work.
var finishedMediaRe = lazyre.New(`(?i)(~?/[^\s"'<>()\[\]{}|]+\.(?:png|jpe?g|webp|svg|mp4|webm|mov|m4v))`)

const finishedMediaMax = 8

// FinishedWorks lists the Works that closed as done at or after since, for
// Friends. Cancelled Works, Works a Trigger owns and Mewla's own read-once
// lists are left out.
func (s *Service) FinishedWorks(since time.Time) ([]FinishedWork, error) {
	if s == nil || s.store == nil {
		return nil, nil
	}
	items, err := s.store.ListWork()
	if err != nil {
		return nil, err
	}
	var out []FinishedWork
	for _, item := range items {
		if item.Status != WorkDone || readOnceWork(item.ID) || (s.standing != nil && s.standing(item.ID)) || s.ownedByTrigger(item.ID) {
			continue
		}
		st, err := s.store.fsmState(item.ID)
		if err != nil || st == nil || !st.Status.Terminal() || st.TerminalAt == nil || st.TerminalAt.Before(since) {
			continue
		}
		out = append(out, s.finishedWork(item, *st.TerminalAt))
	}
	return out, nil
}

func (s *Service) finishedWork(item Work, closedAt time.Time) FinishedWork {
	work := FinishedWork{ID: item.ID, Title: item.Title, ClosedAt: closedAt.UTC()}
	if shown := item.Shown; shown != nil {
		work.Card = strings.TrimSpace(strings.TrimSpace(shown.Title) + ": " + strings.TrimSpace(shown.Line))
		for _, asked := range item.askedWords(s.nowUTC()) {
			if text := strings.TrimSpace(asked.Text); text != "" {
				work.Asked = append(work.Asked, judgeClip(text, 600))
			}
		}
		for _, step := range shown.SoFar {
			if text := strings.TrimSpace(step.Text); text != "" {
				work.Story = append(work.Story, step.At.Local().Format("01-02 15:04")+" "+judgeClip(text, 200))
			}
		}
		if project := strings.TrimSpace(shown.Project); project != "" {
			work.Names = append(work.Names, project)
		}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "objective: %s\n", judgeClip(item.Objective, 1200))
	var texts []string
	if events, err := s.store.ListWorkEvents(item.ID); err == nil {
		var kept []WorkEvent
		for _, event := range events {
			if event.Kind == "brain.reconcile_required" || event.Kind == "brain.settle_kept" {
				continue
			}
			kept = append(kept, event)
			texts = append(texts, event.Summary, event.DetailsJSON)
		}
		if len(kept) > 16 {
			kept = kept[len(kept)-16:]
		}
		if len(kept) > 0 {
			b.WriteString("\nwhat happened (oldest first):\n")
		}
		for _, event := range kept {
			fmt.Fprintf(&b, "- %s [%s] %s\n", event.Kind, judgeClip(event.SourceName, 60), judgeClip(event.Summary, 900))
		}
	}
	if thread := strings.TrimSpace(item.SourceThreadID); thread != "" {
		if rows, err := s.store.ThreadTimeline(thread, 120); err == nil {
			var said []TimelineItem
			for i := len(rows) - 1; i >= 0 && len(work.Voice) < 3; i-- {
				// A provider row (Claude's compaction summary) is not the person's words.
				if rows[i].Kind == "user_message" && rows[i].Role == "user" && rows[i].Origin != TimelineOriginProvider && strings.TrimSpace(rows[i].Body) != "" {
					work.Voice = append(work.Voice, judgeClip(rows[i].Body, 200))
				}
			}
			for _, row := range rows {
				if row.Kind != "assistant_message" || row.CreatedAt.Before(item.CreatedAt) {
					continue
				}
				if text, about := saidOfWork(row.Body, item); about {
					row.Body = text
					said = append(said, row)
				}
			}
			if len(said) > 4 {
				said = said[len(said)-4:]
			}
			if len(said) > 0 {
				b.WriteString("\nwhat Brain told the person about it:\n")
			}
			for _, row := range said {
				b.WriteString("- " + judgeClip(row.Body, 900) + "\n")
				texts = append(texts, row.Body)
			}
		}
	}
	work.Context = b.String()
	work.Media = existingMedia(texts)
	return work
}

// existingMedia returns the picture and video files the texts name that still
// exist, first mention first. A file the person deleted is not offered.
func existingMedia(texts []string) []string {
	home, _ := os.UserHomeDir()
	seen := map[string]bool{}
	var out []string
	for _, text := range texts {
		for _, match := range finishedMediaRe.FindAllString(text, -1) {
			path := strings.TrimRight(match, ".,;:")
			if strings.HasPrefix(path, "~/") {
				if home == "" {
					continue
				}
				path = filepath.Join(home, path[2:])
			}
			path = filepath.Clean(path)
			if seen[path] {
				continue
			}
			seen[path] = true
			info, err := os.Stat(path)
			if err != nil || !info.Mode().IsRegular() || info.Size() == 0 || info.Size() > 50<<20 {
				continue
			}
			out = append(out, path)
			if len(out) >= finishedMediaMax {
				return out
			}
		}
	}
	return out
}
