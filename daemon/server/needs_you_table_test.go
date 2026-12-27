package server

import (
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/asks"
	"github.com/daoleno/mewla/daemon/brain"
	"github.com/daoleno/mewla/daemon/classifier"
	"github.com/daoleno/mewla/daemon/live"
)

// needsYouTable is client/core/tray/testdata/needs-you.json: the one table the
// computer's count and the app's Needs you list are both held to, so a dot on
// another computer always leads to a row there (owner 12-06).
type needsYouTable struct {
	Now   time.Time `json:"now"`
	Cases []struct {
		Name        string              `json:"name"`
		Sessions    []json.RawMessage   `json:"sessions"`
		BrainHost   json.RawMessage     `json:"brain_host"`
		CurrentWork []brain.CurrentWork `json:"current_work"`
		Asks        []asks.Ask          `json:"asks"`
		NeedsYou    int                 `json:"needs_you"`
	} `json:"cases"`
}

func TestOpenRequestsFollowTheNeedsYouTable(t *testing.T) {
	raw, err := os.ReadFile("../../client/core/tray/testdata/needs-you.json")
	if err != nil {
		t.Fatal(err)
	}
	var table needsYouTable
	if err := json.Unmarshal(raw, &table); err != nil {
		t.Fatal(err)
	}
	if len(table.Cases) == 0 {
		t.Fatal("no cases")
	}
	for _, c := range table.Cases {
		t.Run(c.Name, func(t *testing.T) {
			approvals := map[string][]ApprovalWire{}
			var workers []*classifier.Worker
			for _, session := range c.Sessions {
				var worker classifier.Worker
				var extra struct {
					Approvals []ApprovalWire `json:"approvals"`
				}
				if err := json.Unmarshal(session, &worker); err != nil {
					t.Fatal(err)
				}
				if err := json.Unmarshal(session, &extra); err != nil {
					t.Fatal(err)
				}
				approvals[worker.ID] = extra.Approvals
				workers = append(workers, &worker)
			}
			var host *classifier.Worker
			if len(c.BrainHost) > 0 {
				host = &classifier.Worker{}
				if err := json.Unmarshal(c.BrainHost, host); err != nil {
					t.Fatal(err)
				}
			}
			got := openRequestsOf(c.CurrentWork, c.Asks, host, workers, func(id string) []ApprovalWire { return approvals[id] }, table.Now)
			if got != c.NeedsYou {
				t.Fatalf("open requests = %d, the table says %d", got, c.NeedsYou)
			}
			// The phone's live notification, widgets and shared counts say the same number.
			manager, _, _ := sessionFileAuthFixture(t)
			server := New(manager, nil, nil, nil, nil, nil, nil)
			hostID := ""
			if host != nil {
				hostID = host.ID
			}
			in := server.liveInputOf(brain.Snapshot{CurrentWork: c.CurrentWork, Asks: c.Asks}, hostID, host, workers, func(id string) []ApprovalWire { return approvals[id] })
			state := live.ProjectInput(in, table.Now)
			if state.NeedsCount != c.NeedsYou || (state.Kind == live.KindNeedsYou) != (c.NeedsYou > 0) {
				t.Fatalf("live state = %s %d, the table says %d", state.Kind, state.NeedsCount, c.NeedsYou)
			}
		})
	}
}
