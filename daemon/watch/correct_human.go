package watch

import (
	"context"
	"slices"
	"strings"

	"github.com/daoleno/mewla/daemon/brain"
	"github.com/daoleno/mewla/daemon/work"
)

// humanRulesRevision numbers what collectHuman takes as the person's words. A
// store collected under an older one is corrected once, from the transcripts.
const humanRulesRevision = 1

const (
	humanRulesCursor = "rules:human"
	// retractedMachine is why correctHuman takes a signal back.
	retractedMachine = "written by a script or by Mewla, not the person"
)

type humanRules struct {
	Revision int `json:"revision"`
}

// correctHuman takes back the stored "user_message" signals that a script or
// Mewla wrote: what opens as Mewla writes, and what the transcript it came
// from marks as handed over by a program. A transcript that is gone or cannot
// be read proves nothing, so its signals stay; it is not tried again, which
// would read every marked transcript on every pass.
func (c *Collector) correctHuman(ctx context.Context) error {
	var rules humanRules
	if c.store.Cursor(humanRulesCursor, &rules) && rules.Revision >= humanRulesRevision {
		return nil
	}
	var retract []string
	stored := map[string]bool{}
	transcripts := map[work.TranscriptSource]bool{}
	for _, signal := range c.store.Signals(Filter{Source: SourceHuman, Kind: kindUserMessage}) {
		if brain.MewlaWrote(signal.Excerpt) {
			retract = append(retract, signal.ID)
			continue
		}
		cut := strings.LastIndexByte(signal.Pointer, '#')
		if cut < 0 {
			continue
		}
		stored[signal.ID] = true
		transcripts[work.TranscriptSource{
			Provider: signal.Refs["provider"], Path: signal.Pointer[:cut], SessionID: signal.Refs["session"],
		}] = true
	}
	admitted := c.admittedDigests()
	for source := range transcripts {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if may, err := work.TranscriptMayHoldScripted(source); err != nil || !may {
			continue
		}
		// What was read before a failure still counts.
		_, _ = c.transcripts.scan(source, 0, func(message work.TranscriptMessage) {
			if message.Role != "user" || !message.Scripted ||
				admitted[message.AdmissionSHA256] || admitted[message.AdmissionUnwrappedSHA256] {
				return
			}
			id := humanSignalID(source.Provider, message, strings.TrimSpace(message.Text), source.Path)
			if stored[id] {
				retract = append(retract, id)
			}
		}, nil)
		c.pause()
	}
	slices.Sort(retract)
	if err := c.store.Retract(slices.Compact(retract), retractedMachine); err != nil {
		return err
	}
	return c.store.SetCursor(humanRulesCursor, humanRules{Revision: humanRulesRevision})
}
