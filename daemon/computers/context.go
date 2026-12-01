package computers

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// A Worker's brief folder (worker spawn -context) travels with it: before
// the Worker starts on another computer, its folder is copied there, under
// that computer's state ("computers/from/<this computer>/<token>/<name>"),
// and the brief names the copy. What the Worker writes there stays there and
// is read back by path ("mac:/…/RESULT.md").

const (
	methodContextPut = "context.put"
	maxContextBytes  = 32 << 20
	maxContextFiles  = 500
)

type contextPut struct {
	Token  string `json:"token"`
	Name   string `json:"name"`
	Path   string `json:"path"`
	Offset int64  `json:"offset,omitempty"`
	Data   []byte `json:"data,omitempty"`
	Mode   uint32 `json:"mode,omitempty"`
}

func newContextToken() string {
	raw := make([]byte, 8)
	_, _ = rand.Read(raw)
	return hex.EncodeToString(raw)
}

// safeName is one path element a peer may choose.
func safeName(name string) bool {
	return name != "" && name != "." && name != ".." && !strings.ContainsAny(name, "/\\\x00")
}

// contextRoot is where a peer's brief folders land on this computer: a folder
// named by the channel key, which the pairing pinned (never by what the peer
// says), made of hex and one dash only, so it cannot leave from/.
func (m *Manager) contextRoot(peer Peer) string {
	return filepath.Join(m.dir, "from", keyFolder(peer.Key))
}

// keyFolder is a channel key as one safe path element: "out-<hex16>" or
// "in-<hex16>".
func keyFolder(key string) string {
	side, id, _ := strings.Cut(key, ":")
	id = strings.TrimPrefix(id, "computer-")
	clean := make([]byte, 0, 16)
	for i := 0; i < len(id) && len(clean) < 16; i++ {
		if c := id[i]; (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') {
			clean = append(clean, c)
		}
	}
	if side != "out" {
		side = "in"
	}
	if len(clean) == 0 {
		clean = []byte("unknown")
	}
	return side + "-" + string(clean)
}

func (m *Manager) contextDir(peer Peer, token, name string) (string, error) {
	if !safeName(token) || !safeName(name) || len(token) != 16 {
		return "", CodedError("invalid_request", "bad brief folder")
	}
	return filepath.Join(m.contextRoot(peer), token, name), nil
}

// serveContextPut writes one piece of a brief folder, only inside the
// calling computer's own area here.
func (m *Manager) serveContextPut(_ context.Context, peer Peer, raw json.RawMessage) (any, error) {
	var in contextPut
	if err := json.Unmarshal(raw, &in); err != nil {
		return nil, err
	}
	dir, err := m.contextDir(peer, in.Token, in.Name)
	if err != nil {
		return nil, err
	}
	rel := filepath.Clean(filepath.FromSlash(in.Path))
	if rel == "." || filepath.IsAbs(rel) || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return nil, CodedError("invalid_request", "bad path in brief folder")
	}
	target := filepath.Join(dir, rel)
	// This computer's own limits, whatever the sender keeps to (review
	// fix 7): one brief folder holds at most maxContextFiles files and
	// maxContextBytes, and a computer keeps at most maxContextFolders here.
	if in.Offset < 0 || in.Offset+int64(len(in.Data)) > maxContextBytes {
		return nil, CodedError("too_large", "a brief folder file is kept to %d MB here", maxContextBytes>>20)
	}
	if err := m.contextRoom(peer, dir, target, in.Offset+int64(len(in.Data))); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
		return nil, err
	}
	mode := os.FileMode(in.Mode).Perm() & 0o755
	if mode == 0 {
		mode = 0o600
	}
	flags := os.O_WRONLY | os.O_CREATE
	if in.Offset == 0 {
		flags |= os.O_TRUNC
	}
	file, err := os.OpenFile(target, flags, mode|0o600)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	if _, err := file.WriteAt(in.Data, in.Offset); err != nil {
		return nil, err
	}
	return nil, nil
}

// ShipContext copies a brief folder (or the one file) to another computer
// and returns the token its spawn names.
func (m *Manager) ShipContext(ctx context.Context, computer, local string) (string, string, error) {
	local = filepath.Clean(local)
	info, err := os.Stat(local)
	if err != nil {
		return "", "", err
	}
	root, only := local, ""
	if !info.IsDir() {
		root, only = filepath.Dir(local), filepath.Base(local)
	}
	type item struct {
		rel  string
		path string
		mode fs.FileMode
	}
	var items []item
	var total int64
	err = filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			if path != root && (only != "" || strings.HasPrefix(entry.Name(), ".")) {
				return filepath.SkipDir
			}
			return nil
		}
		if only != "" && entry.Name() != only {
			return nil
		}
		if !entry.Type().IsRegular() {
			return nil
		}
		fi, err := entry.Info()
		if err != nil {
			return err
		}
		total += fi.Size()
		rel, _ := filepath.Rel(root, path)
		items = append(items, item{rel: filepath.ToSlash(rel), path: path, mode: fi.Mode()})
		if len(items) > maxContextFiles || total > maxContextBytes {
			return fmt.Errorf("the brief folder %s is larger than %d files or %d MB; name a smaller folder", root, maxContextFiles, maxContextBytes>>20)
		}
		return nil
	})
	if err != nil {
		return "", "", err
	}
	key, _, err := m.PeerKey(computer)
	if err != nil {
		return "", "", err
	}
	token, name := newContextToken(), filepath.Base(root)
	if !safeName(name) {
		name = "brief"
	}
	for _, it := range items {
		data, err := os.ReadFile(it.path)
		if err != nil {
			return "", "", err
		}
		for offset := 0; offset == 0 || offset < len(data); offset += readChunk {
			end := min(offset+readChunk, len(data))
			put := contextPut{Token: token, Name: name, Path: it.rel, Offset: int64(offset), Data: data[offset:end], Mode: uint32(it.mode.Perm())}
			if err := m.Call(ctx, key, methodContextPut, put, nil); err != nil {
				return "", "", err
			}
			if end == len(data) {
				break
			}
		}
	}
	return token, name, nil
}

// lentContextDir finds a brief folder a peer shipped for a spawn.
func (m *Manager) lentContextDir(peer Peer, token, name string) (string, error) {
	if token == "" {
		return "", nil
	}
	dir, err := m.contextDir(peer, token, name)
	if err != nil {
		return "", err
	}
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return "", errors.New("the brief folder did not arrive; start the Worker again")
	}
	return dir, nil
}

// maxContextFolders is how many brief folders one computer keeps here.
const maxContextFolders = 64

// contextKeep is how long a brief folder no Worker here uses is kept.
const contextKeep = 14 * 24 * time.Hour

// contextRoom refuses a write that would take dir past its limits.
func (m *Manager) contextRoom(peer Peer, dir, target string, end int64) error {
	if _, err := os.Stat(dir); errors.Is(err, os.ErrNotExist) {
		folders, _ := os.ReadDir(m.contextRoot(peer))
		if len(folders) >= maxContextFolders {
			return CodedError("too_large", "%s already keeps %d brief folders from %s; older ones go after %d days", m.name(), len(folders), peerNameOr(peer), int(contextKeep.Hours()/24))
		}
		return nil
	}
	var files int
	var total int64
	exists := false
	_ = filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return nil
		}
		files++
		if info, err := entry.Info(); err == nil {
			if path == target {
				exists = true
				if info.Size() > end {
					end = info.Size()
				}
				return nil
			}
			total += info.Size()
		}
		return nil
	})
	if !exists && files >= maxContextFiles {
		return CodedError("too_large", "a brief folder holds at most %d files here", maxContextFiles)
	}
	if total+end > maxContextBytes {
		return CodedError("too_large", "a brief folder holds at most %d MB here", maxContextBytes>>20)
	}
	return nil
}

// collectContext removes brief folders no lent Worker here uses that were
// last written over contextKeep ago (review fix 7).
func (m *Manager) collectContext(now time.Time) {
	m.mu.Lock()
	used := map[string]bool{}
	for _, record := range m.state.Lent {
		if record.ContextDir != "" {
			used[filepath.Dir(record.ContextDir)] = true
		}
	}
	m.mu.Unlock()
	from := filepath.Join(m.dir, "from")
	peers, _ := os.ReadDir(from)
	for _, peer := range peers {
		if !peer.IsDir() {
			continue
		}
		folders, _ := os.ReadDir(filepath.Join(from, peer.Name()))
		for _, folder := range folders {
			path := filepath.Join(from, peer.Name(), folder.Name())
			if used[path] || !folder.IsDir() {
				continue
			}
			newest := time.Time{}
			_ = filepath.WalkDir(path, func(_ string, entry fs.DirEntry, err error) error {
				if err == nil {
					if info, err := entry.Info(); err == nil && info.ModTime().After(newest) {
						newest = info.ModTime()
					}
				}
				return nil
			})
			if now.Sub(newest) > contextKeep {
				_ = os.RemoveAll(path)
			}
		}
	}
}
