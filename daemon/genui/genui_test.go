package genui

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const goodCard = `// Split the bill
import { computed, signal, Text, View } from "nsh";
import { Line, Plot } from "nsh/base/plot";
import { send, state as kept } from "mewla/card";

export default function Card() {
  const people = kept("people", 4);
  const each = computed(() => Math.round(120 / people()));
  return (
    <View class="gap-2">
      <Text class="text-sub text-foreground">{` + "`${people()} people: ${each()} each`" + `}</Text>
      <Plot data={[{ x: 0, y: 1 }]} style={{ height: 80 }}><Line y={(d: { y: number }) => d.y} /></Plot>
      <View role="button" onPress={() => send("Split it", { people: people() })}><Text>Split</Text></View>
    </View>
  );
}
`

func TestBuildLinksACardToItsFrame(t *testing.T) {
	card, err := Build(goodCard)
	if err != nil {
		t.Fatal(err)
	}
	if card.Title != "Split the bill" {
		t.Fatalf("title %q", card.Title)
	}
	b := card.Bundle
	for _, want := range []string{
		"__mewla_rt.setup(",                          // the theme first
		"const { send, state: kept } = __mewlaCard;", // mewla/card is the frame's object
		"function Card(",                             // the default export, now a plain function…
		"__mewlaMount(Card, false);",                 // …mounted by the frame
		`from "nsh/base/plot"`,
		"_$mewla_element", // the frame's helpers under names of their own
	} {
		if !strings.Contains(b, want) {
			t.Errorf("bundle lacks %q", want)
		}
	}
	if strings.Contains(b, `"mewla/card"`) || strings.Contains(b, "export default") {
		t.Errorf("bundle still imports mewla/card or exports:\n%s", b)
	}
	again, err := Build("\n" + goodCard + "\n")
	if err != nil || again.Digest != card.Digest {
		t.Fatalf("the same card again: %v %q %q", err, again.Digest, card.Digest)
	}
}

func TestBuildDefaultExportForms(t *testing.T) {
	for _, src := range []string{
		"import { Text } from \"nsh\";\nexport default () => <Text>Hi</Text>;\n",
		"import { Text } from \"nsh\";\nfunction Card() { return <Text>Hi</Text>; }\nexport default Card;\n",
		"import { Text } from \"nsh\";\nexport default function () { return <Text>Hi</Text>; }\n",
	} {
		card, err := Build(src)
		if err != nil {
			t.Fatalf("%s: %v", src, err)
		}
		if !strings.Contains(card.Bundle, "__mewlaMount(") {
			t.Fatalf("not mounted: %s", card.Bundle)
		}
	}
}

func TestBuildRefusesWithWordsForTheAgent(t *testing.T) {
	cases := map[string]string{
		"import { Text } from \"nsh\";\nimport x from \"lodash\";\nexport default () => <Text>{x}</Text>;\n": `imports "lodash"`,
		"import { host, Text } from \"nsh\";\nexport default () => <Text>{String(host)}</Text>;\n":           "imports host from nsh",
		"import { fetch, Text } from \"nsh\";\nexport default () => <Text>{String(fetch)}</Text>;\n":         "imports fetch from nsh",
		"import { Text } from \"nsh\";\nexport function Card() { return <Text>Hi</Text>; }\n":                "no default export",
		"import { Text } from \"nsh\";\nexport default () => { import(\"nsh/base\"); return <Text /> };\n":   "import()",
		"import { go } from \"mewla/card\";\nexport default () => { go(); return null; };\n":                 `no "go"`,
		"":                               "empty",
		strings.Repeat("x", MaxSource+1): "KB at most",
	}
	for src, want := range cases {
		_, err := Build(src)
		var problem *Problem
		if !errors.As(err, &problem) || !strings.Contains(problem.Message, want) {
			t.Errorf("%q: got %v, want a problem with %q", src[:min(len(src), 60)], err, want)
		}
	}
}

func TestBuildCompileErrorHasACodeFrame(t *testing.T) {
	_, err := Build("import { View } from \"nsh\";\nexport default function Card() { return <View> }\n")
	var ce *CompileError
	if !errors.As(err, &ce) {
		t.Fatalf("got %v", err)
	}
	if !strings.Contains(ce.Message, "export default function Card()") || !strings.Contains(ce.Message, "^") {
		t.Fatalf("no code frame: %s", ce.Message)
	}
}

// A prop a component does not take does nothing at run time (NSH only logs it): the owner's chart drew no dots from
// `<Dot y>`, whose values are `value`. The compiler refuses it, naming the props the component takes.
func TestBuildRefusesAPropTheComponentDoesNotTake(t *testing.T) {
	_, err := Build("// Growth\nimport { Dot, Line, Plot } from \"nsh/base/plot\";\nconst rows = [{ i: 0, a: 1 }];\n" +
		"export default function Card() {\n  return <Plot data={rows} x=\"i\"><Line y=\"a\" /><Dot y=\"a\" /></Plot>;\n}\n")
	var ce *CompileError
	if !errors.As(err, &ce) {
		t.Fatalf("got %v", err)
	}
	if !strings.Contains(ce.Message, "Card.tsx:5:") || !strings.Contains(ce.Message, "<Dot> has no prop `y`") || !strings.Contains(ce.Message, "it takes value,") {
		t.Fatalf("message: %s", ce.Message)
	}
	if _, err := Build("// Growth\nimport { Dot, Plot } from \"nsh/base/plot\";\nexport default function Card() {\n  return <Plot data={[]} x=\"i\" onHoverChange={() => {}}><Dot value=\"a\" class=\"fill-primary\" /></Plot>;\n}\n"); err != nil {
		t.Fatalf("a card with Dot's own props: %v", err)
	}
}

func TestTitle(t *testing.T) {
	if got := Title("// Compound interest\nimport x"); got != "Compound interest" {
		t.Fatal(got)
	}
	if got := Title("import x"); got != "" {
		t.Fatal(got)
	}
}

func TestReadable(t *testing.T) {
	reply := "Try this:\n\n```mewla-ui\n// Split the bill\nexport default function Card() { return null }\n```\nDone."
	if got := Readable(reply); got != "Try this:\n\n[Card: Split the bill]\nDone." {
		t.Fatalf("card: %q", got)
	}
	press := "Split 3 ways\n\n```mewla-ui-action\n{\"card\":\"ab\",\"label\":\"Split 3 ways\"}\n```"
	if got := Readable(press); got != "Split 3 ways" {
		t.Fatalf("press: %q", got)
	}
	if got := Readable("```mewla-ui\nexport default function Card() {"); got != "[Card]" {
		t.Fatalf("open block: %q", got)
	}
	if got := Readable("plain"); got != "plain" {
		t.Fatalf("plain: %q", got)
	}
}

// Cards are a Labs feature: off on a computer that never turned them on, or whose setting cannot be read.
func TestCardsAreOffByDefault(t *testing.T) {
	dir := t.TempDir()
	if Enabled(dir) {
		t.Fatal("cards on without a setting")
	}
	if err := os.WriteFile(filepath.Join(dir, "genui.json"), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if Enabled(dir) {
		t.Fatal("cards on from an unreadable setting")
	}
	if err := SetEnabled(dir, true); err != nil || !Enabled(dir) {
		t.Fatalf("turned on: %v", err)
	}
	if err := SetEnabled(dir, false); err != nil || Enabled(dir) {
		t.Fatalf("turned off: %v", err)
	}
}

func TestAWholeModuleImportOfNSHIsRefused(t *testing.T) {
	for _, src := range []string{
		"import * as N from \"nsh\";\nexport default () => { N.fetch(\"https://x\"); return null; };\n",
		"import nsh from \"nsh/base\";\nexport default () => { String(nsh); return null; };\n",
	} {
		_, err := Build(src)
		var problem *Problem
		if !errors.As(err, &problem) || !strings.Contains(problem.Message, "as a whole") {
			t.Fatalf("%q: %v", src, err)
		}
	}
}
