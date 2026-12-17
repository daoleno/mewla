package modelfacts

import (
	"strings"
	"sync"
)

// ScreenInput is how a model takes in a computer's screen when it uses one.
type ScreenInput string

const (
	// ScreenFrames: one picture per turn, a screenshot or the picture an
	// action answers with. Every model works this way unless it is declared
	// otherwise.
	ScreenFrames ScreenInput = "frames"
	// ScreenStream: a live feed of the screen while the model works, its
	// actions interleaved with what it sees (as OpenAI's Skydive does inside
	// the ChatGPT Mac app). Mewla gives such a model the screen's live feed
	// and an action channel instead of screenshot turns.
	ScreenStream ScreenInput = "stream"
)

// LiveInput is what a model takes in live: the screen, and whether speech
// goes in as audio (not as transcribed text).
type LiveInput struct {
	Screen ScreenInput
	Audio  bool
}

// The models whose live input is declared, by "provider/model". None is
// today: no provider offers a streaming screen input through its API (as of
// 2026-12-18 Skydive is only inside ChatGPT's Mac app, and GPT-6.1 Terra's
// API computer use is screenshot turns). A provider's adapter declares its
// models here when it lands; one best mode per model, no setting.
var (
	liveMu     sync.RWMutex
	liveInputs = map[string]LiveInput{}
)

func liveKey(provider, model string) string {
	return strings.ToLower(strings.TrimSpace(provider)) + "/" + strings.ToLower(strings.TrimSpace(model))
}

// LiveInputOf is a model's live input: what is declared for it, else frames
// and no audio.
func LiveInputOf(provider, model string) LiveInput {
	liveMu.RLock()
	in, ok := liveInputs[liveKey(provider, model)]
	liveMu.RUnlock()
	if !ok || in.Screen == "" {
		in.Screen = ScreenFrames
	}
	return in
}

// DeclareLiveInput declares a model's live input, for the adapter that
// serves it; undo takes the declaration back.
func DeclareLiveInput(provider, model string, in LiveInput) (undo func()) {
	key := liveKey(provider, model)
	liveMu.Lock()
	previous, had := liveInputs[key]
	liveInputs[key] = in
	liveMu.Unlock()
	return func() {
		liveMu.Lock()
		defer liveMu.Unlock()
		if had {
			liveInputs[key] = previous
		} else {
			delete(liveInputs, key)
		}
	}
}
