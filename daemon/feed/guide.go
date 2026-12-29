package feed

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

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
	now := alter(guide)
	if now == guide {
		return nil
	}
	path := s.guidePath()
	if real, err := filepath.EvalSymlinks(path); err == nil {
		path = real // a link of theirs stays one
	}
	return atomicfile.Write(path, []byte(now), 0o600)
}

// list is the place of a heading with these words in it, and of the end of
// what stands under it; -1 is none.
func list(lines []string, heading string) (head, end int) {
	head = slices.IndexFunc(lines, func(line string) bool { return strings.HasPrefix(line, "#") && strings.Contains(line, heading) })
	end = head + 1
	for i := end; head >= 0 && i < len(lines) && !strings.HasPrefix(lines[i], "#"); i++ {
		if strings.TrimSpace(lines[i]) != "" {
			end = i + 1
		}
	}
	return head, end
}

// saidIn is what the person said in the app.
func saidIn(guide string) (said []string) {
	lines := strings.Split(guide, "\n")
	if head, end := list(lines, saidMark); head >= 0 {
		for _, line := range lines[head:end] {
			if words, ok := strings.CutPrefix(line, "- "); ok && tidy(words) != "" {
				said = append(said, tidy(words))
			}
		}
	}
	return said
}

// with is the text with one more line under a heading, which is made at the
// foot when there is none.
func with(guide, heading, title, words string) string {
	guide = strings.TrimRight(guide, "\n")
	lines := strings.Split(guide, "\n")
	head, end := list(lines, heading)
	if head < 0 {
		return guide + "\n\n## " + title + "\n\n- " + words + "\n"
	}
	if slices.Contains(lines[head:end], "- "+words) {
		return guide + "\n"
	}
	return strings.Join(slices.Insert(lines, end, "- "+words), "\n") + "\n"
}

func withSaid(guide, words string) string {
	return with(guide, saidMark, "Said in the app "+saidMark, words)
}

func withoutSaid(guide, words string) string {
	lines := strings.Split(guide, "\n")
	head, end := list(lines, saidMark)
	for i := head + 1; i < end; i++ {
		if line, ok := strings.CutPrefix(lines[i], "- "); ok && tidy(line) == words {
			return strings.Join(slices.Delete(lines, i, i+1), "\n")
		}
	}
	return guide
}

// Say writes down what the person said of the feed: the next round follows it.
// instead is what they said before and now say another way, or, with no text,
// take back.
func (s *Store) Say(text, instead string) error {
	words := []rune(tidy(text))
	if len(words) == 0 && instead == "" {
		return errors.New("Say what the feed should do differently.")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.changeGuide(func(guide string) string {
		if guide = withoutSaid(guide, instead); len(words) == 0 {
			return guide
		}
		return withSaid(guide, string(words[:min(len(words), maxSaid)]))
	})
}

// MoveSaid takes what was kept before there was a feed.md into it: what the
// person said, below it what Brain had learned, and what they took back of that.
func (s *Store) MoveSaid() error {
	return s.change(func(kept *state) error {
		err := s.changeGuide(func(guide string) string {
			for _, one := range kept.Said {
				if one.Why == "" {
					guide = withSaid(guide, tidy(one.Text))
				}
			}
			for _, one := range kept.Said {
				if one.Why != "" {
					guide = with(guide, "Learned by Brain", "Learned by Brain", tidy(one.Text+" ("+one.Why+")"))
				}
			}
			for _, one := range kept.TakenBack {
				guide = with(guide, "Don't want", "Don't want", tidy(one.Text))
			}
			return guide
		})
		if err == nil {
			kept.Said, kept.TakenBack = nil, nil
		}
		return err
	})
}
