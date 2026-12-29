package feed

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/daoleno/mewla/daemon/atomicfile"
	"github.com/daoleno/mewla/daemon/brain"
)

// What the feed brings and how is one text in Brain's workspace, feed.md, which
// the person and Brain write as they like. What they are like and enjoy is in
// Brain's notes, not here. One list in it is what the person says in the app:
// it stands under the heading with this mark, in whatever language that is.
const saidMark = "<!-- said -->"

func (s *Store) guidePath() string { return firstOf(s.Guide, filepath.Join(s.Dir, "feed.md")) }

// guide is feed.md as it is now; without one, what everybody starts with.
func (s *Store) guide() (string, error) {
	raw, err := os.ReadFile(s.guidePath())
	if errors.Is(err, fs.ErrNotExist) || err == nil && strings.TrimSpace(string(raw)) == "" {
		return brain.FeedGuide, nil
	}
	return string(raw), err
}

func (s *Store) changeGuide(alter func(string) string) error {
	guide, err := s.guide()
	if err != nil {
		return err
	}
	return atomicfile.Write(s.guidePath(), []byte(alter(guide)), 0o600)
}

func digest(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:8])
}

// saidIn is what the person said in the app, and the line of the text each is.
// It is named by its words: the app gives the name back to take it back.
func saidIn(guide string) (out []Said, at []int) {
	here := false
	for i, line := range strings.Split(guide, "\n") {
		if strings.HasPrefix(line, "#") {
			here = strings.Contains(line, saidMark)
		}
		words, ok := strings.CutPrefix(line, "- ")
		if words = tidy(words); !ok || !here || words == "" {
			continue
		}
		sum := sha256.Sum256([]byte(words))
		name := time.Unix(int64(binary.BigEndian.Uint32(sum[:])), int64(binary.BigEndian.Uint32(sum[4:])%1e9)).UTC()
		if slices.ContainsFunc(out, func(one Said) bool { return one.At.Equal(name) }) {
			continue
		}
		if day := len(words) - len(" (2006-01-02)"); day > 0 {
			if _, err := time.Parse(" ("+time.DateOnly+")", words[day:]); err == nil {
				words = words[:day]
			}
		}
		out, at = append(out, Said{At: name, Text: words}), append(at, i)
	}
	return out, at
}

func withSaid(guide, words string, day time.Time) string {
	guide = strings.TrimRight(guide, "\n")
	lines := strings.Split(guide, "\n")
	head := slices.IndexFunc(lines, func(line string) bool { return strings.HasPrefix(line, "#") && strings.Contains(line, saidMark) })
	line := "- " + words + " (" + day.Format(time.DateOnly) + ")"
	if head < 0 {
		return guide + "\n\n## Said in the app " + saidMark + "\n\n" + line + "\n"
	}
	end := head + 1
	for i := end; i < len(lines) && !strings.HasPrefix(lines[i], "#"); i++ {
		if strings.TrimSpace(lines[i]) != "" {
			end = i + 1
		}
	}
	return strings.Join(slices.Insert(lines, end, line), "\n") + "\n"
}

func withoutSaid(guide string, name time.Time) string {
	said, at := saidIn(guide)
	i := slices.IndexFunc(said, func(one Said) bool { return one.At.Equal(name) })
	if i < 0 {
		return guide
	}
	return strings.Join(slices.Delete(strings.Split(guide, "\n"), at[i], at[i]+1), "\n")
}

// Say writes down what the person said of the feed: the next round follows it.
// instead is what they said before and now say another way; zero is none.
func (s *Store) Say(text string, at, instead time.Time) error {
	words := []rune(tidy(text))
	if len(words) == 0 {
		return errors.New("Say what the feed should do differently.")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.changeGuide(func(guide string) string {
		return withSaid(withoutSaid(guide, instead), string(words[:min(len(words), maxSaid)]), at)
	})
}

// Unsay takes back what the person said.
func (s *Store) Unsay(name time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.changeGuide(func(guide string) string { return withoutSaid(guide, name) })
}

// MoveSaid takes what was said before there was a feed.md into it.
func (s *Store) MoveSaid() error {
	return s.change(func(kept *state) error {
		if len(kept.Said) == 0 {
			return nil
		}
		defer func() { kept.Said = nil }()
		return s.changeGuide(func(guide string) string {
			for _, one := range kept.Said {
				words := tidy(one.Text)
				if one.Why != "" {
					words += " (Brain: " + tidy(one.Why) + ")"
				}
				if there, _ := saidIn(guide); !slices.ContainsFunc(there, func(other Said) bool { return other.Text == words }) {
					guide = withSaid(guide, words, one.At)
				}
			}
			return guide
		})
	})
}
