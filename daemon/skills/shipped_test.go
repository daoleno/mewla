package skills

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRemoveShippedLeavesThePersonsSkills(t *testing.T) {
	home := t.TempDir()
	write := func(dir, content, marker string) string {
		t.Helper()
		target := filepath.Join(home, dir)
		if err := os.MkdirAll(target, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(target, "SKILL.md"), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		if marker != "" {
			if err := os.WriteFile(filepath.Join(target, shippedMarker), []byte(marker+"\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		return target
	}
	hash := shippedHash(map[string][]byte{"SKILL.md": []byte("shipped\n")})
	claude := write(".claude/skills/shipped", "shipped\n", hash)
	codex := write(".codex/skills/shipped", "shipped\n", hash)
	edited := write(".pi/agent/skills/shipped", "my notes\n", hash)
	own := write(".claude/skills/own", "shipped\n", "")

	removed, err := RemoveShipped(home, func(string) string { return "" })
	if err != nil || len(removed) != 2 {
		t.Fatalf("removed %v, %v; want the two untouched copies", removed, err)
	}
	for _, gone := range []string{claude, codex} {
		if _, err := os.Stat(gone); !os.IsNotExist(err) {
			t.Fatalf("%s is still there: %v", gone, err)
		}
	}
	for _, kept := range []string{edited, own} {
		if _, err := os.Stat(filepath.Join(kept, "SKILL.md")); err != nil {
			t.Fatalf("the person's Skill is gone: %v", err)
		}
	}
}
