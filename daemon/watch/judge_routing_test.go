package watch

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRoutingAcceptsEveryRegisteredJudge(t *testing.T) {
	for _, agent := range judgeAgents {
		row := "| Watch judgment | " + agent.name + " | default | default |"
		route, found, err := parseRoutingRow(row, routingTask, func(name string) (string, error) {
			return name, nil
		})
		if err != nil || !found || route != (judgeRoute{Executor: agent.name}) {
			t.Errorf("%s: route=%#v found=%v err=%v", agent.name, route, found, err)
		}
	}
}

func TestStrictRoutingDistinguishesNoChoiceFromAnUnusableChoice(t *testing.T) {
	j, path := routedFixture(t, map[string]string{"claude": claudeOK}, routingTable)
	j.strict = true
	for _, file := range []string{"", path, path + ".missing"} {
		j.routingPath = file
		if route, routing, err := j.resolveRoute(); err != nil || route.Executor != "" || routing.Source != "automatic" {
			t.Errorf("%q: route=%#v routing=%#v err=%v", file, route, routing, err)
		}
	}
	j.routingPath = filepath.Dir(path)
	if _, _, err := j.resolveRoute(); err == nil || strings.Contains(err.Error(), j.routingPath) {
		t.Errorf("unreadable guide: %v", err)
	}

	for _, row := range []string{
		"| Watch judgment | claude | default |",
		"| Watch judgment | dsh | default | default |",
		"| Watch judgment | pi | default | default |",
		"| Watch judgment | claude | --private | default |",
		"| Watch judgment | claude | default | private text |",
	} {
		j, _ := routedFixture(t, map[string]string{"claude": claudeOK}, routingTable+row)
		j.strict = true
		j.preferred = func() string { return "claude" }
		err := (&Asker{judge: j}).Askable()
		if err == nil || !strings.Contains(err.Error(), "routing.md") || strings.Contains(err.Error(), "private") {
			t.Errorf("unusable %q: %v", row, err)
		}
	}
}

func TestRoutingNoticesRemovalOfAnExplicitExecutor(t *testing.T) {
	j, _ := routedFixture(t, map[string]string{"pi": piOK}, "| Watch judgment | pi | default | default |")
	j.strict = true
	if route, _, err := j.resolveRoute(); err != nil || route.Executor != "pi" {
		t.Fatalf("initial route=%#v err=%v", route, err)
	}
	program, err := j.lookPath("pi")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(program); err != nil {
		t.Fatal(err)
	}
	if _, _, err := j.resolveRoute(); err == nil || !strings.Contains(err.Error(), "not installed") {
		t.Fatalf("missing agent: %v", err)
	}
}
