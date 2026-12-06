package brain

import (
	"path/filepath"
	"sort"
	"strings"

	"github.com/daoleno/mewla/daemon/stats"
)

// UsageAttribution is what Stats needs to say where the time and tokens went
// (stats.Attribution): the Works each transcript served and when it began
// serving each, every Work's title, project and kind as the person's list
// shows them, Brain's own transcripts and when the person wrote to Brain. A
// Work the person merged into another counts as that one. RepoRoot and
// Computer are the caller's.
func (s *Store) UsageAttribution() (stats.Attribution, error) {
	out := stats.Attribution{
		Links: map[string][]stats.WorkLink{},
		Works: map[string]stats.WorkInfo{},
		Brain: map[string]bool{},
	}
	works, err := s.ListWork()
	if err != nil {
		return out, err
	}
	byID := make(map[string]Work, len(works))
	for _, item := range works {
		byID[item.ID] = item
	}
	counted := func(id string) string {
		for range 4 {
			item, ok := byID[id]
			if !ok || item.Shown == nil || item.Shown.MergedInto == "" || item.Shown.MergedInto == id {
				return id
			}
			id = item.Shown.MergedInto
		}
		return id
	}
	records, err := s.workWorkerRecords()
	if err != nil {
		return out, err
	}
	cwds := map[string]string{}
	for _, record := range records {
		if record.Cwd == "" || record.ComputerID != "" {
			continue
		}
		if current, ok := cwds[record.WorkID]; !ok || current == "" {
			cwds[record.WorkID] = record.Cwd
		}
	}
	for _, item := range works {
		info := stats.WorkInfo{Title: strings.TrimSpace(item.Title), Cwd: cwds[item.ID]}
		if item.Shown != nil {
			if title := strings.TrimSpace(item.Shown.Title); title != "" {
				info.Title = title
			}
			info.Project, info.Kind = item.Shown.Project, item.Shown.Kind
		}
		out.Works[item.ID] = info
	}

	workTranscriptsMu.Lock()
	links, err := s.readWorkTranscriptsLocked()
	workTranscriptsMu.Unlock()
	if err != nil {
		return out, err
	}
	for _, link := range links {
		if link.TranscriptPath == "" {
			continue
		}
		path := filepath.Clean(link.TranscriptPath)
		out.Links[path] = append(out.Links[path], stats.WorkLink{WorkID: counted(link.WorkID), At: link.RecordedAt})
	}
	for path := range out.Links {
		list := out.Links[path]
		sort.SliceStable(list, func(i, j int) bool { return list[i].At.Before(list[j].At) })
	}

	history, err := s.HostSessionHistory()
	if err != nil {
		return out, err
	}
	for _, entry := range history {
		if entry.TranscriptPath != "" {
			out.Brain[filepath.Clean(entry.TranscriptPath)] = true
		}
	}
	if host, err := s.HostSession(); err == nil && host.TranscriptPath != "" {
		out.Brain[filepath.Clean(host.TranscriptPath)] = true
	}

	s.mu.Lock()
	if err := s.loadTimelineCacheLocked(); err == nil {
		for _, item := range s.timelineCache.items {
			if item.Role == "user" && item.Kind == "user_message" && !item.CreatedAt.IsZero() {
				out.Person = append(out.Person, item.CreatedAt)
			}
		}
	}
	s.mu.Unlock()
	return out, nil
}

// PersonAnswered is when the person answered a question or a prompt by hand,
// for Stats' person time: the answers Brain or a timeout gave are not theirs.
func PersonAnswered(kind string) bool {
	return kind == "device" || kind == "terminal"
}
