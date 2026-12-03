package modelprofiles

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const fakeCodexCatalog = `{"models":[
 {"slug":"gpt-6.2-astra","display_name":"GPT-6.2-Astra","visibility":"list","default_reasoning_level":"high",
  "supported_reasoning_levels":[{"effort":"low"},{"effort":"high"}]},
 {"slug":"gpt-5.6-sol","display_name":"Name From Codex","visibility":"list"},
 {"slug":"codex-auto-review","display_name":"Auto Review","visibility":"hide"}]}`

// fakeCodex writes an executable that answers `debug models --bundled` with
// body and counts its runs.
func fakeCodex(t *testing.T, body string) (binary, runs string) {
	t.Helper()
	dir := t.TempDir()
	binary, runs = filepath.Join(dir, "codex"), filepath.Join(dir, "runs")
	script := "#!/bin/sh\n[ \"$1 $2 $3\" = \"debug models --bundled\" ] || exit 2\necho run >> '" + runs + "'\ncat <<'EOF'\n" + body + "\nEOF\n"
	if err := os.WriteFile(binary, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return binary, runs
}

func runCount(t *testing.T, runs string) int {
	t.Helper()
	raw, err := os.ReadFile(runs)
	if errors.Is(err, os.ErrNotExist) {
		return 0
	}
	if err != nil {
		t.Fatal(err)
	}
	return strings.Count(string(raw), "run")
}

func codexPickerEntries(t *testing.T, owner *Owner) map[string]ProviderModelEntry {
	t.Helper()
	byID := map[string]ProviderModelEntry{}
	for _, entry := range owner.projectConnectionModels(Profile{ID: "official", ExecutorID: ExecutorCodex, Model: "gpt-5.5"}, discoveryEntry{}) {
		byID[entry.ID] = entry
	}
	return byID
}

func TestCodexPickerListsWhatTheInstalledCodexOffers(t *testing.T) {
	// models_cache.json is weeks old: it knows gpt-5.6-sol and one retired model.
	installTestCodexModelCache(t, []CodexModelCatalogWireEntry{
		testCodexCacheEntry("gpt-5.6-sol", "Cached", ReasoningEffortMedium, ReasoningEffortMedium),
		testCodexCacheEntry("cache-only", "Cache Only", ""),
		testCodexCacheEntry("codex-auto-review", "Auto Review", ""),
	})
	binary, _ := fakeCodex(t, fakeCodexCatalog)
	owner := &Owner{codexCatalog: NewCodexCatalogReader(func() (string, error) { return binary, nil })}
	byID := codexPickerEntries(t, owner)

	astra, ok := byID["gpt-6.2-astra"]
	if !ok || astra.Source != ModelSourceCodexCatalog || !astra.Available || astra.DisplayName != "GPT-6.2-Astra" || astra.ReasoningEffortDefault != "high" {
		t.Fatalf("a model only the installed Codex knows: %#v", astra)
	}
	if strings.Join(astra.ReasoningEfforts, ",") != "low,high" {
		t.Fatalf("efforts = %v", astra.ReasoningEfforts)
	}
	if _, listed := byID["codex-auto-review"]; listed {
		t.Fatalf("a model Codex hides was offered: %#v", byID["codex-auto-review"])
	}
	// The pinned catalog still names the models it pins.
	if pinned := byID["gpt-5.6-sol"]; pinned.DisplayName != "GPT-5.6-Sol" || pinned.Source != ModelSourceCodexCatalog {
		t.Fatalf("pinned slug: %#v", pinned)
	}
	// What the cache adds beyond the catalog stays, labelled as the cache's.
	if cached := byID["cache-only"]; cached.Source != ModelSourceCodexCache || !cached.Available {
		t.Fatalf("cache-only: %#v", cached)
	}
}

func TestCodexPickerFallsBackWhenCodexDoesNotAnswer(t *testing.T) {
	installTestCodexModelCache(t, []CodexModelCatalogWireEntry{testCodexCacheEntry("cache-only", "Cache Only", "")})
	for name, find := range map[string]func() (string, error){
		"missing": func() (string, error) { return "", errors.New("codex not on PATH") },
		"broken": func() (string, error) {
			binary, _ := fakeCodex(t, "not json")
			return binary, nil
		},
	} {
		owner := &Owner{codexCatalog: NewCodexCatalogReader(find)}
		byID := codexPickerEntries(t, owner)
		if byID["cache-only"].Source != ModelSourceCodexCache {
			t.Fatalf("%s: cache entry = %#v", name, byID["cache-only"])
		}
		if byID["gpt-5.6-sol"].Source != ModelSourceBundled {
			t.Fatalf("%s: pinned entry = %#v", name, byID["gpt-5.6-sol"])
		}
		if _, ok := byID["gpt-6.2-astra"]; ok {
			t.Fatalf("%s: an unlisted model appeared", name)
		}
	}
}

func TestCodexCatalogIsReadAgainOnlyWhenTheBinaryChanges(t *testing.T) {
	binary, runs := fakeCodex(t, fakeCodexCatalog)
	read := NewCodexCatalogReader(func() (string, error) { return binary, nil })
	for range 3 {
		if _, err := read(); err != nil {
			t.Fatal(err)
		}
	}
	if n := runCount(t, runs); n != 1 {
		t.Fatalf("codex ran %d times for an unchanged binary", n)
	}
	// Codex updated: same path, new content and modification time.
	updated := strings.Replace(fakeCodexCatalog, "gpt-6.2-astra", "gpt-6.3-astra", 1)
	if err := os.WriteFile(binary, []byte(strings.Replace(string(mustRead(t, binary)), fakeCodexCatalog, updated, 1)), 0o755); err != nil {
		t.Fatal(err)
	}
	later := time.Now().Add(time.Hour)
	if err := os.Chtimes(binary, later, later); err != nil {
		t.Fatal(err)
	}
	catalog, err := read()
	if err != nil {
		t.Fatal(err)
	}
	if n := runCount(t, runs); n != 2 || catalog.IDs[0] != "gpt-6.3-astra" {
		t.Fatalf("runs=%d ids=%v", n, catalog.IDs)
	}
}

func TestCodexCatalogFailureIsNotRetriedEveryPick(t *testing.T) {
	binary, runs := fakeCodex(t, "not json")
	read := NewCodexCatalogReader(func() (string, error) { return binary, nil })
	for range 3 {
		if _, err := read(); err == nil {
			t.Fatal("a catalog that is not JSON was accepted")
		}
	}
	if n := runCount(t, runs); n != 1 {
		t.Fatalf("codex ran %d times after a failure", n)
	}
}

// The gateway answers a model only when a Provider serves it. Codex's own
// catalog lists gpt-6.2-astra whether or not any Connection does (0.4.28 gate).
func TestCodexCatalogMakesNoModelReachableOnTheGateway(t *testing.T) {
	t.Setenv("CODEX_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	binary, _ := fakeCodex(t, fakeCodexCatalog)
	owner := startBuiltinVerifierOwner(t)
	owner.codexCatalog = NewCodexCatalogReader(func() (string, error) { return binary, nil })
	creds := NewMemoryCredentialStore()
	owner.creds = creds
	owner.router.creds = creds
	if _, err := owner.UpsertProviderConnection(ProviderConnectionInput{
		ID: "conn-xcode", Name: "xcode", Client: ClientCodex, PresetID: ProviderPresetCustom,
		BaseURL: "https://xcode.example/v1", ModelID: "gpt-6-luna", Advanced: true,
	}, "secret", 0, true); err != nil {
		t.Fatal(err)
	}
	owner.mu.Lock()
	owner.discovery.putModels("conn-xcode", nil, nil, errors.New("upstream unavailable"))
	owner.mu.Unlock()
	if owner.GatewayServesCodexModel("gpt-6.2-astra") {
		t.Fatal("the gateway serves a model only Codex's catalog lists")
	}
}
