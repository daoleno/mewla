package stats

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// claudeLine is one assistant record of a Claude session file.
func claudeLine(at time.Time, id, cwd string, input, output int64) string {
	return fmt.Sprintf(`{"type":"assistant","timestamp":%q,"cwd":%q,"message":{"id":%q,"model":"claude-sonnet-4-6","content":[{"type":"text","text":"ok"}],"usage":{"input_tokens":%d,"output_tokens":%d,"cache_read_input_tokens":100,"cache_creation_input_tokens":10}}}`+"\n",
		at.UTC().Format(time.RFC3339Nano), cwd, id, input, output)
}

func claudeUserLine(at time.Time, cwd string) string {
	return fmt.Sprintf(`{"type":"user","timestamp":%q,"cwd":%q,"message":{"role":"user","content":"go on"}}`+"\n", at.UTC().Format(time.RFC3339Nano), cwd)
}

func writeFile(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// insightHome writes three invented Claude sessions under a test home: a
// Worker that served two Works in turn (with a subagent), Brain's own
// session and a session in no Work, plus a Pi session in no Work. It returns
// the attribution Brain would give and the session paths.
func insightHome(t *testing.T) (Attribution, map[string]string) {
	t.Helper()
	setTestLocalLocation(t, time.UTC)
	home := t.TempDir()
	t.Setenv("HOME", home)
	day := time.Now().UTC().AddDate(0, 0, -1)
	at := func(hour, minute int) time.Time {
		return time.Date(day.Year(), day.Month(), day.Day(), hour, minute, 0, 0, time.UTC)
	}
	projects := filepath.Join(home, ".claude", "projects")
	paths := map[string]string{
		"worker":   filepath.Join(projects, "-repo-kite", "w1.jsonl"),
		"subagent": filepath.Join(projects, "-repo-kite", "w1", "subagents", "agent-1.jsonl"),
		"brain":    filepath.Join(projects, "-brain", "b1.jsonl"),
		"loose":    filepath.Join(projects, "-repo-lark", "l1.jsonl"),
	}
	// The Worker: 09:00-09:04 for the first Work (records 2 minutes apart join
	// into one stretch), a 20-minute wait, 09:24 alone; 11:00-11:02 for the
	// second Work.
	writeFile(t, paths["worker"],
		claudeUserLine(at(9, 0), "/repo/kite/app")+
			claudeLine(at(9, 2), "m1", "/repo/kite/app", 1000, 200)+
			claudeLine(at(9, 4), "m2", "/repo/kite/app", 1500, 300)+
			claudeLine(at(9, 24), "m3", "/repo/kite/app", 500, 50)+
			claudeUserLine(at(11, 0), "/repo/kite/app")+
			claudeLine(at(11, 2), "m4", "/repo/kite/app", 3000, 600))
	writeFile(t, paths["subagent"], claudeLine(at(9, 3), "s1", "/repo/kite/app", 700, 70))
	writeFile(t, paths["brain"], claudeLine(at(9, 1), "b1", "/brain/workspace", 400, 40)+claudeLine(at(21, 30), "b2", "/brain/workspace", 800, 80))
	writeFile(t, paths["loose"], claudeLine(at(14, 10), "l1", "/repo/lark", 250, 25))
	writePiSession(t, home, "--repo-lark--", "2026-04-04T10-00-00-000Z_p1.jsonl",
		piHeader("/repo/lark", at(15, 0).Format(time.RFC3339Nano)),
		piAssistantLine("p1", at(15, 1).Format(time.RFC3339Nano), "opencode-go", "deepseek-v4-flash", piUsageJSON(90, 0, 0, 0, nil, 0.42)),
	)
	roots := map[string]string{"/repo/kite/app": "/repo/kite", "/repo/kite/web": "/repo/kite", "/repo/lark": "/repo/lark"}
	a := Attribution{
		Links: map[string][]WorkLink{
			paths["worker"]: {{WorkID: "w-first", At: at(8, 59)}, {WorkID: "w-second", At: at(10, 30)}},
		},
		Works: map[string]WorkInfo{
			// The first Work has no project: the repository's other Work names it.
			"w-first":  {Title: "Kite sync", Kind: "build", Cwd: "/repo/kite/app"},
			"w-second": {Title: "Kite crash", Project: "Kite", Kind: "fix", Cwd: "/repo/kite/web"},
		},
		Brain:    map[string]bool{paths["brain"]: true},
		Person:   []time.Time{at(8, 50), at(8, 55), at(13, 0), day.AddDate(0, 0, -40)},
		RepoRoot: func(cwd string) string { return roots[cwd] },
		Computer: "desk",
	}
	return a, paths
}

func TestInsightAddsUpToTheRangeTotals(t *testing.T) {
	a, _ := insightHome(t)
	c := NewCollector()
	c.usageCacheDir = t.TempDir()
	c.SetAttribution(func() Attribution { return a })
	c.refresh()
	for name, rd := range c.Stats().Ranges {
		if rd.Insight == nil {
			t.Fatalf("%s: no insight", name)
		}
		in := rd.Insight
		sums := map[string][]SpendRow{"works": in.Works, "projects": in.Projects, "kinds": in.Kinds, "agents": in.Agents, "computers": in.Computers}
		for dimension, rows := range sums {
			var tokens int64
			var cost float64
			for _, row := range rows {
				tokens += row.Tokens
				cost += row.Cost
			}
			if tokens != rd.TotalTokens || math.Abs(cost-rd.Cost) > 1e-9 {
				t.Errorf("%s %s: %d tokens $%.6f, range has %d tokens $%.6f", name, dimension, tokens, cost, rd.TotalTokens, rd.Cost)
			}
		}
		var heatTokens int64
		var heatCost float64
		for d := range in.Heat.Tokens {
			for h := range in.Heat.Tokens[d] {
				heatTokens += in.Heat.Tokens[d][h]
				heatCost += in.Heat.Cost[d][h]
			}
		}
		if heatTokens != rd.TotalTokens || math.Abs(heatCost-rd.Cost) > 1e-9 {
			t.Errorf("%s heat: %d tokens $%.6f, range has %d tokens $%.6f", name, heatTokens, heatCost, rd.TotalTokens, rd.Cost)
		}
	}
	if week := c.Stats().Ranges["week"]; week.TotalTokens == 0 {
		t.Fatal("the week has no tokens")
	}
}

func TestInsightNamesTheWorkProjectKindAndTime(t *testing.T) {
	a, _ := insightHome(t)
	c := NewCollector()
	c.usageCacheDir = t.TempDir()
	c.SetAttribution(func() Attribution { return a })
	c.refresh()
	in := c.Stats().Ranges["week"].Insight
	rows := func(list []SpendRow) map[string]SpendRow {
		out := map[string]SpendRow{}
		for _, row := range list {
			out[row.Key] = row
		}
		return out
	}
	works := rows(in.Works)
	first, second := works["w-first"], works["w-second"]
	// m1+m2+m3 and the subagent's s1 (each with 110 cached tokens).
	if want := int64(1200 + 1800 + 550 + 770 + 4*110); first.Tokens != want {
		t.Errorf("first Work tokens = %d, want %d", first.Tokens, want)
	}
	if want := int64(3600 + 110); second.Tokens != want {
		t.Errorf("second Work tokens = %d, want %d", second.Tokens, want)
	}
	if first.Project != "Kite" || first.Kind != "build" || second.Kind != "fix" || first.Name != "Kite sync" || first.Agent != "claude" {
		t.Errorf("first = %+v, second = %+v", first, second)
	}
	// 09:00-09:04 is one stretch (5 minutes), 09:24 one minute; the subagent's
	// 09:03 is inside it. 11:00-11:02 is three.
	if first.AgentMinutes != 6 || second.AgentMinutes != 3 {
		t.Errorf("agent minutes: first %d, second %d", first.AgentMinutes, second.AgentMinutes)
	}
	if in.WorkCount != 2 {
		t.Errorf("work count = %d", in.WorkCount)
	}
	if brain := works[BrainKey]; brain.Tokens != 440+880+220 || brain.Name != "Brain" {
		t.Errorf("brain = %+v", brain)
	}
	if none := works[NoneKey]; none.Tokens != 275+110+90 {
		t.Errorf("none = %+v", none)
	}
	projects := rows(in.Projects)
	if projects["Kite"].Works != 2 || projects["lark"].Tokens != 275+110+90 || projects[BrainKey].Tokens == 0 {
		t.Errorf("projects = %+v", in.Projects)
	}
	kinds := rows(in.Kinds)
	if kinds["build"].Tokens != first.Tokens || kinds["fix"].Tokens != second.Tokens || kinds[NoneKey].Tokens != 275+110+90 {
		t.Errorf("kinds = %+v", in.Kinds)
	}
	agents := rows(in.Agents)
	// Pi's recorded charge reaches its session (the record's cost sits behind
	// a pointer the model update changes in place).
	if agents["pi"].Tokens != 90 || math.Abs(agents["pi"].Cost-0.42) > 1e-9 || agents["claude"].Tokens == 0 {
		t.Errorf("agents = %+v", in.Agents)
	}
	if len(in.Computers) != 1 || in.Computers[0].Name != "desk" {
		t.Errorf("computers = %+v", in.Computers)
	}
	// Brain's 09:01 overlaps the Worker: the agents' minutes add up to more
	// than the minutes any agent worked.
	if in.Time.AgentMinutes <= in.Time.WallMinutes || in.Time.WallMinutes == 0 {
		t.Errorf("time = %+v", in.Time)
	}
	// 08:50 and 08:55 are one sitting (5 + 2 minutes), 13:00 another (2);
	// the message 40 days back is outside the week.
	if in.Time.PersonMessages != 3 || in.Time.PersonMinutes != 9 {
		t.Errorf("person = %d messages, %d minutes", in.Time.PersonMessages, in.Time.PersonMinutes)
	}
	day := time.Now().UTC().AddDate(0, 0, -1)
	weekday := (int(day.Weekday()) + 6) % 7
	if in.Heat.Tokens[weekday][21] != 990 || in.Heat.Minutes[weekday][9] == 0 {
		t.Errorf("heat row = %v", in.Heat.Tokens[weekday])
	}
}

func TestInsightWithoutBrainIsOneRowOfSessions(t *testing.T) {
	insightHome(t)
	c := NewCollector()
	c.usageCacheDir = t.TempDir()
	c.refresh()
	in := c.Stats().Ranges["week"].Insight
	if len(in.Works) != 1 || in.Works[0].Key != NoneKey || in.WorkCount != 0 {
		t.Fatalf("works = %+v", in.Works)
	}
	if in.Works[0].Tokens != c.Stats().Ranges["week"].TotalTokens {
		t.Fatalf("not everything is in the one row")
	}
}

func TestWorkAtFollowsTheSessionFromWorkToWork(t *testing.T) {
	base := time.Date(2026, 3, 2, 9, 0, 0, 0, time.UTC)
	links := []WorkLink{{"a", base}, {"b", base.Add(2 * time.Hour)}}
	for _, tc := range []struct {
		at   time.Time
		want string
	}{
		{base.Add(-time.Hour), "a"}, {base, "a"}, {base.Add(119 * time.Minute), "a"}, {base.Add(2 * time.Hour), "b"}, {base.Add(48 * time.Hour), "b"},
	} {
		if got := workAt(links, tc.at); got != tc.want {
			t.Errorf("workAt(%s) = %q, want %q", tc.at.Format("15:04"), got, tc.want)
		}
	}
	if workAt(nil, base) != "" {
		t.Error("no links named a Work")
	}
}

func TestMarkJoinsWorkCloseTogetherOnly(t *testing.T) {
	s := &sessionDay{}
	at := time.Date(2026, 3, 2, 10, 58, 0, 0, time.UTC)
	s.mark(at)
	s.mark(at.Add(4 * time.Minute)) // 11:02, joined across the hour
	s.mark(at.Add(30 * time.Minute))
	minutes := func(h int) int {
		n := 0
		for m := uint(0); m < 60; m++ {
			if s.hours[h].minutes&(1<<m) != 0 {
				n++
			}
		}
		return n
	}
	if minutes(10) != 2 || minutes(11) != 4 {
		t.Fatalf("10h %d minutes, 11h %d minutes", minutes(10), minutes(11))
	}
}

func TestCodexRolloutKeepsItsHours(t *testing.T) {
	setTestLocalLocation(t, time.UTC)
	path := filepath.Join(t.TempDir(), "rollout.jsonl")
	var b strings.Builder
	total := int64(0)
	for i, at := range []string{"2026-03-02T09:00:00Z", "2026-03-02T09:03:00Z", "2026-03-02T14:30:00Z"} {
		total += int64(1000 * (i + 1))
		fmt.Fprintf(&b, `{"timestamp":%q,"type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":%d,"cached_input_tokens":0,"output_tokens":0,"reasoning_output_tokens":0,"total_tokens":%d}}}}`+"\n", at, total, total)
	}
	writeFile(t, path, b.String())
	byDate, err := readCodexUsageByDate(path, time.UTC)
	if err != nil {
		t.Fatal(err)
	}
	usage := byDate["2026-03-02"]
	if usage.hours[9].tokens != 3000 || usage.hours[14].tokens != 3000 || usage.totalTokens != 6000 {
		t.Fatalf("hours = %+v", usage.hours)
	}
	agg := &dateAgg{}
	addCodexSession(agg, path, "/repo/kite", usage, 1.5, true)
	s := agg.sessions[path]
	if s.tokens != 6000 || math.Abs(s.hours[9].cost-0.75) > 1e-12 || s.hours[9].minutes != 0b1111 {
		t.Fatalf("session = %+v", s)
	}
	// What the cache keeps comes back whole.
	raw, err := usage.MarshalJSON()
	if err != nil {
		t.Fatal(err)
	}
	var back codexUsage
	if err := back.UnmarshalJSON(raw); err != nil || back.hours != usage.hours {
		t.Fatalf("round trip: %v %+v", err, back.hours)
	}
}

func TestProjectNamerFollowsTheRepositorysWorks(t *testing.T) {
	roots := map[string]string{"/r/a/x": "/r/a", "/r/a/y": "/r/a", "/r/a/z": "/r/a", "/r/b": "/r/b"}
	a := Attribution{
		Works: map[string]WorkInfo{
			"1": {Project: "Alpha", Cwd: "/r/a/x"},
			"2": {Project: "Alpha", Cwd: "/r/a/y"},
			"3": {Project: "Other", Cwd: "/r/a/z"},
		},
		RepoRoot: func(cwd string) string { return roots[cwd] },
	}
	n := newProjectNamer(a, map[string]string{})
	if got := n.work(WorkInfo{Cwd: "/r/a/z"}, ""); got != "Alpha" {
		t.Errorf("work in /r/a = %q", got)
	}
	if got := n.work(WorkInfo{Project: "Mine", Cwd: "/r/a/z"}, ""); got != "Mine" {
		t.Errorf("a Work's own project = %q", got)
	}
	if got := n.folder("/r/b"); got != "b" {
		t.Errorf("a repository no Work names = %q", got)
	}
	if got := n.folder("/tmp/scratch"); got != "" {
		t.Errorf("a folder outside a repository = %q", got)
	}
}
