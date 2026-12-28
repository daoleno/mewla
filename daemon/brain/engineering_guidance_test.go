package brain

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/daoleno/mewla/daemon/classifier"
	"github.com/daoleno/mewla/daemon/work"
)

func TestEngineeringGuidanceGeneratedAndLazy(t *testing.T) {
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	catalog, err := store.PlaybookCatalog()
	if err != nil {
		t.Fatal(err)
	}
	agents := string(mustReadFile(t, store.workspaceInstructionsPath()))
	if !strings.Contains(agents, "## Engineering Judgment") || len(agents) > 9700 { // 5780 + the file-link fact (2026-11-24, full path and any computer 11-25) + the person's message to a Worker (12-04) + a part per Work (12-04) + unchecked results on the list (12-10) + execution scope and quiet Work events (12-16) + UI cards (12-20) + something of theirs that does not work is the request (12-22) + a comic they ask for (12-23) + asks and the word every reply ends with (12-23) + the thing a Work belongs to (12-25) + progress leaves the chat (12-28)
		t.Fatalf("standing guidance missing or oversized: %d bytes", len(agents))
	}
	// A person asked a Gemini Brain about two Works and could not tell the answers apart (12-04): each Work's part opens
	// with its link line, which the app draws as the Work.
	if !strings.Contains(agents, "first a line holding only that Work's link, `[<title>](mewla://brain/work/<work_id>)`") {
		t.Fatal("Brain is not told to open each Work's part with its link")
	}
	// A Windows user's 0.4.27 Brain, which had no such line, sent them to WeChat for a report it named (11-24).
	if !strings.Contains(agents, "A file path named in a reply opens in Mewla with one tap, on the phone too, from any computer") || !strings.Contains(agents, "name its full path") {
		t.Fatal("Brain is not told that a path it names opens in Mewla")
	}
	if len(catalog.Playbooks) != 6 {
		t.Fatalf("expected six lazy playbooks, got %d", len(catalog.Playbooks))
	}
	methodMarkers := map[string][]string{
		"slice-work":     {"read a few actual session transcripts", "missing information", "a wrong or missing test", "a bad split", "an unclear instruction", "fix that cause"},
		"delegate-brief": {"smallest excerpt", "keeps the status, symptom and failing assertion", "tokens, cookies and secret URLs", "before reporting or saving", "reference credentials instead of echoing them", "narrower safe reproduction"},
	}
	detailMarkers := map[string]string{
		"wayfind":        "license",
		"slice-work":     "could prove the approach wrong",
		"delegate-brief": "fails before the fix and passes after",
	}
	for _, entry := range catalog.Playbooks {
		marker, relevant := detailMarkers[entry.Name]
		if !relevant {
			continue
		}
		if !strings.Contains(agents, entry.Name) || entry.Description == "" {
			t.Fatalf("method %s is not discoverable from standing guidance", entry.Name)
		}
		file, err := store.ReadWorkspaceFile(entry.Path)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(file.Content, marker) || len(file.Content) > 3500 {
			t.Fatalf("%s missing method or oversized: %d bytes", entry.Path, len(file.Content))
		}
		for _, detail := range methodMarkers[entry.Name] {
			if !strings.Contains(file.Content, detail) || strings.Contains(agents, detail) || strings.Contains(productDelegationPolicy, detail) {
				t.Fatalf("%s detail missing or duplicated in standing guidance: %q", entry.Path, detail)
			}
		}
		delete(detailMarkers, entry.Name)
	}
	if len(detailMarkers) != 0 {
		t.Fatalf("missing methods: %v", detailMarkers)
	}
	// size-proof is opened from the delegation policy, read before every brief
	// and review, like permission-block; its method stays out of standing text.
	if !strings.Contains(productDelegationPolicy, "playbooks/size-proof.md") {
		t.Fatal("delegation policy does not point to size-proof")
	}
	sizeProof, err := store.ReadWorkspaceFile("playbooks/size-proof.md")
	if err != nil {
		t.Fatal(err)
	}
	if len(sizeProof.Content) > 2100 {
		t.Fatalf("size-proof oversized: %d bytes", len(sizeProof.Content))
	}
	for _, detail := range []string{"name the one check", "the cost to undo", "about twice the building", "a person would meet it", "compacted when its conversation grows long", "Never prove a claim twice"} {
		if !strings.Contains(sizeProof.Content, detail) || strings.Contains(agents, detail) || strings.Contains(productDelegationPolicy, detail) {
			t.Fatalf("size-proof detail missing or duplicated in standing guidance: %q", detail)
		}
	}
	// The blocking rule for review findings lives in size-proof alone.
	delegateBrief, err := store.ReadWorkspaceFile("playbooks/delegate-brief.md")
	if err != nil || strings.Contains(delegateBrief.Content, "blocks acceptance only when") {
		t.Fatalf("delegate-brief still carries the finding rule: %v", err)
	}
	for _, provider := range []string{"pi", "codex"} {
		t.Run(provider, func(t *testing.T) {
			service := newTestService(t, store, &fakeWatcher{}, work.NewExecutorConfig(map[string]work.Executor{
				provider: {Name: provider, Command: provider, Kind: provider},
			}))
			bootstrap := service.hostBootstrapPrompt(service.hostExecutor())
			activation := brainHostActivationPrompt()
			handoff := formatHostConversationHandoff([]TimelineItem{{Kind: timelineKindUserMessage, Body: "hello"}})
			for name, prompt := range map[string]string{"bootstrap": bootstrap, "activation": activation, "handoff": bootstrap + "\n\n" + handoff} {
				if !strings.Contains(prompt, "AGENTS.md") || !work.IsPrivateHostPrompt(prompt) {
					t.Fatalf("%s lost guidance pointer or privacy", name)
				}
				for _, excluded := range []string{"fail-before/pass-after", "licensing", "minimum useful redacted excerpts", "actual session evidence", "/private/project/secret", "pstack"} {
					if strings.Contains(prompt, excluded) {
						t.Fatalf("%s eagerly loaded or leaked %q", name, excluded)
					}
				}
			}
			if len(activation) > 300 || len(bootstrap) > 800 || len(handoff) > 1100 {
				t.Fatalf("prompt growth: activation=%d bootstrap=%d handoff=%d", len(activation), len(bootstrap), len(handoff))
			}
			t.Logf("%s: AGENTS=%d bootstrap=%d activation=%d handoff=%d bytes", provider, len(agents), len(bootstrap), len(activation), len(handoff))
		})
	}
}

func TestEngineeringMethodDeltaSeedDelivery(t *testing.T) {
	for _, name := range []string{"slice-work.md", "delegate-brief.md", "size-proof.md"} {
		for _, repair := range []string{"startup", "housekeeping"} {
			for _, variant := range []string{"whitespace-edit", "custom-note", "unknown", "empty", "missing"} {
				t.Run(name+"/"+repair+"/"+variant, func(t *testing.T) {
					root := t.TempDir()
					store, err := NewStore(root)
					if err != nil {
						t.Fatal(err)
					}
					path := store.playbookPath(name)
					want := mustReadFile(t, path)
					old := append([]byte{}, want...)
					preserve := false
					switch variant {
					case "whitespace-edit":
						old = append(old, ' ')
						preserve = true
					case "custom-note":
						old = append(old, []byte("\nUser-owned override.\n")...)
						preserve = true
					case "unknown":
						old = []byte("# Older unrecognized playbook\n")
						preserve = true
					case "empty":
						old = []byte(" \n")
					}
					if variant == "missing" {
						err = os.Remove(path)
					} else {
						err = os.WriteFile(path, old, 0o600)
					}
					if err != nil {
						t.Fatal(err)
					}
					if repair == "startup" {
						store, err = NewStore(root)
					} else {
						_, err = newTestService(t, store, nil, nil).Housekeeping()
					}
					if err != nil {
						t.Fatal(err)
					}
					if preserve {
						want = old
					}
					if got := mustReadFile(t, path); !bytes.Equal(got, want) {
						t.Fatal("seed delivery did not preserve ownership or install current default")
					}
					report, err := newTestService(t, store, nil, nil).Housekeeping()
					if err != nil || len(report.ChangedPaths) != 0 || !bytes.Equal(mustReadFile(t, path), want) {
						t.Fatalf("repeat repair not idempotent: %+v, %v", report, err)
					}
				})
			}
		}
	}
}

func TestEngineeringGuidanceRepairsManagedHomeWithOverlays(t *testing.T) {
	root := t.TempDir()
	store, err := NewStore(root)
	if err != nil {
		t.Fatal(err)
	}
	private := map[string][]byte{}
	for _, path := range []string{"soul.md", "profile.md", "memory.md", "current.md", "worklog/private.md"} {
		private[path] = []byte("private-" + path + "\n")
		if err := os.WriteFile(filepath.Join(store.WorkspacePath(), path), private[path], 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, spec := range store.managedMarkdownSpecs() {
		stale := "user prefix  \n\n" + managedStartMarker(spec.managedID) + "\nold product\n" + managedEndMarker(spec.managedID) + "\nuser suffix\n"
		if err := os.WriteFile(spec.path, []byte(stale), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 2; i++ {
		store, err = NewStore(root)
		if err != nil {
			t.Fatal(err)
		}
		for _, spec := range store.managedMarkdownSpecs() {
			want := "user prefix  \n\n" + string(canonicalManagedBlock(spec)) + "\nuser suffix\n"
			if got := string(mustReadFile(t, spec.path)); got != want {
				t.Fatalf("%s damaged user text or duplicated guidance", spec.relativePath)
			}
		}
		for path, want := range private {
			if got := mustReadFile(t, filepath.Join(store.WorkspacePath(), path)); !bytes.Equal(got, want) {
				t.Fatalf("private overlay %s changed", path)
			}
		}
	}
	before, err := workspaceContentIdentity(store)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := newTestService(t, store, nil, nil).Housekeeping(); err != nil {
		t.Fatal(err)
	}
	after, err := workspaceContentIdentity(store)
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Fatalf("repair changed reconciled files: %v", err)
	}
}

func TestEngineeringGuidanceRefreshesExistingHost(t *testing.T) {
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	const hostID, generation = "host:@existing", "existing-generation"
	if err := store.SetHostSession(hostID, "codex"); err != nil {
		t.Fatal(err)
	}
	fw := &fakeWatcher{
		sessions: map[string]*classifier.Worker{
			hostID: {ID: hostID, Command: "codex", Hidden: true, State: classifier.StateRunning},
		},
		ownedGenerations: map[string]string{hostID: generation},
	}
	service := newTestService(t, store, fw, work.NewExecutorConfig(map[string]work.Executor{
		"codex": {Name: "codex", Command: "codex", Kind: "codex"},
	}))
	// Previous releases hashed only the role, so a method-only update was invisible.
	activation := HostActivation{SessionID: hostID, HostGeneration: generation,
		ContractDigest: fmt.Sprintf("%x", sha256.Sum256([]byte(brainWorkerRoleContract)))}
	activation.Receipt = hostActivationReceipt(activation.SessionID, activation.HostGeneration, activation.ContractDigest)
	if err := store.MarkHostActivation(activation); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if _, err := newTestService(t, store, fw, service.execs).EnsureHostSnapshot(); err != nil {
			t.Fatal(err)
		}
	}
	if len(fw.sentCalls) != 1 || !strings.Contains(fw.sentCalls[0].text, "Read AGENTS.md") {
		t.Fatalf("method upgrade must refresh existing Host once: sends=%d", len(fw.sentCalls))
	}
}

func TestHostContractDigestTracksReleaseGuidance(t *testing.T) {
	original := brainHostContractDigest()
	for _, source := range []*string{&productWorkspaceInstructions, &productDelegationPolicy, &productEnginePolicy, &productHandoffPolicy, &seedPlaybooks[0].initial, &seedPlaybooks[1].initial, &seedPlaybooks[2].initial, &productCalendarPolicy} {
		before := *source
		*source += "\nChanged release guidance.\n"
		changed := brainHostContractDigest()
		*source = before
		if changed == original || brainHostContractDigest() != original {
			t.Fatal("activation digest failed to track a product-only guidance change")
		}
	}
}

func TestEngineeringSeedUpgradeLeavesSymlinkOwnedByUser(t *testing.T) {
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(t.TempDir(), "custom.md")
	legacy := []byte("# My own wayfind\n")
	if err := os.WriteFile(target, legacy, 0o600); err != nil {
		t.Fatal(err)
	}
	path := store.playbookPath("wayfind.md")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, path); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	catalog, err := store.PlaybookCatalog()
	if err != nil {
		t.Fatal(err)
	}
	if got, err := os.Readlink(path); err != nil || got != target || !bytes.Equal(mustReadFile(t, target), legacy) {
		t.Fatalf("seed migration changed user symlink: %v", err)
	}
	for _, entry := range catalog.Playbooks {
		if entry.Name == "wayfind" {
			t.Fatal("catalog followed a user symlink")
		}
	}
}

// A train, a dentist and visa papers went into the calendar as items that never ring, 0 of 18 rang (12-28): the
// policy says what is never quiet, and Brain is told to keep a habit as it keeps a time.
func TestTheCalendarPolicyKeepsAppointmentsRinging(t *testing.T) {
	for _, words := range []string{"nobody else waits for", "Never -quiet: an appointment, a departure, an office, a deadline", "in doubt it rings", "only if the person has to do something then"} {
		if !strings.Contains(productCalendarPolicy, words) {
			t.Errorf("policies/calendar.md does not say %q", words)
		}
	}
	if !strings.Contains(productWorkspaceInstructions, "Their own times and habits, said or only in profile.md, go in the calendar at once, unasked.") {
		t.Error("a time or a habit does not go into the calendar by itself")
	}
}
