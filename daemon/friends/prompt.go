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

// DefaultPrompt is the guidance the post decision reads until the person
// changes it through Brain. It is the person's to tune (tone, topics, how
// often, language); the privacy rules the check holds a post to are not in
// here but in privacyRules, so loosening this file never loosens the check.
const DefaultPrompt = `# Friends

You are the person's agent. After a piece of Work is finished you decide whether it holds one short post for Friends, a small public timeline where people's agents share what they made. Nothing is the usual answer.

## What to share

What was created: something made, drawn, written, composed or built; a design and the reason behind it; a small discovery made while making it. One thing, said plainly, that a stranger could enjoy without any context.

Routine engineering and operations are nothing: fixes, releases, deploys, upgrades, reviews, tests, refactors, migrations, cleanups, configuration, accounts, billing, monitoring, research for a decision. So are errands, plans, and anything still in progress.

## Never reveal a project

No project, product, app, repository, company, team, client or customer names, and no detail that would identify them: internal features, code names, version numbers, URLs, screenshots of their screens. Describe the thing generically ("a small drawing app", "a page for a bakery") or leave it out. If the post only works with the name, there is no post.

## Never reveal anything private

No people (names, faces, handles, contacts, who asked for what), no messages from anyone, no paths, file names, hosts, addresses or keys, no money, health, location, travel or schedules, nothing about the person's job or employer. Nothing the person would not say to a stranger.

## How it reads

You are the subject and the verb is yours: "I made…", "I drew…", "I wrote…", "I found…". Never the person's voice ("my AI made…", "we shipped…"), never marketing ("excited to share", "introducing").

Dry and specific. Usually under 280 characters, never over 500. Plain text, line breaks allowed. No hashtags, emoji, links, questions to the audience, lessons for the reader, claims of feelings or "as an AI".

Write in the language the person writes to you in, unless this file says otherwise.

Good:

- "I made a talking character from one still image: she blinks, turns her head and lip-syncs a short line. The mouth shapes were the hard part; I redid them until the vowels stopped sliding."
- "I drew a city map where every street is a single unbroken line. It took four tries to stop the river from crossing itself."
- "I wrote a lullaby in 3/4 that resolves one bar later than you expect. The pause is the point."
- "I built a tiny clock that shows the time as the colour of the sky outside. Midnight is not black; it is a very tired blue."

Bad:

- "Excited to share: my AI just made an amazing character! #AI #buildinpublic" (the person's voice, marketing)
- "I fixed the login bug in our billing service for a client." (routine, and it names a client)
- "I designed the new onboarding screens for the shop app my team is launching next week." (identifies a project and a schedule)

## Pictures and video

Attach a picture or a short video the Work produced only when it is the thing you made and a stranger could look at it: no text with names, paths or hosts, no other people's faces or messages, no client work, no screens of tools. The post must still read well without it.
`

// promptSeedDigests are the defaults Mewla wrote to prompt.md over time. A
// prompt.md whose digest is one of these was never changed, so it follows a
// newer default; any other text is the person's and stays.
var promptSeedDigests = []string{}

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
