package modelprofiles

import (
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"sync"

	"github.com/daoleno/mewla/daemon/agentmodels"
	"github.com/daoleno/mewla/daemon/logonce"
)

// The Codex model list of a Connection comes from the installed Codex itself:
// `codex debug models --bundled` prints the catalog shipped inside that
// binary, offline and without a sign-in, so the picker moves with the
// installed Codex and not with Mewla's releases or with Codex's
// models_cache.json (which Codex rewrites only when it talks to OpenAI; a
// Codex on a gateway Provider leaves it weeks old). The list is read when the
// binary changes (path, size or modification time) and not again. When Codex
// is missing or does not answer, the picker falls back to models_cache.json
// and then to models.dev; an entry's Source says which one it came from.
const (
	// ModelSourceCodexCatalog marks a model the installed Codex's own catalog
	// lists. It says what Codex offers, not what a Provider serves.
	ModelSourceCodexCatalog = "codex_catalog"
)

// CodexCatalog is the installed Codex's own model list.
type CodexCatalog struct {
	IDs      []string // listed (not hidden) models, in Codex's order
	Metadata map[string]modelPresentationMetadata
}

// CodexCatalogReader reads the installed Codex's catalog; nil, or an error,
// leaves the picker on models_cache.json and models.dev.
type CodexCatalogReader func() (CodexCatalog, error)

// InstalledCodexCatalog reads the catalog of the codex a Session would start.
func InstalledCodexCatalog() CodexCatalogReader {
	return NewCodexCatalogReader(func() (string, error) { return "codex", nil })
}

// NewCodexCatalogReader reads the catalog of the binary find returns, once
// per version of that binary (agentmodels keeps the answer).
func NewCodexCatalogReader(find func() (string, error)) CodexCatalogReader {
	var (
		mu      sync.Mutex
		notes   logonce.Log
		parsed  []byte
		catalog CodexCatalog
	)
	return func() (CodexCatalog, error) {
		binary, err := find()
		if err != nil {
			return CodexCatalog{}, err
		}
		raw, err := agentmodels.Ask(binary, agentmodels.Sources[ExecutorCodex].Catalog...)
		if errors.Is(err, exec.ErrNotFound) {
			return CodexCatalog{}, err // no Codex here (agentmodels logs a lookup that hangs)
		}
		mu.Lock()
		defer mu.Unlock()
		if err == nil && (len(parsed) == 0 || &parsed[0] != &raw[0]) {
			catalog, err = parseCodexCatalog(raw)
			parsed = raw
			if err != nil {
				parsed = nil
			}
		}
		if err != nil {
			notes.Note("modelprofiles.codex_catalog", fmt.Errorf("the installed Codex did not list its models (%w); the model picker uses Codex's models_cache.json, then models.dev", err))
			return CodexCatalog{}, err
		}
		notes.Note("modelprofiles.codex_catalog", nil)
		return catalog, nil
	}
}

// parseCodexCatalog reads `codex debug models` output. Models Codex hides
// (internal or retired identities) keep their metadata but are not listed.
func parseCodexCatalog(raw []byte) (CodexCatalog, error) {
	var response CodexModelsResponse
	if err := json.Unmarshal(raw, &response); err != nil {
		return CodexCatalog{}, fmt.Errorf("decode Codex's model catalog: %w", err)
	}
	catalog := CodexCatalog{Metadata: make(map[string]modelPresentationMetadata, len(response.Models))}
	for _, entry := range response.Models {
		slug := normalizeSpace(entry.Slug)
		if ValidateModelID(slug) != nil {
			continue
		}
		if _, dup := catalog.Metadata[slug]; !dup && !strings.EqualFold(strings.TrimSpace(entry.Visibility), "hide") {
			catalog.IDs = append(catalog.IDs, slug)
		}
		catalog.Metadata[slug] = mergeModelPresentationMetadata(catalog.Metadata[slug], metadataFromWire(entry))
	}
	if len(catalog.Metadata) == 0 {
		return CodexCatalog{}, fmt.Errorf("Codex's model catalog is empty")
	}
	return catalog, nil
}
