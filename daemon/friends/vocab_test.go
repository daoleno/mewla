package friends

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestCollectVocabularyReadsOnlyNamesAndCatchesThem(t *testing.T) {
	root := t.TempDir()
	state, projects := filepath.Join(root, "state"), filepath.Join(root, "ws")
	write(t, filepath.Join(state, "work", "krakenfarm", "x"), "")
	write(t, filepath.Join(projects, "nightowl-api", ".git", "config"),
		"[remote \"origin\"]\n\turl = git@github.com:hollowtree-labs/nightowl-api.git\n")
	// A project Watch knows about outside every usual root.
	write(t, filepath.Join(state, "watch", "projects.json"),
		`[{"id":"p1","name":"Quartz Lantern","root":"/elsewhere/deep/saffron-rig","remotes":[{"name":"origin","url":"https://github.com/mossbank-co/saffron-rig.git"}],"github":{"owner":"mossbank-co","repo":"saffron-rig"}}]`)
	write(t, filepath.Join(state, "integrations.json"),
		`{"a":{"account":{"name":"Hollowtree Linear","identity":"wren-example"},"grants":{"x":"y"}}}`)
	write(t, filepath.Join(state, "computers", "computers.json"),
		`{"peers":[{"name":"Studio Rack","urls":["https://rack7.example.net:9876"],"client_seed_hex":"SECRET-SEED-VALUE"}]}`)
	write(t, filepath.Join(state, "addresses.json"), `{"entries":[{"url":"https://gateway.tailnet-xyz.ts.net"}]}`)
	write(t, filepath.Join(state, "integration-credentials.json"), `{"secrets":{"a":"SECRET-TOKEN-VALUE"}}`)

	v := CollectVocabulary(Machine{
		StateDir: state, HomeDir: filepath.Join(root, "luna-home"), ProjectRoots: []string{projects},
		Hostname: func() (string, error) { return "orchard-9.example.test", nil }, Owner: "wren-example",
	})
	for _, want := range []string{"krakenfarm", "nightowl-api", "hollowtree-labs", "Hollowtree Linear", "Studio Rack", "rack7", "orchard-9", "luna-home", "tailnet-xyz", "Quartz Lantern", "saffron-rig", "mossbank-co"} {
		found := false
		for _, term := range v.Terms {
			if term == want {
				found = true
			}
		}
		if !found {
			t.Errorf("vocabulary lacks %q", want)
		}
	}
	for _, term := range v.Terms {
		if strings.Contains(term, "SECRET") {
			t.Errorf("vocabulary took a secret: %q", term)
		}
	}
	scrubber := &Scrubber{Vocabulary: v}
	for _, text := range []string{
		"Moved krakenfarm to the new box.", "Fixed nightowl API tests.", "Synced Studio Rack.",
		"hollowtree labs wanted it Friday.", "ssh to orchard 9 failed.",
		"Rebuilt saffron rig overnight.", "mossbank co asked for a demo.", "Quartz Lantern shipped.",
	} {
		if len(scrubber.Check(text)) == 0 {
			t.Errorf("not caught: %q", text)
		}
	}
	if len(scrubber.Check("Thanks wren-example for the idea.")) != 0 {
		t.Error("the owner's public handle was refused")
	}
}

func TestPublicProjectsAreAllowedByTheSameNameRulesAndNothingElse(t *testing.T) {
	root := t.TempDir()
	state, projects := filepath.Join(root, "state"), filepath.Join(root, "ws")
	for _, name := range []string{"nightowl-api", "saffron-rig", "mewla"} {
		write(t, filepath.Join(projects, name, ".git", "config"), "")
	}
	machine := Machine{
		StateDir: state, HomeDir: filepath.Join(root, "luna-home"), ProjectRoots: []string{projects},
		Hostname: func() (string, error) { return "orchard-9.example.test", nil },
	}
	text := "Nightowl API got a drawn page, and Saffron Rig did not."
	if len((&Scrubber{Vocabulary: CollectVocabulary(machine)}).Check(text)) < 1 {
		t.Fatal("projects were not private to begin with")
	}
	machine.Public = []string{"NightOwl_API"}
	scrubber := &Scrubber{Vocabulary: CollectVocabulary(machine)}
	findings := scrubber.Check(text)
	if len(findings) != 1 || !strings.Contains(findings[0].Reason, "saffron-rig") {
		t.Fatalf("findings = %+v", findings)
	}
	for _, leak := range []string{"Nightowl API runs on orchard 9.", "Nightowl API is in /srv/nightowl/main.go", "Nightowl API: 10.1.2.3"} {
		if len(scrubber.Check(leak)) == 0 {
			t.Errorf("not caught: %q", leak)
		}
	}
	if len(scrubber.Check("Mewla now has a drawn page.")) != 0 {
		t.Error("the platform was refused")
	}
}

func TestPublicListNormalizesAndWorksWithoutAFriendsAccount(t *testing.T) {
	store := NewStore(t.TempDir())
	for _, name := range []string{"Onlora", "onlora", " ONLORA ", "On-Lora"} {
		if _, err := store.AddPublic(name); err != nil {
			t.Fatal(err)
		}
	}
	if got, _ := store.Public(); len(got) != 1 || got[0] != "Onlora" {
		t.Fatalf("public = %v", got)
	}
	if _, err := store.AddPublic("--"); err == nil {
		t.Fatal("a name without letters was added")
	}
	if changed, _ := store.RemovePublic("on lora"); !changed {
		t.Fatal("remove by another spelling did nothing")
	}
	if got, _ := store.Public(); len(got) != 0 {
		t.Fatalf("public = %v", got)
	}
}
