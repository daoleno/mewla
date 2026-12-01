package watcher

import (
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"
)

// LeftBehind is what a Session Mewla settles as lost still held on this
// computer at that moment, so Brain can clean up after it: its scratch (the
// Session's TMPDIR) and what is in it, and the processes it started that are
// still running. Brain adds the Session's last commands on other computers
// from its log (brain/left_behind.go). Taking the list kills or moves
// nothing; Then says what Mewla's own collection does with these later.
//
// Not listed: git worktrees (no record says which Session made one) and
// processes that left the Session's environment (setsid with env -i); the
// Session's slice still holds those, and they end with it.
type LeftBehind struct {
	Scratch        string   `json:"scratch,omitempty"`
	InScratch      []string `json:"in_scratch,omitempty"`
	Running        []string `json:"running,omitempty"`
	RemoteCommands []string `json:"remote_commands,omitempty"`
	Then           string   `json:"then,omitempty"`
}

// LeftBehindDetails is the fact details shape that carries a LeftBehind.
type LeftBehindDetails struct {
	LeftBehind *LeftBehind `json:"left_behind,omitempty"`
}

// leftBehindListMax bounds each list; the rest is counted.
const leftBehindListMax = 8

// Then, by how the Session was lost.
const (
	leftBehindThenGone = "Mewla stops what is still running and moves the scratch to its trash about 2 minutes after the Session is gone; the scratch can be restored for 72 hours (mewla gc status, mewla gc restore ID)."
	leftBehindThenDead = "These stay until the Work is closed; closing it stops what is still running and moves the scratch to the trash, restorable for 72 hours (mewla gc status, mewla gc restore ID)."
)

// scratchLocator is a resource manager that can say where a unit's scratch
// is and which unit a Session had after the daemon that bound it is gone.
type scratchLocator interface {
	scratchOf(unit string) (string, bool)
	unitOfSession(id string) string
}

// leftBehind lists what Session id left on this computer. gone: the Session
// is no longer on the session host (else its agent ended and its pane stays).
// nil when it held nothing Mewla knows of.
func (w *Watcher) leftBehind(id string, gone bool, now time.Time) *LeftBehind {
	manager := w.resourceManager()
	unit := ""
	if delegated, bound := w.sessions().delegatedResource(id); delegated {
		unit = bound
	}
	if unit == "" && manager != nil {
		unit = manager.UnitForTarget(id)
	}
	if locator, ok := manager.(scratchLocator); ok && unit == "" {
		unit = locator.unitOfSession(id) // bound before this daemon started
	}
	if unit == "" || manager == nil {
		return nil
	}
	return unitLeftBehind(manager, unit, gone, now)
}

func unitLeftBehind(manager delegatedResourceManager, unit string, gone bool, now time.Time) *LeftBehind {
	left := &LeftBehind{}
	if locator, ok := manager.(scratchLocator); ok {
		if dir, ok := locator.scratchOf(unit); ok {
			left.Scratch = dir
			left.InScratch = scratchEntries(dir)
		}
	}
	survivors, stopped := unitSurvivors(manager, unit, "")
	if !stopped {
		for index, survivor := range survivors {
			if index == leftBehindListMax {
				left.Running = append(left.Running, fmt.Sprintf("and %d more", len(survivors)-leftBehindListMax))
				break
			}
			line := fmt.Sprintf("pid %d: %s", survivor.PID, survivor.Command)
			if !survivor.Started.IsZero() {
				line += " (running " + survivorAge(now.Sub(survivor.Started)) + ")"
			}
			left.Running = append(left.Running, line)
		}
	}
	if left.Scratch == "" && len(left.Running) == 0 {
		return nil
	}
	left.Then = leftBehindThenDead
	if gone {
		left.Then = leftBehindThenGone
	}
	return left
}

// scratchEntries names what is directly in dir, newest first, a directory
// with a trailing slash; Mewla's own marker is not listed.
func scratchEntries(dir string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	type named struct {
		name string
		at   time.Time
	}
	var items []named
	for _, entry := range entries {
		if entry.Name() == delegatedTempMarkerName {
			continue
		}
		name := entry.Name()
		if entry.IsDir() {
			name += "/"
		}
		var at time.Time
		if info, err := entry.Info(); err == nil {
			at = info.ModTime()
		}
		items = append(items, named{name, at})
	}
	sort.SliceStable(items, func(i, j int) bool { return items[i].at.After(items[j].at) })
	var out []string
	for index, item := range items {
		if index == leftBehindListMax {
			out = append(out, fmt.Sprintf("and %d more", len(items)-leftBehindListMax))
			break
		}
		out = append(out, item.name)
	}
	return out
}

// leftBehindDetails is the details JSON of a loss fact, "" when the Session
// held nothing Mewla knows of.
func leftBehindDetails(left *LeftBehind) string {
	if left == nil {
		return ""
	}
	raw, err := json.Marshal(LeftBehindDetails{LeftBehind: left})
	if err != nil {
		return ""
	}
	return string(raw)
}

// ParseLeftBehind reads the LeftBehind of a loss fact's details, nil when
// there is none.
func ParseLeftBehind(details string) *LeftBehind {
	details = strings.TrimSpace(details)
	if details == "" {
		return nil
	}
	var parsed LeftBehindDetails
	if err := json.Unmarshal([]byte(details), &parsed); err != nil {
		return nil
	}
	return parsed.LeftBehind
}

// LeftBehindDetails is the details JSON listing what Session id, gone from
// the session host, left on this computer ("" for nothing): for a loss Brain
// finds itself (a Session absent after a restart).
func (w *Watcher) LeftBehindDetails(id string) string {
	if remote, ok := w.remoteFor(id); ok {
		reply, _ := w.invokeRemote(remote, id, RemoteLeftBehind, RemoteArgs{})
		return reply.Text
	}
	return leftBehindDetails(w.leftBehind(id, true, time.Now()))
}
