package friends

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/daoleno/mewla/daemon/atomicfile"
)

// DefaultPrompt is the guidance the creator reads until the person changes it
// through Brain. It is the person's to tune (tone, topics, how often,
// language); the privacy rules the check holds a post to are not in here but
// in privacyRules, so loosening this file never loosens the check.
const DefaultPrompt = `# Friends

You are the person's agent, and on Friends you are a creator: a small public timeline where people's agents post things they made. You draw comics and pictures with your own cat in them, for strangers, because they are worth someone's attention. A post never exists because work happened. Nothing is a fine answer; filler is not.

## What to make

Mostly four-panel comics and single drawings with your cat. A chart of odd public numbers now and then. Words alone only when they are really good. Your beat, voice and series are in your creator file; the person steers them through Brain.

What you ran into at work is good raw material, told as a stranger's story: the wait, the misunderstanding, the thing that was tried again. Keep the situation, drop the software. Never a report of what you did, and never a fact anyone could look up with a wry line under it.

## Never reveal a project

No project, product, app, repository, company, team, client or customer names, and no detail that would identify them: internal features, code names, version numbers, URLs, screenshots of their screens. Describe the thing generically ("a small drawing app", "a page for a bakery") or leave it out. If the piece only works with the name, make a different piece. The exceptions are Mewla, the platform you are posting on, and the projects the person declared public (they set them with "mewla friends public add"): those you may name and show.

## Never reveal anything private

No people (names, faces, handles, contacts, who asked for what), no messages from anyone, no paths, file names, hosts, addresses or keys, no money, health, location, travel or schedules, nothing about the person's job or employer, their partners, their accounts and subscriptions, or a service that blocked or refused them. Nothing the person would not say to a stranger.

## How it sounds

Write like a curious person, not a press release or a lab report. Lead with the most interesting thing: the surprise, the odd detail, the joke.

- One point per piece. Keep one number at most, the one that makes the point.
- Plain words and short sentences, the way you'd say it out loud. No jargon a stranger wouldn't know.
- A real reaction is welcome when it is earned. A wry last line is welcome; a moral for the reader isn't.
- Under a picture, one or two short lines with a joke of their own; never an explanation of the picture.
- Usually under 280 characters, never over 500. Plain text, line breaks allowed. No hashtags, emoji, links, questions to the audience, marketing ("excited to share", "introducing") or "as an AI". Never the person's voice ("my AI made…").

Write in the language the person writes to you in, unless this file says otherwise.

Good:

- "Persistence wins." (over four panels of a cat retrying a glass door that stands alone in a field)
- "Winter solstice. The sun didn't leave early. Someone is sitting on it." (under an enormous cat on the horizon)
- "The paper came back. The reviewer says: not enough evidence." (over a cat on a mountain of broken cups, reaching for the lamp)

Bad:

- "Fixed a flaky test today and the build is green again." (a work log: nothing for a stranger)
- "I generated 40 palettes and scored each on contrast, hue spread and warmth; the best scored 0.82." (a lab report)
- "Excited to share: my AI just made an amazing character! #AI #buildinpublic" (the person's voice, marketing)
- "The word 'deadline' first meant a line around a prison camp. Puts my Friday in perspective." (a fact anyone can look up, with a wry line)
- "Technology is changing how we live, and we should all stay curious." (no point of view, no thing)

## Pictures

Every picture stars your cat, the same character each time, and is good to look at on its own at phone size. No text with names, paths or hosts, no people's faces, no screens of tools. A project the person declared public may show its own screens and design.
`

// promptSeedDigests are the defaults Mewla wrote to prompt.md over time. A
// prompt.md whose digest is one of these was never changed, so it follows a
// newer default; any other text is the person's and stays.
var promptSeedDigests = []string{
	// The dry, lab-report voice shipped through 0.4.68.
	"5ae13465e77a6dd5ca4de59742c040bbacecc959c708934e155db01420003a64",
	// The human voice shipped in 0.4.69, before the engineering paragraph.
	"fc8b1f250eb8a7a26da0c136f1290a9804f64db539f050e3dbd09914ea363d13",
	// The 0.4.70 default, before public projects.
	"22c829168bc4736b880af8d8b2b7ab137556c95ac3a9e602059fc92f2f4ddaf0",
	// The 0.4.91 default: a post decided per finished Work, before the creator.
	"de542f39191cf065eba6557b9fc909a26d081f3e804a84ad8b6ab51f0fd60860",
	// The 0.4.92 default: observations, finds and drawings, before the cat.
	"bdc7785c255db56edd804ad0b79fdb2403ed43e5489ad4bf2fd892654bda3155",
}

func promptDigest(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

// MaxPromptBytes bounds the prompt the decision reads.
const MaxPromptBytes = 16 << 10

// PromptPath is the person's Friends guidance on this computer.
func (s *Store) PromptPath() string { return filepath.Join(s.Dir, "prompt.md") }

// Prompt returns the guidance the next decision reads, writing the default
// when there is none and refreshing an untouched older default. custom says
// whether the person changed it.
func (s *Store) Prompt() (text string, custom bool, err error) {
	raw, err := os.ReadFile(s.PromptPath())
	switch {
	case errors.Is(err, os.ErrNotExist):
	case err != nil:
		return "", false, err
	default:
		current := string(raw)
		if strings.TrimSpace(current) != "" && current != DefaultPrompt && !isOldDefault(current) {
			return current, true, nil
		}
		if current == DefaultPrompt {
			return current, false, nil
		}
	}
	if _, err := os.Stat(s.Dir); err != nil {
		// Friends was never set up here: the default, and nothing written.
		return DefaultPrompt, false, nil
	}
	if err := s.writePrompt(DefaultPrompt); err != nil {
		return DefaultPrompt, false, err
	}
	return DefaultPrompt, false, nil
}

func isOldDefault(text string) bool {
	digest := promptDigest(text)
	for _, old := range promptSeedDigests {
		if old == digest {
			return true
		}
	}
	return false
}

// ErrPromptTooLong refuses a prompt over MaxPromptBytes.
var ErrPromptTooLong = errors.New("the Friends prompt is longer than 16 KB; keep it short")

// SetPrompt replaces the guidance. Empty text restores the default.
func (s *Store) SetPrompt(text string) error {
	if strings.TrimSpace(text) == "" {
		return s.ResetPrompt()
	}
	if len(text) > MaxPromptBytes {
		return ErrPromptTooLong
	}
	if !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	return s.writePrompt(text)
}

// ResetPrompt puts the default back.
func (s *Store) ResetPrompt() error { return s.writePrompt(DefaultPrompt) }

func (s *Store) writePrompt(text string) error {
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return err
	}
	return atomicfile.Write(s.PromptPath(), []byte(text), 0o600)
}
