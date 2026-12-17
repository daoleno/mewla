package connections

import (
	"os"
	"path/filepath"
)

// gws loads the first .env file in its working directory or a parent. It runs
// in a directory owned by this daemon, under Mewla's state, never a shared
// location such as /tmp, holding an empty .env so none above it is read.
func cloudWorkDir(binary string) string {
	if filepath.Base(binary) != "gws" {
		return ""
	}
	root := os.Getenv("MEWLA_STATE_DIR")
	if root == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return gwsFallbackWorkDir()
		}
		root = filepath.Join(home, ".mewla")
	}
	dir := filepath.Join(root, "cli", "gws", "run")
	if os.MkdirAll(dir, 0700) != nil {
		return gwsFallbackWorkDir()
	}
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || info.Mode().Perm()&0077 != 0 || !ownedByUs(info) || gwsEmptyEnv(dir) != nil {
		return gwsFallbackWorkDir()
	}
	return dir
}

// gwsEmptyEnv leaves an empty .env in dir.
func gwsEmptyEnv(dir string) error {
	return os.WriteFile(filepath.Join(dir, ".env"), nil, 0600)
}

// A unique directory we just created is ours by construction.
func gwsFallbackWorkDir() string {
	dir, err := os.MkdirTemp("", "mewla-gws-")
	if err != nil || gwsEmptyEnv(dir) != nil {
		return ""
	}
	return dir
}
