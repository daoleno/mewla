package computers

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/daoleno/mewla/daemon/applog"
	"github.com/daoleno/mewla/daemon/classifier"
	"github.com/daoleno/mewla/daemon/platform"
	"github.com/daoleno/mewla/daemon/watcher"
)

// A Worker's brief folder (worker spawn -context) travels with it: before
// the Worker starts on another computer, its folder is copied there, under
// that computer's state ("computers/from/<this computer>/<token>/<name>"),
// and the brief names the copy. What the Worker writes there stays there and
// is read back by path ("mac:/…/RESULT.md"). Folders are kept contextKeep
// after their last write; sooner, the oldest no Session here uses make room
// for new ones (makeRoom).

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

// briefSessions is what the brief folders ask of this computer's Sessions
// (*watcher.Watcher).
type briefSessions interface {
	Workers() []*classifier.Worker
	ProbeSession(string) (watcher.SessionPresence, error)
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
	// maxContextBytes, and a new one is taken only onto a disk with
	// contextDiskFloor free.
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

// contextKeep is how long a brief folder no Session here uses is kept.
const contextKeep = 14 * 24 * time.Hour

// contextRecent is how long after its last write a brief folder is never
// removed to make room.
const contextRecent = 24 * time.Hour

var (
	// contextBudget is how much of one computer's brief folders that no
	// Session here uses is kept before the oldest make room.
	contextBudget int64 = 64 * maxContextBytes
	// contextDiskFloor is the free disk under which no new brief folder is
	// taken: what keeps another computer's briefs from filling this disk.
	contextDiskFloor uint64 = 1 << 30
	diskFree                = platform.DiskFree
)

// contextRoom refuses a write that would take dir past its limits, and makes
// room for a brief folder that is new here.
func (m *Manager) contextRoom(peer Peer, dir, target string, end int64) error {
	if _, err := os.Stat(dir); errors.Is(err, os.ErrNotExist) {
		m.contextMu.Lock()
		defer m.contextMu.Unlock()
		m.makeRoom(peer, time.Now())
		if m.diskShort() {
			return CodedError("disk_full", "%s has less than %d GB of disk free, so it takes no brief folder from %s; free space there, then start the Worker again", m.name(), contextDiskFloor>>30, peerNameOr(peer))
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

// diskShort reports whether the disk the brief folders are on has less than
// contextDiskFloor free. A disk that cannot be asked is not short.
func (m *Manager) diskShort() bool {
	free, err := diskFree(m.dir)
	return err == nil && free < contextDiskFloor
}

// keptFolder is one brief folder kept here (from/<computer>/<token>).
type keptFolder struct {
	path    string
	bytes   int64
	written time.Time // its newest file or folder
}

// keptFolders are the brief folders under root, one computer's.
func keptFolders(root string) []keptFolder {
	entries, _ := os.ReadDir(root)
	var folders []keptFolder
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		folder := keptFolder{path: filepath.Join(root, entry.Name())}
		_ = filepath.WalkDir(folder.path, func(_ string, entry fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			info, err := entry.Info()
			if err != nil {
				return nil
			}
			if info.ModTime().After(folder.written) {
				folder.written = info.ModTime()
			}
			if info.Mode().IsRegular() {
				folder.bytes += info.Size()
			}
			return nil
		})
		folders = append(folders, folder)
	}
	return folders
}

// usedContext is the brief folders a Session here may still read or write:
// the one each Session run for another computer was sent, the one sent to a
// Session that has since become this computer's own and is still here, and
// any a Session works in.
func (m *Manager) usedContext() map[string]bool {
	used := map[string]bool{}
	var cwds []string
	m.mu.Lock()
	for _, record := range m.state.Lent {
		if record.ContextDir != "" {
			used[filepath.Dir(record.ContextDir)] = true
		}
		cwds = append(cwds, record.Cwd)
	}
	left := maps.Clone(m.state.LeftBriefs)
	here := m.here
	m.mu.Unlock()
	// The watcher asks the Manager whose a Session is: never under m.mu.
	var gone []string
	for folder, session := range left {
		if here != nil {
			if presence, err := here.ProbeSession(session); err == nil && presence == watcher.SessionPresenceAbsent {
				gone = append(gone, folder)
				continue
			}
		}
		used[folder] = true
	}
	if here != nil {
		for _, worker := range here.Workers() {
			if worker.Computer == "" {
				cwds = append(cwds, worker.Cwd)
			}
		}
	}
	from := filepath.Join(m.dir, "from")
	for _, cwd := range cwds {
		if folder := briefFolderOf(from, cwd); folder != "" {
			used[folder] = true
		}
	}
	if len(gone) > 0 {
		m.mu.Lock()
		for _, folder := range gone {
			delete(m.state.LeftBriefs, folder)
		}
		m.saveLocked()
		m.mu.Unlock()
	}
	return used
}

// briefFolderOf is the brief folder path is in, "" when it is in none.
func briefFolderOf(from, path string) string {
	if path == "" {
		return ""
	}
	resolved := func(path string) string {
		if real, err := filepath.EvalSymlinks(path); err == nil {
			return real
		}
		return path
	}
	rel, err := filepath.Rel(resolved(from), resolved(path))
	parts := strings.Split(rel, string(filepath.Separator))
	if err != nil || len(parts) < 2 || parts[0] == ".." {
		return ""
	}
	return filepath.Join(from, parts[0], parts[1])
}

// makeRoom removes peer's oldest brief folders that no Session here uses,
// while what is kept of those leaves no room under contextBudget for one
// more brief, or the disk is short. One written in the last day stays.
func (m *Manager) makeRoom(peer Peer, now time.Time) {
	used := m.usedContext()
	var unused []keptFolder
	var total int64
	for _, folder := range keptFolders(m.contextRoot(peer)) {
		if !used[folder.path] {
			unused = append(unused, folder)
			total += folder.bytes
		}
	}
	slices.SortFunc(unused, func(a, b keptFolder) int { return a.written.Compare(b.written) })
	for _, folder := range unused {
		if now.Sub(folder.written) < contextRecent || (total+maxContextBytes <= contextBudget && !m.diskShort()) {
			return
		}
		if err := os.RemoveAll(folder.path); err != nil {
			logger.Warn("could not remove an old brief folder", applog.Computer(peer.Name), "folder", folder.path, applog.Err(err))
			continue
		}
		total -= folder.bytes
		logger.Info("removed an old brief folder to make room", applog.Computer(peer.Name), "folder", folder.path, "bytes", folder.bytes, "written", folder.written)
	}
}

// collectContext removes brief folders no Session here uses that were last
// written over contextKeep ago (review fix 7).
func (m *Manager) collectContext(now time.Time) {
	m.contextMu.Lock()
	defer m.contextMu.Unlock()
	used := m.usedContext()
	from := filepath.Join(m.dir, "from")
	peers, _ := os.ReadDir(from)
	for _, peer := range peers {
		if !peer.IsDir() {
			continue
		}
		for _, folder := range keptFolders(filepath.Join(from, peer.Name())) {
			if !used[folder.path] && now.Sub(folder.written) > contextKeep {
				_ = os.RemoveAll(folder.path)
			}
		}
	}
}
