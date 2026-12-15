package brain

import (
	"bytes"
	"errors"
	"fmt"
	"github.com/daoleno/mewla/daemon/attachment"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	// A folder read without a limit (an app from before paging) comes whole up to this many entries.
	maxWorkspaceUnpagedEntries = 5000
	// The most one page of a folder holds, whatever a request asks for.
	maxWorkspacePageEntries = 1000
	maxWorkspaceFileBytes   = 2 << 20
)

// WorkspaceFolderRequest names one page of a workspace folder: its entries after
// After (the Next of the page before; "" from the start) that match Query, at
// most Limit of them (0: the whole folder, as apps from before paging read it).
type WorkspaceFolderRequest struct {
	Path  string
	Limit int
	After string
	Query string
}

// WorkspaceTree lists a whole workspace folder (the root without a path).
func (s *Store) WorkspaceTree(paths ...string) (WorkspaceTree, error) {
	path := ""
	if len(paths) > 0 {
		path = paths[0]
	}
	return s.WorkspaceFolder(WorkspaceFolderRequest{Path: path})
}

// WorkspaceFolder lists one level of a workspace folder, a page at a time:
// folders first, then files, each by name, the order every page shares. Only
// the names are read for the whole folder; sizes and times only for the page,
// so a folder of tens of thousands opens as fast as a small one. It reads the
// disk only, so it never waits on (or holds) the Brain store's lock.
func (s *Store) WorkspaceFolder(request WorkspaceFolderRequest) (WorkspaceTree, error) {
	if s == nil {
		return WorkspaceTree{}, fmt.Errorf("brain store is not configured")
	}
	root := s.WorkspacePath()
	if err := os.MkdirAll(root, 0o700); err != nil {
		return WorkspaceTree{}, err
	}
	relativePath, absolutePath, err := s.resolveWorkspacePath(request.Path)
	if err != nil {
		return WorkspaceTree{}, err
	}
	info, err := os.Stat(absolutePath)
	if err != nil {
		return WorkspaceTree{}, fmt.Errorf("open brain workspace directory: %w", err)
	}
	if !info.IsDir() {
		return WorkspaceTree{}, fmt.Errorf("brain workspace path is not a directory: %s", relativePath)
	}
	tree, err := workspaceFolderPage(absolutePath, relativePath, request)
	if err != nil {
		return WorkspaceTree{}, err
	}
	tree.Workspace = root
	tree.Path = relativePath
	tree.GeneratedAt = time.Now().UTC()
	return tree, nil
}

func (s *Store) ReadWorkspaceFile(path string) (WorkspaceFile, error) {
	if s == nil {
		return WorkspaceFile{}, fmt.Errorf("brain store is not configured")
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	relativePath, absolutePath, err := s.resolveWorkspacePath(path)
	if err != nil {
		return WorkspaceFile{}, err
	}
	if relativePath == "" {
		return WorkspaceFile{}, fmt.Errorf("brain workspace file path is required")
	}

	info, err := os.Lstat(absolutePath)
	if err != nil {
		return WorkspaceFile{}, fmt.Errorf("open brain workspace file: %w", err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return WorkspaceFile{}, fmt.Errorf("brain workspace file is a symlink: %s", relativePath)
	}
	if info.IsDir() {
		return WorkspaceFile{}, fmt.Errorf("brain workspace path is a directory: %s", relativePath)
	}
	if info.Size() > maxWorkspaceFileBytes {
		return WorkspaceFile{}, fmt.Errorf("brain workspace file is too large to preview")
	}

	content, err := os.ReadFile(absolutePath)
	if err != nil {
		return WorkspaceFile{}, fmt.Errorf("read brain workspace file: %w", err)
	}
	contentType := http.DetectContentType(content)
	if strings.HasPrefix(contentType, "image/") || (strings.EqualFold(filepath.Ext(relativePath), ".svg") && attachment.IsSVGPreview(content)) {
		imageURL, err := attachment.ImagePreviewDataURL(content)
		if err != nil {
			return WorkspaceFile{}, err
		}

		return WorkspaceFile{
			Name: filepath.Base(relativePath), Path: relativePath, Kind: "image", Language: "image",
			DataURL: imageURL,
			Size:    info.Size(), ModifiedAt: info.ModTime().UTC(),
		}, nil
	}
	if !isTextWorkspaceContent(content) {
		return WorkspaceFile{}, fmt.Errorf("brain workspace file is not a text file")
	}

	return WorkspaceFile{
		Name:       filepath.Base(relativePath),
		Path:       relativePath,
		Kind:       "file",
		Language:   workspaceFileLanguage(relativePath),
		Content:    string(content),
		Size:       info.Size(),
		ModifiedAt: info.ModTime().UTC(),
	}, nil
}

// workspaceName is one entry of a folder as its listing orders it.
type workspaceName struct {
	name  string
	lower string
	dir   bool
	entry os.DirEntry
}

func (n workspaceName) before(other workspaceName) bool {
	if n.dir != other.dir {
		return n.dir
	}
	if n.lower != other.lower {
		return n.lower < other.lower
	}
	return n.name < other.name
}

// workspaceCursor is where a page ended: "d:" or "f:" and the last entry's name.
// It is a position, not an entry: entries deleted or added since keep the next
// page exact (nothing skipped, nothing twice).
func workspaceCursor(name workspaceName) string {
	if name.dir {
		return "d:" + name.name
	}
	return "f:" + name.name
}

func parseWorkspaceCursor(cursor string) (workspaceName, bool) {
	kind, rest, ok := strings.Cut(cursor, ":")
	if !ok || (kind != "d" && kind != "f") {
		return workspaceName{}, false
	}
	return workspaceName{name: rest, lower: strings.ToLower(rest), dir: kind == "d"}, true
}

func workspaceFolderPage(absolutePath, relativePath string, request WorkspaceFolderRequest) (WorkspaceTree, error) {
	rawEntries, err := os.ReadDir(absolutePath)
	if err != nil {
		return WorkspaceTree{}, fmt.Errorf("list brain workspace path: %w", err)
	}
	query := strings.ToLower(strings.TrimSpace(request.Query))
	names := make([]workspaceName, 0, len(rawEntries))
	folders := 0
	for _, entry := range rawEntries {
		if entry.Type()&os.ModeSymlink != 0 {
			continue
		}
		lower := strings.ToLower(entry.Name())
		if query != "" && !strings.Contains(lower, query) {
			continue
		}
		name := workspaceName{name: entry.Name(), lower: lower, dir: entry.IsDir(), entry: entry}
		if name.dir {
			folders++
		}
		names = append(names, name)
	}
	sort.Slice(names, func(left, right int) bool { return names[left].before(names[right]) })

	tree := WorkspaceTree{Total: len(names), Folders: folders}
	limit := request.Limit
	if limit <= 0 {
		if len(names) > maxWorkspaceUnpagedEntries {
			return WorkspaceTree{}, fmt.Errorf("This folder holds %d items, more than this version of Mewla can show. Update the app to browse it.", len(names))
		}
		limit = len(names)
	} else if limit > maxWorkspacePageEntries {
		limit = maxWorkspacePageEntries
	}
	start := 0
	if request.After != "" {
		after, ok := parseWorkspaceCursor(request.After)
		if !ok {
			return WorkspaceTree{}, fmt.Errorf("brain workspace page cursor is not valid: %q", request.After)
		}
		start = sort.Search(len(names), func(index int) bool { return after.before(names[index]) })
	}

	tree.Entries = make([]WorkspaceEntry, 0, min(limit, len(names)-start))
	index := start
	for ; index < len(names) && len(tree.Entries) < limit; index++ {
		name := names[index]
		entryPath := name.name
		if relativePath != "" {
			entryPath = relativePath + "/" + entryPath
		}
		entryPath = filepath.ToSlash(entryPath)
		info, err := name.entry.Info()
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				// Gone since the folder was read: there is nothing to open.
				continue
			}
			return WorkspaceTree{}, fmt.Errorf("inspect brain workspace path %s: %w", entryPath, err)
		}
		item := WorkspaceEntry{
			Name:       name.name,
			Path:       entryPath,
			Kind:       "file",
			Size:       info.Size(),
			ModifiedAt: info.ModTime().UTC(),
		}
		if name.dir {
			item.Kind = "directory"
			item.Size = 0
		}
		tree.Entries = append(tree.Entries, item)
	}
	if index < len(names) {
		tree.Next = workspaceCursor(names[index-1])
	}
	return tree, nil
}

func (s *Store) resolveWorkspacePath(rawPath string) (relativePath string, absolutePath string, err error) {
	root := filepath.Clean(s.WorkspacePath())
	trimmed := strings.TrimSpace(rawPath)
	if trimmed == "" || trimmed == "." || trimmed == "/" {
		return "", root, nil
	}

	candidate := filepath.FromSlash(trimmed)
	if filepath.IsAbs(candidate) {
		return "", "", fmt.Errorf("brain workspace path must be relative")
	}

	absolutePath = filepath.Join(root, candidate)
	resolvedRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", "", fmt.Errorf("resolve brain workspace root: %w", err)
	}
	resolvedPath, err := filepath.EvalSymlinks(absolutePath)
	if err != nil {
		if !os.IsNotExist(err) {
			return "", "", fmt.Errorf("resolve brain workspace path: %w", err)
		}
	} else {
		resolvedRelative, err := filepath.Rel(resolvedRoot, resolvedPath)
		if err != nil {
			return "", "", fmt.Errorf("resolve brain workspace path: %w", err)
		}
		if resolvedRelative == ".." || strings.HasPrefix(resolvedRelative, ".."+string(filepath.Separator)) {
			return "", "", fmt.Errorf("brain workspace path escapes root")
		}
	}

	relativePath, err = filepath.Rel(root, absolutePath)
	if err != nil {
		return "", "", fmt.Errorf("resolve brain workspace path: %w", err)
	}
	relativePath = filepath.Clean(relativePath)
	if relativePath == "." {
		return "", root, nil
	}
	if relativePath == ".." || strings.HasPrefix(relativePath, ".."+string(filepath.Separator)) {
		return "", "", fmt.Errorf("brain workspace path escapes root")
	}

	return filepath.ToSlash(relativePath), absolutePath, nil
}

func workspaceFileLanguage(path string) string {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".md", ".markdown":
		return "markdown"
	default:
		return "text"
	}
}

func isTextWorkspaceContent(content []byte) bool {
	if len(content) == 0 {
		return true
	}
	if bytes.Contains(content[:min(len(content), 4096)], []byte{0}) {
		return false
	}
	return utf8.Valid(content)
}
