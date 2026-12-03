package brain

import (
	"encoding/json"
	"strings"
	"unicode/utf8"

	"github.com/daoleno/mewla/daemon/lazyre"
	"github.com/daoleno/mewla/daemon/watcher"
	"github.com/daoleno/mewla/daemon/work"
)

// A Session settled as lost tells Brain what it left: the watcher lists its
// scratch and the processes it started that still run (watcher/left_behind.go);
// here the Session's last commands on other computers are added from its
// log, as the Worker typed them. Nothing is run, stopped or interpreted.

// remoteCommandsMax is how many of the Session's last remote commands are
// listed; remoteCommandRunes bounds each.
const (
	remoteCommandsMax  = 3
	remoteCommandRunes = 300
)

// remoteCommand finds a command that runs on another computer: ssh or mosh
// to a host, or a command run on another computer (mewla computers run).
var remoteCommand = lazyre.New(`(?:^|[;&|(\n]|\bthen\b|\bdo\b)\s*(?:sudo\s+|command\s+|exec\s+|timeout\s+\S+\s+)?(?:ssh|mosh|autossh)\s|\bmewla\s+computers\s+run\b`)

// lastRemoteCommands are the newest commands of conversation that ran on
// another computer, oldest first.
func lastRemoteCommands(conversation work.CodexConversation) []string {
	var found []string
	for _, event := range conversation.Events {
		if event.Kind != "command" {
			continue
		}
		command := strings.TrimSpace(event.Command)
		if command == "" || !remoteCommand.MatchString(command) {
			continue
		}
		found = append(found, clipRunes(command, remoteCommandRunes))
	}
	if len(found) > remoteCommandsMax {
		found = found[len(found)-remoteCommandsMax:]
	}
	return found
}

func clipRunes(value string, limit int) string {
	if utf8.RuneCountInString(value) <= limit {
		return value
	}
	runes := []rune(value)
	return string(runes[:limit-1]) + "…"
}

// withRemoteCommands adds the Session's last remote commands to a loss fact,
// once: when the fact ends a turn that is not settled as Unknown yet.
func (s *Store) withRemoteCommands(fact watcher.TurnFact) watcher.TurnFact {
	if fact.Class != watcher.EvidenceLiveness || !fact.ProcessDead {
		return fact
	}
	workID, open := s.lossWorkID(fact.SessionID, fact.TurnID)
	if !open {
		return fact
	}
	links, err := s.WorkTranscripts(workID)
	if err != nil || len(links) == 0 {
		return fact
	}
	link := links[len(links)-1]
	conversation, err := work.LoadHostConversationByIdentity(work.HostTranscriptIdentity{
		Provider: link.Executor, SessionID: link.ProviderSessionID, Path: link.TranscriptPath, DataRoot: link.ProviderDataRoot,
	})
	if err != nil {
		return fact
	}
	commands := lastRemoteCommands(work.SanitizeConversationProjection(conversation))
	if len(commands) == 0 {
		return fact
	}
	left := watcher.ParseLeftBehind(fact.DetailsJSON)
	if left == nil {
		left = &watcher.LeftBehind{}
	}
	left.RemoteCommands = commands
	raw, err := json.Marshal(watcher.LeftBehindDetails{LeftBehind: left})
	if err != nil {
		return fact
	}
	fact.DetailsJSON = string(raw)
	return fact
}

// lossWorkID is the Work of the turn a loss fact names, while that turn is
// still open to the loss (neither settled nor already Unknown).
func (s *Store) lossWorkID(sessionID, turnID string) (string, bool) {
	sessionID, turnID = strings.TrimSpace(sessionID), strings.TrimSpace(turnID)
	if s == nil || sessionID == "" || turnID == "" {
		return "", false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	turns, err := s.turnRecordsLocked()
	if err != nil {
		return "", false
	}
	turn, found := turns.exact[turnRecordKey(sessionID, turnID)]
	if !found || turn.WorkID == "" || turn.Status == watcher.TurnUnknown || watcher.TurnImmutable(turn.Status) {
		return "", false
	}
	return turn.WorkID, true
}

// leftBehindDelivery is the left_behind of a loss event for Brain's input.
func leftBehindDelivery(kind, details string) json.RawMessage {
	if kind != "turn_lost" {
		return nil
	}
	left := watcher.ParseLeftBehind(details)
	if left == nil {
		return nil
	}
	raw, err := json.Marshal(left)
	if err != nil {
		return nil
	}
	return raw
}

// absentLeftBehind is what an absent Session left on this computer, read
// once, before its turn is settled as Unknown.
func (s *Service) absentLeftBehind(sessionID string, turn watcher.TurnSnapshot) string {
	lister, ok := s.watcher.(interface{ LeftBehindDetails(string) string })
	if !ok || turn.Status == watcher.TurnUnknown {
		return ""
	}
	return lister.LeftBehindDetails(sessionID)
}
