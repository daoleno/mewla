package brain

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/daoleno/mewla/daemon/classifier"
	"github.com/daoleno/mewla/daemon/work"
)

const (
	directWorkEventInputMaxBytes       = 4096
	directWorkEventTitleRuneLimit      = 200
	directWorkEventKindRuneLimit       = 100
	directWorkEventSourceRuneLimit     = 200
	directWorkEventNextActionRuneLimit = 360
	// An event with details (the no-owner list, resource pressure, what a
	// lost turn left behind) says how to handle each kind of entry in its
	// next action: cut at 360 runes, the unchecked and Trigger lines of
	// noOwnerNext never reached Brain (12-16).
	directWorkEventListNextActionRuneLimit = 2000
	directWorkEventReferenceRuneLimit      = 512
)

func marshalDirectWorkEventInput(action WorkReviewAction, item Work) (string, error) {
	resourcePressure := resourcePressureDetails(action.Kind, action.DetailsJSON)
	noOwner := noOwnerDetails(action.Kind, action.DetailsJSON)
	leftBehind := leftBehindDelivery(action.Kind, action.DetailsJSON)
	list := len(resourcePressure) > 0 || len(noOwner) > 0 || len(leftBehind) > 0
	nextAction, nextLimit := item.NextAction, directWorkEventNextActionRuneLimit
	if list {
		nextLimit = directWorkEventListNextActionRuneLimit
	}
	if len(noOwner) > 0 {
		// The projected Work says only "review the result" for any open
		// Review without a Worker; the list's own instruction is how Brain
		// handles each kind of entry (12-16: it never arrived).
		nextAction = noOwnerNext
	}
	summary := compactWorkResultText(action.Summary)
	// A report's line is cut at 160 bytes; the report's row keeps all of it.
	if action.Kind == "session.needs_input" && classifier.ProgressSummaryCut(strings.TrimSpace(action.Summary)) {
		summary += " (cut; read the whole question in `mewla brain work get -id " + action.WorkID + " --json` before answering)"
	}
	input := work.DirectWorkEventInput{
		ResourcePressure:   resourcePressure,
		NoOwner:            noOwner,
		LeftBehind:         leftBehind,
		EventID:            strings.TrimSpace(action.EventID),
		WorkID:             strings.TrimSpace(action.WorkID),
		WorkRevision:       action.DeliveryWorkRevision,
		HandlingID:         strings.TrimSpace(action.HandlingID),
		ProviderTurnID:     strings.TrimSpace(action.ProviderTurnID),
		EventSequenceFence: action.DeliverySequenceFence,
		WorkTitle:          compactDirectWorkEventField(item.Title, directWorkEventTitleRuneLimit),
		Kind:               compactDirectWorkEventField(action.Kind, directWorkEventKindRuneLimit),
		Source:             compactDirectWorkEventField(action.SourceName, directWorkEventSourceRuneLimit),
		Summary:            summary,
		NextAction:         compactDirectWorkEventField(nextAction, nextLimit),
		ContextRef:         compactDirectWorkEventField(item.ContextRef, directWorkEventReferenceRuneLimit),
		PayloadRef:         compactDirectWorkEventField(action.PayloadRef, directWorkEventReferenceRuneLimit),
	}
	payload := work.FormatDirectWorkEventInput(input)
	limit := directWorkEventInputMaxBytes
	if list {
		// The worst no-owner list (eight unchecked gaps at their longest)
		// plus its whole next action (12-16).
		limit = 18 * 1024
	}
	if len(payload) > limit {
		return "", fmt.Errorf("direct Work Event input exceeds %d bytes", limit)
	}
	return payload, nil
}

func compactDirectWorkEventField(value string, limit int) string {
	value = strings.Join(strings.Fields(strings.ToValidUTF8(value, "")), " ")
	if utf8.RuneCountInString(value) <= limit {
		return value
	}
	runes := []rune(value)
	return string(runes[:limit-1]) + "…"
}
