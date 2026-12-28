package brain

import (
	"encoding/json"
	"fmt"
	"strings"
)

// machineReceiptPrefixes name the inputs to Brain that no person wrote:
// Watch's problems (watch:), an outside agent's request (agent:), another
// computer's message (computer:, from before computers ran Workers for each
// other) and phone data that was connected (connectedReceipt). Every
// other admission is a person's: the app's chat, a Work's answer, a channel.
var machineReceiptPrefixes = []string{"watch:", "agent:", "computer:", connectedReceipt}

// heldReviewReasons are the machine's own alerts Brain does not take before a
// person has written to it on this computer: an empty Brain thread on a first
// run stays blank, not Brain talking to itself about the disk. The Work
// stays in the tray meanwhile and Brain takes it after the first message.
var heldReviewReasons = map[string]bool{resourcePressureReviewReason: true}

const resourcePressureReviewReason = "resource_pressure"

func personAdmission(admission BrainInputAdmission) bool {
	for _, prefix := range machineReceiptPrefixes {
		if strings.HasPrefix(admission.RequestID, prefix) {
			return false
		}
	}
	return true
}

// PersonHasSpoken reports whether a person has ever written to Brain on this
// computer, on any thread. It is read from the admissions Brain keeps, so an
// install that has been talked to answers yes from its first start on a new
// version; once yes it stays yes.
func (s *Store) PersonHasSpoken() bool {
	if s == nil {
		return true
	}
	if s.personSpoke.Load() {
		return true
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.personSpokeLocked(s.readPresentationLocked())
}

func (s *Store) personSpokeLocked(database presentationDatabase) bool {
	if s.personSpoke.Load() {
		return true
	}
	for _, admission := range database.BrainInputAdmissions {
		if personAdmission(admission) {
			s.personSpoke.Store(true)
			return true
		}
	}
	return false
}

// PersonHasSpoken is Store.PersonHasSpoken for Watch: it holds its problems
// back from Brain until a person has written to Brain on this computer.
func (s *Service) PersonHasSpoken() bool {
	if s == nil || s.store == nil {
		return true
	}
	return s.store.PersonHasSpoken()
}

// heldResourceLine is the tray's line for a resource alert Brain has not
// taken yet: what crossed, in a few words. It is read from the event Brain
// is handed (resourcePressureBrief), so the claim can tell the daemon's line
// from a question Brain asked since.
func heldResourceLine(brief resourcePressureBrief) string {
	for _, signal := range brief.Crossed {
		if mount, ok := strings.CutPrefix(signal.Name, "disk.free_percent:"); ok {
			return fmt.Sprintf("Disk %s is %.0f%% full.", mount, 100-signal.Value)
		}
	}
	if warning := strings.TrimSpace(brief.Warning); warning != "" {
		if sentence, _, cut := strings.Cut(warning, ": "); cut {
			return sentence + "."
		}
		return warning
	}
	for _, signal := range brief.Crossed {
		switch {
		case strings.HasPrefix(signal.Name, "memory."):
			return "Memory is running low."
		case strings.HasPrefix(signal.Name, "cpu."):
			return fmt.Sprintf("CPU is %.0f%% busy.", signal.Value)
		}
	}
	return "This computer is under " + string(brief.State) + " resource pressure."
}

// heldResourceLineOf is heldResourceLine of a resource_pressure event's
// details, or "" when they do not parse.
func heldResourceLineOf(detailsJSON string) string {
	var brief resourcePressureBrief
	if json.Unmarshal([]byte(detailsJSON), &brief) != nil {
		return ""
	}
	return heldResourceLine(brief)
}
