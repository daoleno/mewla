package brain

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/daoleno/mewla/daemon/work"
)

const (
	directWorkEventInputMaxBytes       = 4096
	directWorkEventTitleRuneLimit      = 200
	directWorkEventKindRuneLimit       = 100
	directWorkEventSourceRuneLimit     = 200
	directWorkEventNextActionRuneLimit = 360
	directWorkEventReferenceRuneLimit  = 512
)

func marshalDirectWorkEventInput(action WorkReviewAction, item Work) (string, error) {
	input := work.DirectWorkEventInput{
		ResourcePressure:   resourcePressureDetails(action.Kind, action.DetailsJSON),
		OverdueWaits:       overdueDetails(action.Kind, action.DetailsJSON),
		LeftBehind:         leftBehindDelivery(action.Kind, action.DetailsJSON),
		EventID:            strings.TrimSpace(action.EventID),
		WorkID:             strings.TrimSpace(action.WorkID),
		WorkRevision:       action.DeliveryWorkRevision,
		HandlingID:         strings.TrimSpace(action.HandlingID),
		ProviderTurnID:     strings.TrimSpace(action.ProviderTurnID),
		EventSequenceFence: action.DeliverySequenceFence,
		WorkTitle:          compactDirectWorkEventField(item.Title, directWorkEventTitleRuneLimit),
		Kind:               compactDirectWorkEventField(action.Kind, directWorkEventKindRuneLimit),
		Source:             compactDirectWorkEventField(action.SourceName, directWorkEventSourceRuneLimit),
		Summary:            compactWorkResultText(action.Summary),
		NextAction:         compactDirectWorkEventField(item.NextAction, directWorkEventNextActionRuneLimit),
		ContextRef:         compactDirectWorkEventField(item.ContextRef, directWorkEventReferenceRuneLimit),
		PayloadRef:         compactDirectWorkEventField(action.PayloadRef, directWorkEventReferenceRuneLimit),
	}
	payload := work.FormatDirectWorkEventInput(input)
	limit := directWorkEventInputMaxBytes
	if len(input.ResourcePressure) > 0 || len(input.OverdueWaits) > 0 || len(input.LeftBehind) > 0 {
		limit = 12 * 1024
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
