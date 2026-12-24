package modelprofiles

import "strings"

// Every model a person or their agent names is admitted: which models exist
// is the agent's and the provider's to say, and a list here would refuse the
// next one. What a binding records beside the name is a capability envelope,
// kept only because a stored route is compared with it when it is restored.

// claudeEnvelope is the envelope of a Claude Code route, by the family in the
// model's name (another vendor's model takes the common one). The values are
// those stored routes carry.
func claudeEnvelope(model string) CapabilityEnvelope {
	envelope := CapabilityEnvelope{
		ContextWindowTokens: 200000,
		ReasoningClass:      ReasoningClassStandard,
		ThinkingClass:       ThinkingClassExtended,
		ToolClass:           ToolClassFunction,
		Modalities:          []string{ModalityText, ModalityImage},
	}
	switch name := strings.ToLower(model); {
	case strings.Contains(name, "opus"):
		envelope.ReasoningClass = ReasoningClassExtended
	case strings.Contains(name, "haiku"):
		envelope.ThinkingClass = ThinkingClassNone
	}
	return envelope
}
