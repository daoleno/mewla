package server

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// A big workspace folder over the socket: the first page, the next after its
// cursor, and a filter by name, each as the app asks for it.
func TestBrainWorkspaceTreePagesOverTheSocket(t *testing.T) {
	f := newBrainWorkFixture(t)
	folder := filepath.Join(f.store.WorkspacePath(), "worklog")
	for i := range 450 {
		if err := os.MkdirAll(filepath.Join(folder, fmt.Sprintf("run-%04d", i)), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	first := f.request(t, map[string]any{"type": "brain_workspace_tree", "request_id": "w1", "path": "worklog", "limit": 200})
	tree, _ := first["workspace_tree"].(map[string]any)
	entries, _ := tree["entries"].([]any)
	if first["type"] != "brain_workspace_tree" || len(entries) != 200 || tree["total"] != float64(451) || tree["folders"] != float64(450) || tree["next"] != "d:run-0199" {
		t.Fatalf("first page = %v entries, total %v, next %v", len(entries), tree["total"], tree["next"])
	}
	second := f.request(t, map[string]any{"type": "brain_workspace_tree", "request_id": "w2", "path": "worklog", "limit": 200, "page_after": "d:run-0199"})
	entries, _ = second["workspace_tree"].(map[string]any)["entries"].([]any)
	if len(entries) != 200 || entries[0].(map[string]any)["name"] != "run-0200" {
		t.Fatalf("second page = %#v", second)
	}
	filtered := f.request(t, map[string]any{"type": "brain_workspace_tree", "request_id": "w3", "path": "worklog", "limit": 200, "name_filter": "RUN-044"})
	tree = filtered["workspace_tree"].(map[string]any)
	if entries, _ := tree["entries"].([]any); len(entries) != 10 || tree["total"] != float64(10) || tree["next"] != nil {
		t.Fatalf("filtered = %#v", tree)
	}
}
