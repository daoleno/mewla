package computers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Files cross by path: "mac:/Users/me/RESULT.md" names a file on the computer
// called mac, and Brain, its Workers and the app read it from here with no
// copy made by hand. The other computer reads it as its own user, the person
// whose computers both are, as ssh would.

// readChunk keeps one answer well under the channel's frame limit after
// base64.
const readChunk = 512 << 10

// FileInfo describes a path on another computer.
type FileInfo struct {
	Path string `json:"path"`
	Size int64  `json:"size"`
	Dir  bool   `json:"dir,omitempty"`
	// Regular is a plain file, the only kind read hands out: never a pipe,
	// a socket or a device, whose read could wait forever or never end.
	Regular bool      `json:"regular,omitempty"`
	Mode    string    `json:"mode,omitempty"`
	ModTime time.Time `json:"mod_time"`
	// Entries lists a directory's names (a trailing "/" marks a directory).
	Entries []string `json:"entries,omitempty"`
}

type readArgs struct {
	Path   string `json:"path"`
	Offset int64  `json:"offset,omitempty"`
	Limit  int    `json:"limit,omitempty"`
}

type readReply struct {
	Data []byte `json:"data,omitempty"`
	EOF  bool   `json:"eof,omitempty"`
	Size int64  `json:"size"`
}

// SplitComputerPath splits "<computer>:<path>" into its computer and path.
// The computer is the longest of known (names; ids are not listed) that the
// value starts with, then ":", then an absolute path, so a name may hold
// spaces, apostrophes, CJK, even ":" ("daoleno的MacBook Pro:/Users/me/x",
// "Paul's MacBook Pro:/Users/me/x") and the path may be a Windows drive
// ("win:C:\Users\me"). A value no known name opens is split at its first
// ":" instead, when that cannot be a plain path, a drive or a URL, and the
// name is left for the caller to resolve (a unique name prefix or an id).
func SplitComputerPath(value string, known []string) (computer, path string, ok bool) {
	value = strings.TrimSpace(value)
	for i := len(value) - 1; i > 1; i-- {
		if value[i] != ':' {
			continue
		}
		name, rest := value[:i], value[i+1:]
		if !AbsoluteRemotePath(rest) {
			continue
		}
		for _, candidate := range known {
			if len(candidate) > 1 && strings.EqualFold(name, candidate) {
				return name, rest, true
			}
		}
	}
	name, rest, found := strings.Cut(value, ":")
	if !found || len(name) < 2 || strings.HasPrefix(rest, "//") || strings.ContainsAny(name, "/\\") || !AbsoluteRemotePath(rest) {
		return "", "", false
	}
	return name, rest, true
}

// AbsoluteRemotePath is a path another computer reads as its own: rooted, in
// its home, or on a Windows drive.
func AbsoluteRemotePath(path string) bool {
	if strings.HasPrefix(path, "//") {
		return false
	}
	if strings.HasPrefix(path, "/") || strings.HasPrefix(path, "~") {
		return true
	}
	if len(path) > 2 && path[1] == ':' && path[2] != ':' {
		letter := path[0] | 0x20
		return letter >= 'a' && letter <= 'z' && (path[2] == '\\' || path[2] == '/')
	}
	return false
}

// SplitPath splits "<computer>:<path>" against the computers this one knows,
// the one parse every surface of this form shares (read, ls, the brief copy's
// reading back). A name no computer has is refused with the names there are.
func (m *Manager) SplitPath(value string) (computer, path string, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	views := m.peersLocked()
	known := make([]string, 0, len(views))
	seen := map[string]bool{}
	for _, view := range views {
		if view.Name != "" && !seen[view.Name] {
			seen[view.Name] = true
			known = append(known, view.Name)
		}
	}
	list := "no computer is paired yet; see mewla computers invite"
	if len(known) > 0 {
		list = "known computers: " + strings.Join(known, ", ")
	}
	computer, path, ok := SplitComputerPath(value, known)
	if !ok {
		return "", "", fmt.Errorf("name a file as <computer>:<path>, like mac:/Users/me/RESULT.md (%s)", list)
	}
	if _, _, err := m.resolveLocked(computer); err != nil {
		if strings.HasPrefix(err.Error(), "no computer named") {
			return "", "", fmt.Errorf("no computer named %q (%s)", computer, list)
		}
		return "", "", err
	}
	return computer, path, nil
}

func cleanLocalPath(path string) (string, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return "", errors.New("name a file")
	}
	if path == "~" || strings.HasPrefix(path, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		path = filepath.Join(home, strings.TrimPrefix(path, "~"))
	}
	if !filepath.IsAbs(path) {
		return "", fmt.Errorf("%s is not an absolute path", path)
	}
	return filepath.Clean(path), nil
}

func (m *Manager) serveStat(_ context.Context, _ Peer, raw json.RawMessage) (any, error) {
	var in readArgs
	if err := json.Unmarshal(raw, &in); err != nil {
		return nil, err
	}
	path, err := cleanLocalPath(in.Path)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(path)
	if err != nil {
		return nil, CodedError("not_found", "%v", err)
	}
	out := FileInfo{Path: path, Size: info.Size(), Dir: info.IsDir(), Regular: info.Mode().IsRegular(), Mode: info.Mode().String(), ModTime: info.ModTime().UTC()}
	if info.IsDir() {
		entries, err := os.ReadDir(path)
		if err != nil {
			return nil, err
		}
		for i, entry := range entries {
			if i == 2000 {
				break
			}
			name := entry.Name()
			if entry.IsDir() {
				name += "/"
			}
			out.Entries = append(out.Entries, name)
		}
	}
	return out, nil
}

func (m *Manager) serveRead(_ context.Context, _ Peer, raw json.RawMessage) (any, error) {
	var in readArgs
	if err := json.Unmarshal(raw, &in); err != nil {
		return nil, err
	}
	path, err := cleanLocalPath(in.Path)
	if err != nil {
		return nil, err
	}
	// Only a plain file is read: a pipe, a socket or a device could hold the
	// call (and the channel's end, and shutdown) forever. Checked before the
	// open, and again on what was opened, which never waits (openPlain).
	if info, err := os.Stat(path); err != nil {
		return nil, CodedError("not_found", "%v", err)
	} else if info.IsDir() {
		return nil, CodedError("is_dir", "%s is a folder", path)
	} else if !info.Mode().IsRegular() {
		return nil, CodedError("not_a_file", "%s is not a plain file (%s)", path, info.Mode().Type())
	}
	file, err := openPlain(path)
	if err != nil {
		return nil, CodedError("not_found", "%v", err)
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, CodedError("not_a_file", "%s is not a plain file", path)
	}
	limit := in.Limit
	if limit <= 0 || limit > readChunk {
		limit = readChunk
	}
	buf := make([]byte, limit)
	n, err := file.ReadAt(buf, in.Offset)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	return readReply{Data: buf[:n], EOF: in.Offset+int64(n) >= info.Size(), Size: info.Size()}, nil
}

// Stat describes a path on another computer.
func (m *Manager) Stat(ctx context.Context, computer, path string) (FileInfo, error) {
	var info FileInfo
	err := m.CallComputer(ctx, computer, methodStat, readArgs{Path: path}, &info)
	return info, err
}

// ReadPiece reads at most limit bytes (and no more than one answer carries) of
// a file on another computer from offset, and says how large the file is now.
func (m *Manager) ReadPiece(ctx context.Context, computer, path string, offset int64, limit int) ([]byte, int64, error) {
	key, _, err := m.PeerKey(computer)
	if err != nil {
		return nil, 0, err
	}
	reply, err := m.readPiece(ctx, key, readArgs{Path: path, Offset: offset, Limit: min(limit, readChunk)})
	return reply.Data, reply.Size, err
}

func (m *Manager) readPiece(ctx context.Context, key string, args readArgs) (readReply, error) {
	var reply readReply
	err := m.Call(ctx, key, methodRead, args, &reply)
	if IsOffline(err) && ctx.Err() == nil {
		// The link changed under it; reading the same part again is harmless.
		err = m.Call(ctx, key, methodRead, args, &reply)
	}
	return reply, err
}

// ReadFile copies a file on another computer to w, up to max bytes (0: no
// limit), and returns how many bytes it wrote and the file's size.
func (m *Manager) ReadFile(ctx context.Context, computer, path string, w io.Writer, max int64) (int64, int64, error) {
	key, _, err := m.PeerKey(computer)
	if err != nil {
		return 0, 0, err
	}
	var written, size int64
	for {
		limit := readChunk
		if max > 0 && max-written < int64(limit) {
			limit = int(max - written)
		}
		if limit <= 0 {
			return written, size, nil
		}
		chunk, err := m.readPiece(ctx, key, readArgs{Path: path, Offset: written, Limit: limit})
		if err != nil {
			return written, size, err
		}
		size = chunk.Size
		if _, err := w.Write(chunk.Data); err != nil {
			return written, size, err
		}
		written += int64(len(chunk.Data))
		if chunk.EOF || len(chunk.Data) == 0 {
			return written, size, nil
		}
	}
}

// maxControlRead bounds what one read hands back over the control socket.
const maxControlRead = 32 << 20

func (m *Manager) handleFile(ctx context.Context, req Request) (Result, error) {
	computer, path, err := m.SplitPath(req.Path)
	if err != nil {
		return Result{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	info, err := m.Stat(ctx, computer, path)
	if err != nil {
		return Result{}, err
	}
	if req.Action == "ls" || info.Dir {
		return Result{File: &info}, nil
	}
	var buf bytes.Buffer
	written, size, err := m.ReadFile(ctx, computer, path, &buf, maxControlRead)
	if err != nil {
		return Result{}, err
	}
	info.Size = size
	return Result{File: &info, Data: buf.Bytes(), Truncated: written < size}, nil
}
