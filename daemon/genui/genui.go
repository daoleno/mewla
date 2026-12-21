// Package genui builds an agent's UI card: a small TSX module an agent writes in a ```mewla-ui block of its reply
// (guide.md is what agents read, `mewla ui --help`). The computer checks and compiles it here; the app runs the
// bundle in an NSH engine of its own inside the chat row (client/ui/chat/genui), where it may reach nothing but the
// app's `genui.*` functions: its height, the person's presses (sent to the agent as their message) and its own state.
package genui

import (
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// Language is the fence of a card in a reply: ```mewla-ui.
const Language = "mewla-ui"

// MaxSource is the most a card's module may be: a card, not an app.
const MaxSource = 32 << 10

// The modules a card may import. `nsh:rt` is the compiler's own.
var allowedImports = map[string]bool{
	"nsh":           true,
	"nsh/base":      true,
	"nsh/base/plot": true,
	"mewla/card":    true,
	"nsh:rt":        true,
}

// cardParts are what mewla/card gives (shell.tsx `__mewlaCard`); those starting `__` are the answer format's own.
var cardParts = []string{
	"send", "state", "answered", "Action", "Button", "Slider", "Box", "Row", "Stack", "Panel", "Tiles", "Divider", "Badge",
	"Text", "Heading", "Stat", "Progress", "Chart", "Table", "Steps", "Diff", "Image", "Gallery", "Choice", "Toggle", "Field",
	"Html", "__Answer", "__Prose", "__mText",
}

func isCardPart(name string) bool {
	for _, p := range cardParts {
		if p == name {
			return true
		}
	}
	return false
}

func publicCardParts() []string {
	var out []string
	for _, p := range cardParts {
		if !strings.HasPrefix(p, "__") {
			out = append(out, p)
		}
	}
	return out
}

// Names of `nsh` a card has no use for and may not import: what reaches the app around it, the network, files,
// other windows and views of the host's.
var refusedNames = map[string]bool{
	"host": true, "nativeComponent": true, "fetch": true, "WebSocket": true, "Storage": true, "storage": true,
	"openUrl": true, "Linking": true, "Clipboard": true, "clipboard": true, "WebView": true, "Window": true,
	"Application": true, "Notifications": true, "share": true, "Share": true,
}

//go:embed setup.js
var setupJS string

//go:embed shell.tsx
var shellTSX string

// Card is a built card: the bundle the app runs and its digest (the app keeps a card's bundle by it).
type Card struct {
	Bundle string `json:"bundle"`
	Digest string `json:"digest"`
	Title  string `json:"title,omitempty"`
	// Head is what every card's bundle starts with (the theme and the frame), HeadDigest its digest, and Code the rest:
	// an app that holds the head is sent only the code of each new version of a streaming card.
	Head       string `json:"-"`
	HeadDigest string `json:"-"`
	Code       string `json:"-"`
	// Answer is a card in the answer format: drawn in the reply's flow, not on a card of its own.
	Answer bool `json:"-"`
}

// Problem is why a card was refused, worded for the agent that wrote it.
type Problem struct{ Message string }

func (p *Problem) Error() string { return p.Message }

var (
	shellOnce sync.Once
	shellJS   string
	shellErr  error

	builtMu sync.Mutex
	built   = map[string]Card{}
)

func shell() (string, error) {
	shellOnce.Do(func() {
		code, err := compileModule("shell.tsx", shellTSX)
		if err != nil {
			shellErr = fmt.Errorf("genui shell: %w", err)
			return
		}
		// Its compiled helpers and templates under names of their own: a card's are `_$…` and `__nsh_ht…` too.
		code = strings.ReplaceAll(code, "_$", "_$mewla_")
		code = strings.ReplaceAll(code, "__nsh_ht", "__mewla_ht")
		shellJS = code
	})
	return shellJS, shellErr
}

var (
	importLine  = regexp.MustCompile(`(?m)^import\s+(.*?)\s+from\s+"([^"]+)";?\s*$`)
	bareImport  = regexp.MustCompile(`(?m)^import\s+"([^"]+)";?\s*$`)
	dynImport   = regexp.MustCompile(`\bimport\s*\(`)
	defaultFn   = regexp.MustCompile(`(?m)^export default (async )?function(\*?)\s+([A-Za-z_$][\w$]*)\s*\(`)
	defaultAny  = regexp.MustCompile(`(?m)^export default `)
	namedExport = regexp.MustCompile(`(?m)^export (const|let|var|function|class|async function) `)
	exportList  = regexp.MustCompile(`(?m)^export \{[^}]*\};?\s*$`)
)

// Title is a card's name for the person: its first line when that is a `//` comment, else "".
func Title(source string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(source), "\n")
	line = strings.TrimSpace(line)
	if !strings.HasPrefix(line, "//") {
		return ""
	}
	title := strings.TrimSpace(strings.TrimPrefix(line, "//"))
	if len(title) > 80 {
		title = title[:80]
	}
	return title
}

// Build checks and compiles a card's source into the bundle the app runs: a TSX module, or an answer (answer.go). A
// card it refuses comes back as a *Problem or a *CompileError, whose text the agent can act on.
func Build(source string) (Card, error) { return build(source, false) }

// BuildPartial builds the part of a card that has come while its agent still writes it: markup still open is closed,
// an unfinished script, tag or expression is left out (answer.go). Its digest is the code's: a version that adds
// nothing shown is the same card.
func BuildPartial(source string) (Card, error) { return build(source, true) }

func build(source string, partial bool) (Card, error) {
	source = strings.TrimSpace(source)
	if source == "" {
		return Card{}, &Problem{"the card is empty: write what the person sees (guide: mewla ui --help)"}
	}
	if len(source) > MaxSource {
		return Card{}, &Problem{fmt.Sprintf("the card is %d KB; a card may be %d KB at most", len(source)>>10, MaxSource>>10)}
	}
	title := Title(source)
	module, lines := source, []int(nil)
	answer := isAnswer(source)
	if answer {
		if title == "" {
			title = answerTitle(source)
		}
		if !partial {
			if err := checkAnswerParts(source); err != nil {
				return Card{}, err
			}
		}
		var err error
		if module, lines, err = answerModule(source, partial); err != nil {
			return Card{}, err
		}
	} else if partial {
		// A module is compiled whole: until its block closes, the card shows its title.
		return Card{}, &Problem{"a module is built once it is whole"}
	}
	sum := sha256.Sum256([]byte(module))
	digest := hex.EncodeToString(sum[:16])
	builtMu.Lock()
	if card, ok := built[digest]; ok {
		builtMu.Unlock()
		card.Title = title
		return card, nil
	}
	builtMu.Unlock()
	code, err := compileModule("Card.tsx", module)
	if err != nil {
		var failed *CompileError
		if answer && errors.As(err, &failed) {
			return Card{}, &CompileError{Message: answerError(failed.Message, lines)}
		}
		return Card{}, err
	}
	code, err = link(code, answer)
	if err != nil {
		return Card{}, err
	}
	frame, err := shell()
	if err != nil {
		return Card{}, err
	}
	head := setupJS + frame + "\n"
	headSum := sha256.Sum256([]byte(head))
	card := Card{Bundle: head + code, Digest: digest, Title: title, Head: head, HeadDigest: hex.EncodeToString(headSum[:12]), Code: code, Answer: answer}
	builtMu.Lock()
	if len(built) > 256 {
		built = map[string]Card{}
	}
	built[digest] = card
	builtMu.Unlock()
	return card, nil
}

// link checks a compiled card's imports and exports and joins it to the frame: `mewla/card` is the frame's object,
// and the default export is mounted.
func link(code string, answer bool) (string, error) {
	if m := bareImport.FindStringSubmatch(code); m != nil {
		return "", &Problem{fmt.Sprintf("the card imports %q: a card may import only nsh, nsh/base, nsh/base/plot and mewla/card", m[1])}
	}
	if dynImport.MatchString(code) {
		return "", &Problem{"the card loads a module with import(): a card is one module, importing only nsh, nsh/base, nsh/base/plot and mewla/card"}
	}
	var refused []string
	var failure error
	code = importLine.ReplaceAllStringFunc(code, func(line string) string {
		m := importLine.FindStringSubmatch(line)
		clause, from := m[1], m[2]
		if !allowedImports[from] {
			failure = &Problem{fmt.Sprintf("the card imports %q: a card may import only nsh, nsh/base, nsh/base/plot and mewla/card", from)}
			return line
		}
		if from != "mewla/card" && from != "nsh:rt" && !strings.HasPrefix(strings.TrimSpace(clause), "{") {
			// `import * as N from "nsh"` would reach every name, the refused ones too: a card names what it imports.
			failure = &Problem{fmt.Sprintf("the card imports %q as a whole: import the names it uses (import { View, Text } from %q)", from, from)}
			return line
		}
		if from == "nsh" || from == "nsh/base" {
			for _, name := range importedNames(clause) {
				if refusedNames[name] {
					refused = append(refused, name)
				}
			}
		}
		if from != "mewla/card" {
			return line
		}
		clause = strings.TrimSpace(clause)
		if strings.HasPrefix(clause, "* as ") {
			return "const " + strings.TrimSpace(strings.TrimPrefix(clause, "* as ")) + " = __mewlaCard;"
		}
		if !strings.HasPrefix(clause, "{") {
			failure = &Problem{`mewla/card has no default export: import { send, state, answered, Action } from "mewla/card"`}
			return line
		}
		inner := strings.TrimSuffix(strings.TrimPrefix(clause, "{"), "}")
		var parts []string
		for _, spec := range strings.Split(inner, ",") {
			spec = strings.TrimSpace(spec)
			if spec == "" {
				continue
			}
			name, alias, aliased := strings.Cut(spec, " as ")
			name = strings.TrimSpace(name)
			if !isCardPart(name) {
				failure = &Problem{fmt.Sprintf("mewla/card has no %q: it gives %s", name, strings.Join(publicCardParts(), ", "))}
				return line
			}
			if aliased {
				parts = append(parts, name+": "+strings.TrimSpace(alias))
			} else {
				parts = append(parts, name)
			}
		}
		return "const { " + strings.Join(parts, ", ") + " } = __mewlaCard;"
	})
	if failure != nil {
		return "", failure
	}
	if len(refused) > 0 {
		sort.Strings(refused)
		return "", &Problem{fmt.Sprintf("the card imports %s from nsh: a card reaches nothing outside itself; send the person's choice to the agent with send() from mewla/card", strings.Join(refused, ", "))}
	}
	mounted := ""
	switch {
	case defaultFn.MatchString(code):
		m := defaultFn.FindStringSubmatch(code)
		mounted = m[3]
		code = defaultFn.ReplaceAllString(code, "${1}function${2} ${3}(")
	case len(defaultAny.FindAllStringIndex(code, -1)) == 1:
		mounted = "__mewla_default"
		code = defaultAny.ReplaceAllString(code, "const __mewla_default = ")
	default:
		return "", &Problem{"the card has no default export: export default function Card() { … }"}
	}
	code = namedExport.ReplaceAllString(code, "$1 ")
	code = exportList.ReplaceAllString(code, "")
	return code + ";\n__mewlaMount(" + mounted + ", " + strconv.FormatBool(answer) + ");\n", nil
}

// importedNames are the bindings an import clause takes from its module ("{ a, b as c }" names a and b).
func importedNames(clause string) []string {
	start, end := strings.Index(clause, "{"), strings.LastIndex(clause, "}")
	if start < 0 || end < start {
		return nil
	}
	var names []string
	for _, spec := range strings.Split(clause[start+1:end], ",") {
		name, _, _ := strings.Cut(strings.TrimSpace(spec), " as ")
		name = strings.TrimPrefix(strings.TrimSpace(name), "type ")
		if name != "" {
			names = append(names, name)
		}
	}
	return names
}

// Guide is what agents read about cards (`mewla ui --help`).
//
//go:embed guide.md
var Guide string

// Enabled is the computer's Labs switch for cards (Settings → Labs → Interactive cards): while it is off, agents are
// not told of cards and the apps show a card's block as text. Off until turned on.
func Enabled(stateDir string) bool {
	raw, err := os.ReadFile(filepath.Join(stateDir, "genui.json"))
	if err != nil {
		return false
	}
	var setting struct {
		Enabled bool `json:"enabled"`
	}
	return json.Unmarshal(raw, &setting) == nil && setting.Enabled
}

// SetEnabled turns the switch on or off.
func SetEnabled(stateDir string, on bool) error {
	raw, _ := json.Marshal(map[string]bool{"enabled": on})
	path := filepath.Join(stateDir, "genui.json")
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// ProtocolLine is what an agent's instructions say of cards while the switch is on.
const ProtocolLine = "UI cards: when the person would rather use than read (a calculator, a choice, a chart, a plan to adjust), write that part of your reply as a mewla-ui answer, prose and parts together (mewla ui --help)."

var (
	cardBlock   = regexp.MustCompile("```" + Language + "[^\\S\\n]*\\n([\\s\\S]*?)(?:\\n```|$)")
	actionBlock = regexp.MustCompile("\\s*```" + Language + "-(?:action|error)[\\s\\S]*?(?:```|$)")
)

// Readable is text with its cards as their titles and the blocks a press or a card's error carries taken out: what a
// notification or a summary of a reply says, never a card's code.
func Readable(text string) string {
	if !strings.Contains(text, "```"+Language) {
		return text
	}
	text = actionBlock.ReplaceAllString(text, "")
	return cardBlock.ReplaceAllStringFunc(text, func(block string) string {
		match := cardBlock.FindStringSubmatch(block)
		title := Title(match[1])
		if title == "" && isAnswer(match[1]) {
			title = answerTitle(match[1])
		}
		if title != "" {
			return "[Card: " + title + "]"
		}
		return "[Card]"
	})
}
