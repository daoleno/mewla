package brain

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/daoleno/mewla/daemon/downtime"
	"github.com/daoleno/mewla/daemon/lifecycle"
)

const (
	daemonOutageWorkPrefix = "daemon-down:"
	// daemonOutageTitles bounds each list of Work titles in the event.
	daemonOutageTitles = 8
)

// daemonOutageBrief is what Brain reads about an outage: when, why if the OS
// said, and what each Work that was going did since the daemon came back.
type daemonOutageBrief struct {
	From     time.Time `json:"down_from"`
	To       time.Time `json:"down_to"`
	Minutes  int       `json:"down_minutes"`
	Rebooted bool      `json:"computer_restarted,omitempty"`
	Cause    string    `json:"cause,omitempty"`
	Killed   []string  `json:"oom_killed,omitempty"`
	// Resumed were continued automatically after their model call was
	// refused or cut off; Lost were released to Brain (nothing continued
	// them); Running kept going or are going now.
	Resumed []string `json:"resumed,omitempty"`
	Lost    []string `json:"not_resumed,omitempty"`
	Running []string `json:"running,omitempty"`
}

// RouteDaemonOutage tells Brain once that the daemon was down: an unsealed
// mark found at start (downtime.Start), reported after the restart's own
// recovery had its time, so the event says what resumed and what did not.
// It goes the way resource pressure does: a durable Work Event on the Host
// lane, never the person's input channel.
func (s *Service) RouteDaemonOutage(outage downtime.Outage, startedAt time.Time) error {
	if s == nil || s.store == nil {
		return nil
	}
	brief := daemonOutageBrief{From: outage.From.UTC(), To: outage.To.UTC(), Minutes: int(outage.Down().Round(time.Minute) / time.Minute),
		Rebooted: outage.Rebooted, Cause: outage.Cause, Killed: outage.Killed}
	items, err := s.store.ListWork()
	if err != nil {
		return err
	}
	for _, item := range items {
		if strings.HasPrefix(item.ID, daemonOutageWorkPrefix) || strings.HasPrefix(item.ID, resourcePressureWorkPrefix) {
			continue
		}
		events, err := s.store.ListWorkEvents(item.ID)
		if err != nil {
			return err
		}
		resumed, lost := false, false
		for _, event := range events {
			if event.CreatedAt.Before(startedAt) {
				continue
			}
			switch event.Kind {
			case workEventKindAutoResumed:
				resumed, lost = true, false
			case "turn_lost":
				lost = true
			}
		}
		title := firstNonEmpty(strings.TrimSpace(item.Title), item.ID)
		switch {
		case lost:
			brief.Lost = appendBounded(brief.Lost, title)
		case resumed:
			brief.Resumed = appendBounded(brief.Resumed, title)
		case item.Status == WorkRunning && item.AttemptSessionID != "":
			brief.Running = appendBounded(brief.Running, title)
		}
	}
	payload, err := json.Marshal(brief)
	if err != nil {
		return err
	}
	// The summary is all Brain reads of it: one paragraph with the lists.
	summary := outage.Summary(time.Local)
	for _, part := range []struct {
		label  string
		titles []string
	}{{"Not resumed", brief.Lost}, {"Resumed by themselves", brief.Resumed}, {"Running", brief.Running}} {
		if len(part.titles) > 0 {
			summary += fmt.Sprintf(" %s (%d): %s.", part.label, len(part.titles), strings.Join(part.titles, "; "))
		}
	}
	id := daemonOutageWorkPrefix + outage.From.UTC().Format("20060102T150405Z")
	if _, _, err = s.store.EnsureWork(Work{ID: id, Title: "Mewla was down", Objective: "Tell the person when Mewla was down, why, and what did not resume; act on what did not.",
		CompletionPolicy: CompletionBounded, NextAction: "Tell the person the truth of the outage first; continue or replan what did not resume."}); err != nil {
		return err
	}
	recorded, _, err := s.store.AppendWorkEvent(WorkEvent{WorkID: id, Kind: "daemon_down", DedupeKey: id, SourceName: "daemon restart",
		Summary: summary, DetailsJSON: string(payload), Actionable: true})
	if err != nil {
		return err
	}
	if recorded.HandledAt != nil || recorded.DiscardedAt != nil {
		return nil
	}
	if _, err = s.store.FSM().OpenReviewEvent(lifecycle.WorkID(id), "daemon_down", recorded.ID, recorded.ID); err != nil {
		return err
	}
	if err = s.store.SyncWorkProjection(id); err != nil {
		return err
	}
	_, err = s.ReconcileHostLane()
	return err
}

func appendBounded(list []string, title string) []string {
	if len(list) >= daemonOutageTitles {
		return list
	}
	return append(list, compactDirectWorkEventField(title, 40))
}
