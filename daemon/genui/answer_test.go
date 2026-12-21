package genui

import (
	"errors"
	"regexp"
	"strings"
	"testing"
)

// An answer as an agent writes one: prose, a script by its control, markup, an expression line.
const goodAnswer = "## Savings plan\n" +
	"A steady **monthly** deposit grows faster than it looks.\n\n" +
	"<script>\n" +
	"const monthly = state(500);\n" +
	"const years = state(10);\n" +
	"const rows = computed(() => Array.from({ length: years() + 1 }, (_, y) => ({ y, v: monthly() * 12 * y * (1 + 0.04 * y / 2) })));\n" +
	"</script>\n" +
	"<Tiles>\n" +
	"  <Stat label=\"Saved\" value={rows()[years()].v} />\n" +
	"  <Stat label=\"Per month\" value={monthly()} />\n" +
	"</Tiles>\n" +
	"<Slider label=\"Monthly\" value={monthly} min={100} max={2000} step={50} />\n" +
	"In {years} years you put in **${monthly() * 12 * years()}** and it is worth about {Math.round(rows()[years()].v)}.\n" +
	"<Chart data={rows()} x=\"y\" y=\"v\" kind=\"area\" pick />\n" +
	"{years() > 20 && <Text tone=\"muted\">That's a long time; check the rate.</Text>}\n" +
	"<Row>\n" +
	"  <Button send=\"Use this plan\" context={{ monthly: monthly(), years: years() }}>Use this plan</Button>\n" +
	"  <Button kind=\"secondary\" onPress={() => years.set(10)}>Reset</Button>\n" +
	"</Row>\n" +
	"<Each of={[1, 2, 3]}>{(n) => <Text>{`Tier ${n()} isn't {braced}`}</Text>}</Each>\n" +
	"<Html height={120}><div id=\"x\" style=\"color: red\">{not an expression}</div><script>document.getElementById('x').textContent = 'hi';</script></Html>\n"

func TestAnAnswerBuildsWithItsPartsAndProse(t *testing.T) {
	card, err := Build(goodAnswer)
	if err != nil {
		t.Fatal(err)
	}
	if card.Title != "Savings plan" {
		t.Fatalf("title %q", card.Title)
	}
	for _, want := range []string{"__mewlaMount(Card, true);", "__mText(", `state("monthly", 500)`, `state("years", 10)`, "{not an expression}"} {
		if !strings.Contains(card.Bundle, want) {
			t.Errorf("bundle lacks %q", want)
		}
	}
	module, err := Build("import { Text } from \"nsh\";\nexport default () => <Text>Hi</Text>;\n")
	if err != nil || !strings.Contains(module.Bundle, "__mewlaMount(__mewla_default, false);") {
		t.Fatalf("a module is still a module: %v", err)
	}
}

// Every moment of an answer being written builds: what is not whole yet is left out or closed.
func TestEveryPrefixOfAnAnswerBuildsWhileItStreams(t *testing.T) {
	shown := map[string]bool{}
	for n := 1; n <= len(goodAnswer); n += 3 {
		card, err := BuildPartial(goodAnswer[:n])
		if err != nil {
			t.Fatalf("at %d (%q): %v", n, goodAnswer[max(0, n-40):n], err)
		}
		shown[card.Digest] = true
	}
	if len(shown) < 10 {
		t.Fatalf("only %d versions while it streamed", len(shown))
	}
	if _, err := BuildPartial("import { Text } from \"nsh\";\nexport default () => <Te"); err == nil {
		t.Fatal("a module was built before it was whole")
	}
}

func TestPartialMarkupIsClosedWhereTheSourceStops(t *testing.T) {
	cases := map[string]string{
		"<Panel>\n  <Text>Hello wor":                    "<Panel>\n  <Text>Hello wor</Text></Panel>",
		"<Panel>\n  <Text>Hi</Text>\n  <Stat label=\"A": "<Panel>\n  <Text>Hi</Text>\n  </Panel>",
		"<Panel>\n  <Each of={xs}>{(x) => <Text>":       "<Panel>\n  </Panel>",
		"<Row><Button onPress={() => go(":               "<Row></Row>",
		"<Html height={100}><div>half":                  "",
	}
	for src, want := range cases {
		parts, err := answerParts(src, true)
		if err != nil {
			t.Fatalf("%q: %v", src, err)
		}
		got := ""
		for _, p := range parts {
			if p.kind == partMarkup {
				got = p.text
			}
		}
		if got != want {
			t.Errorf("%q closed as %q, want %q", src, got, want)
		}
	}
}

func TestAFinishedAnswerWithSomethingOpenIsRefused(t *testing.T) {
	for src, want := range map[string]string{
		"Hi\n<script>\nconst a = 1;\n":   "line 2: this <script> is never closed",
		"Hi\n\n<Panel>\n<Text>Hi</Text>": "line 3: this <Panel> is never closed",
		"Costs {price":                   "a { in the text is never closed",
	} {
		_, err := Build(src)
		var problem *Problem
		if !errors.As(err, &problem) || !strings.Contains(problem.Message, want) {
			t.Errorf("%q: %v, want %q", src, err, want)
		}
	}
}

func TestAnAnswersCompileErrorNamesItsOwnLines(t *testing.T) {
	_, err := Build("# Broken\nSome words.\n\n<script>\nconst a = ;\n</script>\n<Text>{a}</Text>\n")
	var failed *CompileError
	if !errors.As(err, &failed) {
		t.Fatalf("%v", err)
	}
	if !strings.Contains(failed.Message, "line 5:") || strings.Contains(failed.Message, "Card.tsx") {
		t.Fatalf("not by the answer's lines:\n%s", failed.Message)
	}
}

func TestStateIsKeyedByItsNameAtTheTopOnly(t *testing.T) {
	got := keyState("const a = state(1);\nconst s = state(\"Ada\");\nlet b: number = signal(2);\nconst c = state(\"own\", 3);\nfunction f() { const d = state(4); }\nconst e = state<string[]>([]);\n")
	for _, want := range []string{`state("a", 1)`, `state("s", "Ada")`, `state("b", 2)`, `state("own", 3)`, `const d = state(4)`, `state<string[]>("e", [])`} {
		if !strings.Contains(got, want) {
			t.Errorf("lacks %q:\n%s", want, got)
		}
	}
}

func TestProseKeepsCodeSpansAndEscapedBraces(t *testing.T) {
	got, err := proseTemplate("Use `{a}` and \\{b\\} for ${x}: {n()} `back`", false)
	if err != nil {
		t.Fatal(err)
	}
	want := "`Use \\`{a}\\` and {b} for $${__mText(x)}: ${__mText(n())} \\`back\\``"
	if got != want {
		t.Fatalf("%s\nwant %s", got, want)
	}
}

func TestABrowserGetsAnAnswersProseAndHTMLAndNotItsParts(t *testing.T) {
	pieces, err := Pieces("# Plan\nYou save {total()} a year.\n<script>\nconst total = state(5);\n</script>\n<Slider value={total} />\n<Chart data={[]} />\nA scene:\n<Html height={300}><canvas id=\"c\"></canvas><script>/* 3D */</script></Html>\n")
	if err != nil {
		t.Fatal(err)
	}
	var kinds []string
	for _, p := range pieces {
		kinds = append(kinds, p.Kind)
	}
	if strings.Join(kinds, ",") != "prose,part,prose,html" {
		t.Fatalf("%v", kinds)
	}
	if pieces[0].Text != "# Plan\nYou save … a year." || pieces[3].Height != 300 || !strings.Contains(pieces[3].HTML, "<canvas") {
		t.Fatalf("%+v", pieces)
	}
}

// What agents read is what the compiler takes: every block in the guide builds.
func TestEveryAnswerInTheGuideBuilds(t *testing.T) {
	blocks := strings.Split(Guide, "```mewla-ui\n")[1:]
	if len(blocks) < 4 {
		t.Fatalf("only %d blocks in the guide", len(blocks))
	}
	for _, block := range blocks {
		source := block[:strings.Index(block, "\n```")+1]
		if _, err := Build(source); err != nil {
			t.Errorf("%s\n%v", strings.SplitN(source, "\n", 2)[0], err)
		}
	}
}

// A part's prop it does not take, or a part that does not exist, would do nothing or throw where the person sees it:
// the answer is refused with its line and what there is instead.
func TestAnAnswersPartsAreChecked(t *testing.T) {
	for source, want := range map[string]string{
		"# A\n<Stat lable=\"Users\" value={3} />\n":             "line 2: <Stat> has no prop `lable` (it would do nothing); it takes label, value",
		"# A\nText\n<Stats label=\"x\" />\n":                    "line 3: there is no part <Stats>; the parts are Badge, Box, Button",
		"# A\n<Html height={90} srcdoc=\"x\"><b>x</b></Html>\n": "<Html> has no prop `srcdoc`",
	} {
		_, err := Build(source)
		var problem *Problem
		if !errors.As(err, &problem) || !strings.Contains(problem.Message, want) {
			t.Errorf("%q: got %v, want %q", source, err, want)
		}
	}
	for _, ok := range []string{
		"# A\n<script>\nfunction Pill(props) { return <Badge tone=\"good\">{props.children}</Badge>; }\nconst n = state(1);\n</script>\n<Pill>ok</Pill>\n<Stat label=\"n\" value={n() < 3 ? 1 : 2} class=\"p-2\" />\nUse `<Foo>` in prose.\n",
		"# A\n<Html height={90}><Canvas id=\"c\"></Canvas><script>const a = 1 <B; </script></Html>\n",
	} {
		if _, err := Build(ok); err != nil {
			t.Errorf("%q: %v", ok, err)
		}
	}
	if _, err := BuildPartial("# A\n<Stat lable=\"x\" value={3} />\n"); err != nil {
		t.Errorf("a version while it streams is not checked: %v", err)
	}
}

var topLevelName = regexp.MustCompile(`(?m)^(?:async )?(?:function\*? |class |(?:const|let|var) )([A-Za-z_$][\w$]*)`)
var topLevelDestructure = regexp.MustCompile(`(?m)^(?:const|let|var) \{([^}]*)\}`)

// The phone runs the shell and the answer as one script: a name the answer takes from mewla/card must not also be one of
// the shell's top-level names. On the lane phone (12-21) Codex's card put a value in its prose ({usd(…)}), the answer
// took __mText while the shell declared function __mText, and the card stopped ("invalid redefinition of global
// identifier") although `mewla ui check` and the headless tests passed.
func TestAnAnswersBundleDeclaresEachTopLevelNameOnce(t *testing.T) {
	card, err := Build("# Twice\n<script>\nconst n = state(2);\n</script>\nTwice is **{n() * 2}**.\n<Slider label=\"N\" value={n} min={0} max={9} />\n<Button send=\"Done\">Done</Button>\n")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(card.Bundle, "__mText") {
		t.Fatal("the answer's prose value does not use __mText: the test no longer covers it")
	}
	seen := map[string]int{}
	for _, m := range topLevelName.FindAllStringSubmatch(card.Bundle, -1) {
		seen[m[1]]++
	}
	for _, m := range topLevelDestructure.FindAllStringSubmatch(card.Bundle, -1) {
		for _, part := range strings.Split(m[1], ",") {
			name := strings.TrimSpace(part)
			if i := strings.LastIndex(name, ":"); i >= 0 {
				name = strings.TrimSpace(name[i+1:])
			}
			if name != "" {
				seen[name]++
			}
		}
	}
	for name, n := range seen {
		if n > 1 {
			t.Errorf("the bundle declares %s %d times at the top level: the card would not run", name, n)
		}
	}
}
