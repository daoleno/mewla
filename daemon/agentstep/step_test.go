package agentstep

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestOfBrowser(t *testing.T) {
	for _, c := range []struct {
		tool, args string
		want       Step
		told       bool
	}{
		{"browser_navigate", `{"url":"https://www.example.com/a?token=secret"}`, Step{"open", "example.com"}, true},
		{"browser_navigate", `{"url":"about:blank"}`, Step{"open", ""}, true},
		{"browser_click", `{"element":"Sign  in\nbutton","target":"e1"}`, Step{"click", "Sign in button"}, true},
		{"browser_type", `{"element":"Password","text":"hunter2"}`, Step{"type", "Password"}, true},
		{"browser_fill_form", `{"fields":[{"name":"Card","value":"4242"}]}`, Step{"type", ""}, true},
		{"browser_press_key", `{"key":"PageDown"}`, Step{"scroll", ""}, true},
		{"browser_press_key", `{"key":"Enter"}`, Step{"key", ""}, true},
		{"browser_run_code_unsafe", `{"code":"async (page) => { await page.goto('https://news.ycombinator.com/news'); }"}`, Step{"open", "news.ycombinator.com"}, true},
		{"browser_run_code_unsafe", `{"code":"async (page) => { await page.mouse.wheel(0, 400) }"}`, Step{"scroll", ""}, true},
		{"browser_evaluate", `{"function":"() => document.title"}`, Step{"work", ""}, true},
		{"browser_read", `{}`, Step{"read", ""}, true},
		{"browser_tabs", `{"action":"list"}`, Step{}, false},
		{"browser_close", ``, Step{}, false},
	} {
		got, told := OfBrowser(c.tool, json.RawMessage(c.args))
		if got != c.want || told != c.told {
			t.Errorf("%s %s = %+v, %v; want %+v, %v", c.tool, c.args, got, told, c.want, c.told)
		}
		if strings.Contains(got.What, "hunter2") || strings.Contains(got.What, "secret") {
			t.Errorf("%s tells what was typed or an address's parameters", c.tool)
		}
	}
	if got, _ := OfBrowser("browser_click", json.RawMessage(`{"element":"`+strings.Repeat("字", 200)+`"}`)); len([]rune(got.What)) != maxWhat {
		t.Errorf("a long name is %d characters", len([]rune(got.What)))
	}
}

func TestCloses(t *testing.T) {
	for _, c := range []struct {
		tool, args string
		want       bool
	}{
		{"browser_close", `{}`, true},
		{"browser_tabs", `{"action":"close","index":1}`, true},
		{"browser_tabs", `{"action":"new","url":"https://example.com"}`, false},
		{"browser_navigate", `{"url":"about:blank"}`, true},
		{"browser_navigate", `{"url":"https://example.com/about:x"}`, false},
		{"browser_run_code_unsafe", `{"code":"async (page) => { await page.click('a'); await page.close(); }"}`, true},
		{"browser_run_code_unsafe", `{"code":"async (page) => { await page.context().close() }"}`, true},
		{"browser_run_code_unsafe", `{"code":"async (page) => { file.close() }"}`, false},
		{"browser_click", `{"element":"Close"}`, false},
	} {
		if got := Closes(c.tool, json.RawMessage(c.args)); got != c.want {
			t.Errorf("Closes(%s %s) = %v", c.tool, c.args, got)
		}
	}
}
