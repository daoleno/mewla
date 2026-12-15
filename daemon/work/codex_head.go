package work

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const (
	// maxCodexHeadRead bounds the bytes before the boundary record a head
	// read takes from a rollout. A longer start is not read.
	maxCodexHeadRead = 32 << 20
	// maxCodexHeadBoundary bounds the boundary record itself: the read never
	// takes more than maxCodexHeadRead+maxCodexHeadBoundary bytes.
	maxCodexHeadBoundary = 4 << 20
	// maxCodexHeadEvents bounds the events a head read holds. A head that
	// would need more is not read at all: dropping its oldest events could
	// keep a private turn's reply without the prompt that hides it.
	maxCodexHeadEvents = 4096
)

// CodexHead outcomes: why a head read returned what it did. Every outcome
// but CodexHeadRead returns no events.
const (
	CodexHeadRead     = "read"
	CodexHeadRewound  = "rewound"
	CodexHeadForeign  = "foreign_session"
	CodexHeadTooLarge = "too_large"
	CodexHeadTooMany  = "too_many_events"
	// CodexHeadBoundaryMissing: no whole record starts exactly at the
	// boundary (the file is shorter, was rewritten, or the record is still
	// being written or over its bound).
	CodexHeadBoundaryMissing = "boundary_missing"
	CodexHeadNotLoaded       = "not_loaded"
)

// CodexHead is one head read: the events of the records before the boundary,
// and the events of the boundary record itself, which the caller matches
// against the row it already holds for it.
type CodexHead struct {
	Outcome      string
	Conversation CodexConversation
	Boundary     []CodexConversationEvent
	// Digest is the SHA-256 of every byte the read took: the records before
	// the boundary and the boundary record. A plan made from this read names
	// it, so the same offsets holding other bytes are another plan.
	Digest string
}

// LoadCodexConversationHead reads a Codex rollout from its first line up to
// and including the record endMarker names (see CodexEventMarker): the
// earliest record a bounded tail read already delivered. A tail read of a
// rollout bound late (over 4 MiB, or with more than its event cap) never
// sees the records before it.
//
// Event IDs are the ones a tail read gives the same records (the record's
// byte offset), so a caller can tell which ones it already holds. Reading the
// boundary record lets a record's pair (a user echo, an assistant mirror)
// resolve as a full read resolves it. Only whole records (ending in a
// newline) are read.
//
// It returns no events, with an outcome saying why, when the rollout is not
// sessionID's, when it builds on another segment (a rewound thread, whose
// records are numbered from that segment), when the start is over its byte or
// event bound, or when no whole record starts exactly at the boundary. ctx
// interrupts the read between records.
func LoadCodexConversationHead(ctx context.Context, path, sessionID string, endMarker int) (CodexHead, error) {
	head := CodexHead{Outcome: CodexHeadNotLoaded, Conversation: CodexConversation{Events: []CodexConversationEvent{}}}
	refuse := func(outcome string) (CodexHead, error) {
		head.Outcome = outcome
		return head, nil
	}
	file, err := os.Open(path)
	if err != nil {
		return head, err
	}
	defer file.Close()
	meta, err := readCodexMetaFromReader(file)
	if err != nil {
		return head, err
	}
	if strings.TrimSpace(meta.ID) == "" || strings.TrimSpace(meta.ID) != strings.TrimSpace(sessionID) {
		return refuse(CodexHeadForeign)
	}
	if meta.HistoryBase != nil {
		return refuse(CodexHeadRewound)
	}
	if endMarker <= 1 {
		return refuse(CodexHeadBoundaryMissing)
	}
	end := int64(endMarker - 1) // the boundary record's byte offset
	if end > maxCodexHeadRead {
		return refuse(CodexHeadTooLarge)
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return head, err
	}
	builder := newCodexConversationBuilder(filepath.Base(path))
	builder.sessionID = strings.TrimSpace(meta.ID)
	builder.cwd = strings.TrimSpace(meta.CWD)
	builder.maxEvents = maxCodexHeadEvents
	reader := bufio.NewReader(io.LimitReader(file, end+maxCodexHeadBoundary))
	digest := sha256.New()
	var offset int64
	hit := false
	for records := 0; ; records++ {
		if records%256 == 0 {
			if err := ctx.Err(); err != nil {
				return head, err
			}
		}
		lineOffset := offset
		line, err := reader.ReadBytes('\n')
		offset += int64(len(line))
		if err != nil && err != io.EOF {
			return head, err
		}
		if err == io.EOF {
			// A record without its newline is still being written, or the
			// boundary record is over its bound: neither is read.
			break
		}
		if lineOffset > end {
			break
		}
		digest.Write(line)
		if len(bytes.TrimSpace(line)) > 0 {
			builder.consumeLine(codexConversationLineMarker(lineOffset), line)
		}
		if lineOffset == end {
			hit = len(bytes.TrimSpace(line)) > 0
			break
		}
	}
	if !hit {
		return refuse(CodexHeadBoundaryMissing)
	}
	conversation := builder.conversation()
	if builder.dropped > 0 {
		return refuse(CodexHeadTooMany)
	}
	var events, boundary []CodexConversationEvent
	for _, event := range conversation.Events {
		marker, ok := CodexEventMarker(event.ID, meta.ID)
		switch {
		case ok && marker < endMarker:
			events = append(events, event)
		case ok && marker == endMarker:
			boundary = append(boundary, event)
		}
	}
	if events == nil {
		events = []CodexConversationEvent{}
	}
	conversation.Events = events
	conversation.Available = true
	conversation.Source = "codex_rollout"
	conversation.Path = path
	conversation.SessionID = strings.TrimSpace(meta.ID)
	return CodexHead{Outcome: CodexHeadRead, Conversation: conversation, Boundary: boundary, Digest: fmt.Sprintf("%x", digest.Sum(nil))}, nil
}

// CodexEventMarker is the record marker a Codex rollout event ID of
// sessionID names ("<session>:<marker>"): the record's byte offset plus one.
func CodexEventMarker(id, sessionID string) (int, bool) {
	sessionID = strings.TrimSpace(sessionID)
	rest, ok := strings.CutPrefix(strings.TrimSpace(id), sessionID+":")
	if !ok || sessionID == "" {
		return 0, false
	}
	marker, err := strconv.Atoi(rest)
	if err != nil || marker <= 0 {
		return 0, false
	}
	return marker, true
}
