package work

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
)

// claudeModeTailBytes is how far back a transcript is read for the mode.
const claudeModeTailBytes = 512 << 10

// ClaudePermissionMode is the permission mode a Claude transcript last records
// ("bypassPermissions", "default", "plan"…), "" when the end of it names none.
func ClaudePermissionMode(path string) string {
	if path == "" {
		return ""
	}
	file, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return ""
	}
	if offset := info.Size() - claudeModeTailBytes; offset > 0 {
		if _, err := file.Seek(offset, io.SeekStart); err != nil {
			return ""
		}
	}
	raw, err := io.ReadAll(io.LimitReader(file, claudeModeTailBytes))
	if err != nil {
		return ""
	}
	lines := bytes.Split(raw, []byte("\n"))
	for i := len(lines) - 1; i >= 0; i-- {
		if !bytes.Contains(lines[i], []byte(`"permissionMode"`)) {
			continue
		}
		var record struct {
			Type string `json:"type"`
			Mode string `json:"permissionMode"`
		}
		if json.Unmarshal(lines[i], &record) == nil && record.Mode != "" && (record.Type == "permission-mode" || record.Type == "user") {
			return record.Mode
		}
	}
	return ""
}
