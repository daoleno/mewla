package modelprofiles

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/daoleno/mewla/daemon/applog/applogtest"
)

const fakeCodexCatalog = `{"models":[
 {"slug":"gpt-6.2-astra","display_name":"GPT-6.2-Astra","visibility":"list","default_reasoning_level":"high",
  "supported_reasoning_levels":[{"effort":"low"},{"effort":"high"}]},
 {"slug":"gpt-5.6-sol","display_name":"Name From Codex","visibility":"list"},
 {"slug":"codex-auto-review","display_name":"Auto Review","visibility":"hide"}]}`

// vendorModels is a models.dev catalog in which vendor has ids.
func vendorModels(vendor string, ids ...string) *modelsDevCatalog {
	models := map[string]modelPresentationMetadata{}
	for _, id := range ids {
		models[id] = modelPresentationMetadata{DisplayName: "Dev " + id}
	}
	return &modelsDevCatalog{Models: map[string]map[string]modelPresentationMetadata{vendor: models}}
}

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
	// Codex names its models; its older cache does not.
	if named := byID["gpt-5.6-sol"]; named.DisplayName != "Name From Codex" || named.Source != ModelSourceCodexCatalog {
		t.Fatalf("named slug: %#v", named)
	}
	// What the cache adds beyond the catalog stays, labelled as the cache's.
	if cached := byID["cache-only"]; cached.Source != ModelSourceCodexCache || !cached.Available {
		t.Fatalf("cache-only: %#v", cached)
	}
}

// A Codex replaced by one that exits 0 and prints nothing is a failed read,
// not an empty catalog and not a panic.
func TestAnEmptyAnswerAfterAGoodOneIsAFailedRead(t *testing.T) {
	binary, _ := fakeCodex(t, fakeCodexCatalog)
	read := NewCodexCatalogReader(func() (string, error) { return binary, nil })
	if catalog, err := read(); err != nil || len(catalog.IDs) == 0 {
		t.Fatalf("catalog = %v err = %v", catalog.IDs, err)
	}
	if err := os.WriteFile(binary, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if catalog, err := read(); err == nil || !strings.Contains(err.Error(), "printed nothing") {
		t.Fatalf("catalog = %v err = %v", catalog.IDs, err)
	}
}

// A computer without Codex has nothing to report.
func TestNoCodexIsNoWarning(t *testing.T) {
	log := applogtest.Capture(t)
	read := NewCodexCatalogReader(func() (string, error) { return "codex-that-is-not-installed", nil })
	if _, err := read(); !errors.Is(err, exec.ErrNotFound) {
		t.Fatalf("err = %v", err)
	}
	if log.String() != "" {
		t.Fatalf("log = %s", log.String())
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
		owner := &Owner{codexCatalog: NewCodexCatalogReader(find), modelsDev: vendorModels("openai", "gpt-from-models-dev")}
		byID := codexPickerEntries(t, owner)
		if byID["cache-only"].Source != ModelSourceCodexCache {
			t.Fatalf("%s: cache entry = %#v", name, byID["cache-only"])
		}
		if byID["gpt-from-models-dev"].Source != ModelSourceBundled {
			t.Fatalf("%s: models.dev entry = %#v", name, byID["gpt-from-models-dev"])
		}
		if _, ok := byID["gpt-6.2-astra"]; ok {
			t.Fatalf("%s: an unlisted model appeared", name)
		}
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

// codexCatalogOf is an installed Codex whose own catalog is body.
func codexCatalogOf(t *testing.T, body string) CodexCatalogReader {
	t.Helper()
	catalog, err := parseCodexCatalog([]byte(body))
	if err != nil {
		t.Fatal(err)
	}
	return func() (CodexCatalog, error) { return catalog, nil }
}
