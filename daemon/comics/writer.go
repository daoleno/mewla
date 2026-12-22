package comics

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// The writer is the person's own agent on this computer. It reads the moment,
// finds four endings and scripts one; a second, separate reading lists what is
// private, at the same time, so checking costs no wait. Neither may use a tool
// that reaches outside, and only the script goes further than this file.

//go:embed writer.md
var writerSystem string

//go:embed lister.md
var listerSystem string

//go:embed line.md
var lineSystem string

// AskFunc puts one question to the person's agent and returns its structured
// answer. images are paths on this computer.
type AskFunc func(ctx context.Context, system, prompt, schema string, images []string) (json.RawMessage, error)

const (
	writerSchema = `{"type":"object","additionalProperties":false,"required":["ok","decline","taken_out","punchlines","slips","chosen","title","cast","things","panels"],"properties":{` +
		`"ok":{"type":"boolean"},"decline":{"type":"string"},"taken_out":{"type":"array","items":{"type":"string"}},` +
		`"punchlines":{"type":"array","items":{"type":"string"}},"slips":{"type":"array","items":{"type":"string"}},"chosen":{"type":"integer","description":"1-based"},"title":{"type":"string"},` +
		`"cast":{"type":"array","items":{"type":"string"}},"things":{"type":"array","items":{"type":"string"}},` +
		`"panels":{"type":"array","items":{"type":"object","additionalProperties":false,"required":["picture","caption"],"properties":{"picture":{"type":"string"},"caption":{"type":"string"}}}}}}`
	listerSchema = `{"type":"object","additionalProperties":false,"required":["private"],"properties":{"private":{"type":"array","items":` +
		`{"type":"object","additionalProperties":false,"required":["kind","written","english"],"properties":{"kind":{"type":"string","enum":["person","company","place","date","amount","number","other"]},"written":{"type":"string"},"english":{"type":"string"}}}}}}`
	lineSchema = `{"type":"object","additionalProperties":false,"required":["ok","panel","caption","private"],"properties":{"ok":{"type":"boolean"},"panel":{"type":"integer"},"caption":{"type":"string"},"private":{"type":"array","items":{"type":"string"}}}}`
)

type written struct {
	OK         bool     `json:"ok"`
	Decline    string   `json:"decline"`
	TakenOut   []string `json:"taken_out"`
	Punchlines []string `json:"punchlines"`
	Slips      []string `json:"slips"`
	Chosen     int      `json:"chosen"`
	Title      string   `json:"title"`
	Script
}

// ending is the punchline the script tells.
func (w written) ending() string {
	if w.Chosen >= 1 && w.Chosen <= len(w.Punchlines) {
		return w.Punchlines[w.Chosen-1]
	}
	return w.Title
}

// moment is the writer's question about what happened.
func moment(source Source) string {
	if text := strings.TrimSpace(source.Text); text != "" {
		if source.Picture != "" {
			return "THE MOMENT is the picture, with these words:\n" + text
		}
		return "THE MOMENT:\n" + text
	}
	return "THE MOMENT is the picture."
}

func pictures(source Source) []string {
	if source.Picture == "" {
		return nil
	}
	return []string{source.Picture}
}

// write has the agent script an ending. seen are the endings the person has
// already been shown and left the ones they have not.
func (m *Manager) write(ctx context.Context, source Source, seen, left []string, again string) (written, error) {
	prompt := moment(source)
	if len(seen) > 0 {
		prompt += "\n\nThe person has already seen this ending: " + strings.Join(seen, " | ")
		if len(left) > 0 {
			prompt += "\nNow script the funniest of these instead, with its own captions: " + strings.Join(left, " | ")
		} else {
			prompt += "\nNow script a different one, with its own captions."
		}
	}
	if again != "" {
		prompt += "\n\n" + again
	}
	raw, err := m.Write(ctx, writerSystem, prompt, writerSchema, pictures(source))
	if err != nil {
		return written{}, err
	}
	var out written
	if err := json.Unmarshal(raw, &out); err != nil {
		return written{}, errors.New("the script cannot be read")
	}
	out.Script.tidy()
	return out, nil
}

// list is the second reading: what in the moment is private.
func (m *Manager) list(ctx context.Context, source Source) ([]Private, error) {
	raw, err := m.List(ctx, listerSystem, moment(source), listerSchema, pictures(source))
	if err != nil {
		return nil, err
	}
	var out struct {
		Private *[]Private `json:"private"`
	}
	if err := json.Unmarshal(raw, &out); err != nil || out.Private == nil {
		return nil, errors.New("the list of private things cannot be read")
	}
	return *out.Private, nil
}

// errPrivate is a script that still carried something private when it was
// written a second time: it is not sent.
var errPrivate = errors.New("the script still carries something private")

// script writes one ending and holds it to the gate, once more when the first
// did not pass. private is what is known to be private so far (nil: the
// moment is read for it now, beside the writing).
func (m *Manager) script(ctx context.Context, source Source, private []Private, seen, left []string) (written, []Private, error) {
	type listing struct {
		private []Private
		err     error
	}
	listed := make(chan listing, 1)
	if private == nil {
		go func() {
			found, err := m.list(ctx, source)
			listed <- listing{found, err}
		}()
	} else {
		listed <- listing{private, nil}
	}
	out, err := m.write(ctx, source, seen, left, "")
	if err != nil {
		return written{}, nil, err
	}
	if !out.OK {
		return out, nil, nil
	}
	read := <-listed
	if read.err != nil {
		// Nobody checked the moment, so nothing is sent.
		return written{}, nil, fmt.Errorf("the check for private things did not finish: %w", read.err)
	}
	known := append([]Private{}, read.private...)
	for try := 0; ; try++ {
		for _, name := range out.TakenOut {
			known = append(known, Private{Kind: kindUnsaid, Written: name})
		}
		hits := m.gate(known).Hits(out.texts()...)
		problem := out.problem()
		if len(hits) == 0 && problem == "" {
			return out, known, nil
		}
		if try == 1 {
			if len(hits) > 0 {
				return written{}, known, errPrivate
			}
			return written{}, known, errors.New("the script cannot be drawn: " + problem)
		}
		again := "Your last script cannot be used; write it again."
		if len(hits) > 0 {
			raw, _ := json.Marshal(hits)
			again += " It still carried these private things or numbers, which may appear nowhere in it, not translated and not hinted at: " + string(raw)
		}
		if problem != "" {
			again += " Also: " + problem + "."
		}
		if out, err = m.write(ctx, source, seen, left, again); err != nil {
			return written{}, known, err
		}
		if !out.OK {
			return out, known, nil
		}
	}
}

type lineChange struct {
	OK      bool     `json:"ok"`
	Panel   int      `json:"panel"`
	Caption string   `json:"caption"`
	Private []string `json:"private"`
}

// line works out which caption the person wants changed, and to what. Their
// words are new, so they get the second reading a moment gets, at the same
// time; private is what both found in them. Without it nothing is sent.
func (m *Manager) line(ctx context.Context, captions []string, asked string, moment []Private) (lineChange, []Private, error) {
	type listing struct {
		private []Private
		err     error
	}
	listed := make(chan listing, 1)
	go func() {
		found, err := m.list(ctx, Source{Text: asked})
		listed <- listing{found, err}
	}()
	var b strings.Builder
	for i, caption := range captions {
		fmt.Fprintf(&b, "Panel %d: %s\n", i+1, caption)
	}
	prompt := "THE CAPTIONS NOW:\n" + b.String() + "\nTHE PERSON WROTE:\n" + asked
	var private []Private
	for try := 0; ; try++ {
		raw, err := m.List(ctx, lineSystem, prompt, lineSchema, nil)
		if err != nil {
			return lineChange{}, nil, err
		}
		var out lineChange
		if json.Unmarshal(raw, &out) != nil {
			return lineChange{}, nil, errors.New("the change cannot be read")
		}
		out.Caption = tidyCaption(out.Caption)
		if !out.OK || out.Panel < 1 || out.Panel > panelCount || out.Caption == "" || len([]rune(out.Caption)) > maxCaption {
			return lineChange{}, nil, nil
		}
		if try == 0 {
			read := <-listed
			if read.err != nil {
				return lineChange{}, nil, fmt.Errorf("the check for private things did not finish: %w", read.err)
			}
			private = read.private
		}
		for _, name := range out.Private {
			private = append(private, Private{Kind: kindUnsaid, Written: name})
		}
		hits := m.gate(moment, private).Hits(out.Caption)
		if len(hits) == 0 {
			return out, private, nil
		}
		if try == 1 {
			return lineChange{}, nil, errPrivate
		}
		list, _ := json.Marshal(hits)
		prompt += "\n\nYour last caption carried these private things or numbers; write one without them: " + string(list)
	}
}
