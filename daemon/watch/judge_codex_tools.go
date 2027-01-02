package watch

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
)

// A read-only sandbox still lets a model run commands. Code-mode models
// can also offer apply_patch independently of the shell feature. Use the
// installed CLI's own model definitions, with no local tools or extensions.
// Nothing in the person's configuration or in the bundled catalog is edited.
func (j *judge) codexTools(ctx context.Context, path, dir, model string) ([]string, error) {
	raw, _, err := j.commandEnv(ctx, dir, []string{"CODEX_HOME=" + dir, "HOME=" + dir, "USERPROFILE=" + dir}, path, "", "debug", "models", "--bundled")
	if err != nil {
		return nil, errors.New("Codex cannot provide its bundled model list for an isolated run")
	}
	catalog, err := limitedCatalog([]byte(raw), model)
	if err != nil {
		return nil, err
	}
	file := filepath.Join(dir, "models.json")
	if err := os.WriteFile(file, catalog, 0600); err != nil {
		return nil, err
	}
	mode := "disabled"
	if j.web {
		mode = "live"
	}
	args := []string{"--web-search", mode, "--no-read-memories", "--no-subagents",
		"-c", "model_catalog_json=" + tomlString(file), "-c", "project_doc_max_bytes=0", "-c", `approval_policy="never"`}
	for _, feature := range []string{"shell_tool", "unified_exec", "view_image", "shell_snapshot", "goals", "multi_agent", "multi_agent_v2", "apps", "browser_use", "code_mode", "code_mode_host", "memories", "tool_suggest", "remote_plugin", "incremental_tools", "incremental_exec_tools", "incremental_tools_legacy"} {
		args = append(args, "--disable", feature)
	}
	return args, nil
}

func limitedCatalog(raw []byte, model string) ([]byte, error) {
	var catalog struct {
		Models []map[string]json.RawMessage `json:"models"`
	}
	if json.Unmarshal(raw, &catalog) != nil || len(catalog.Models) == 0 {
		return nil, errors.New("Codex cannot isolate this model's tools")
	}
	known := model == ""
	for _, m := range catalog.Models {
		var slug string
		if json.Unmarshal(m["slug"], &slug) != nil || slug == "" {
			return nil, errors.New("invalid Codex model list")
		}
		known = known || slug == model
		m["shell_type"] = json.RawMessage(`"disabled"`)
		m["apply_patch_tool_type"] = json.RawMessage("null")
		m["tool_mode"] = json.RawMessage("null")
		m["experimental_supported_tools"] = json.RawMessage("[]")
		for _, key := range []string{"supports_search_tool", "use_responses_lite", "include_skills_usage_instructions", "include_apps_usage_instructions", "include_plugin_usage_instructions"} {
			m[key] = json.RawMessage("false")
		}
	}
	if !known {
		return nil, errors.New("the chosen Codex model is missing from its bundled model list")
	}
	return json.Marshal(catalog)
}
