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
