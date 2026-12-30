package server

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf16"

	"github.com/daoleno/mewla/daemon/atomicfile"
)

// What a page keeps in localStorage. The page's origin stays opaque (the browser keeps nothing for it), so the
// daemon keeps it instead: one store per paired device and file, written into the page's storage script when the
// page is served (session_page_storage.js) and changed by the page's own POSTs below its grant. Which store a page
// reaches is decided here, from its signed grant, never from anything the page sends: the file that was opened, by
// its path on its computer. The HTML files it links to under the same grant share that store, as the pages of one
// site do; a file opened by itself has its own.
const (
	// Posted to below a page's grant. A dot name is never a file of the page (sessionPageRelativePath).
	sessionPageStorePath = ".mewla-store"
	// A browser's own bound on one origin's localStorage: keys and values in UTF-16 units.
	maxSessionPageStoreUnits = 5 << 20
	// The bounds of one write as sent, and of one store as kept: a full store of three-byte characters. A write is
	// read and decoded one at a time, so what a page posts costs the daemon that much at most.
	maxSessionPageStoreBody      = 16 << 20
	maxSessionPageStoreFileBytes = 16 << 20
	sessionPageStoreReadWithin   = 30 * time.Second
	// All stores together, and how long one is kept after its page was last opened or wrote to it.
	maxSessionPageStoresBytes = 200 << 20
	sessionPageStoreAge       = 180 * 24 * time.Hour
	// A page left open writes on after its grant lapsed (30 minutes); it may for this long, to its own store only.
	sessionPageStoreWriteGrace = 7 * 24 * time.Hour
	sessionPageStorePruneEvery = time.Hour
)

var errSessionPageStoreFull = errors.New("the page's storage is full")

// sessionPageStores is the stores on disk, one JSON file each under the state directory.
type sessionPageStores struct {
	// Held while a write is read, decoded and applied; a page being served never waits for a body on its way.
	writing sync.Mutex
	mu      sync.Mutex
	// The newest write applied per store and writer (one load of a page): each write carries everything not yet
	// acknowledged, so one that arrives after a newer one is dropped.
	applied map[string]uint64
	pruned  time.Time
}

type sessionPageStoreFile struct {
	Items map[string]string `json:"items"`
}

// sessionPageStoreWrite is what a page posts: every change since its last acknowledged one. A nil value removes.
type sessionPageStoreWrite struct {
	Writer  string       `json:"writer"`
	N       uint64       `json:"n"`
	Clear   bool         `json:"clear"`
	Changes [][2]*string `json:"changes"`
}

// sessionPageStoreIdentity names a file for its store: its canonical path, with the computer it is on when that is
// another one (never the local copy it is served from, which is a new path each time).
func sessionPageStoreIdentity(computer, path string) string {
	sum := sha256.Sum256([]byte(computer + "\x00" + path))
	return hex.EncodeToString(sum[:])
}

func (s *Server) sessionPageStoreDir() string {
	return filepath.Join(s.auth.StorageDir(), "page-store")
}

func (s *Server) sessionPageStoreFilePath(grant sessionPageGrant) string {
	sum := sha256.Sum256([]byte(grant.DeviceID + "\x00" + grant.Store))
	return filepath.Join(s.sessionPageStoreDir(), hex.EncodeToString(sum[:])+".json")
}

func readSessionPageStore(path string) (map[string]string, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return map[string]string{}, nil
	}
	if err != nil {
		return nil, err
	}
	var file sessionPageStoreFile
	if err := json.Unmarshal(data, &file); err != nil || file.Items == nil {
		// A file that does not read holds nothing a page could use.
		return map[string]string{}, nil
	}
	return file.Items, nil
}

// sessionPageKept is the grant's store as the storage script takes it: a JavaScript literal, ASCII (a page may
// declare any charset) and with no "<" that could end the script. "null": the page keeps nothing past its load.
func (s *Server) sessionPageKept(grant sessionPageGrant) string {
	if grant.Store == "" {
		return "null"
	}
	path := s.sessionPageStoreFilePath(grant)
	s.pageStores.mu.Lock()
	items, err := readSessionPageStore(path)
	if err == nil && len(items) > 0 {
		now := time.Now()
		_ = os.Chtimes(path, now, now)
	}
	s.pageStores.mu.Unlock()
	if err != nil {
		return "null"
	}
	keys := make([]string, 0, len(items))
	for key := range items {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	// Pairs, not an object: a key may be "__proto__". json.Marshal escapes <, > and &.
	pairs := make([][2]string, 0, len(keys))
	for _, key := range keys {
		pairs = append(pairs, [2]string{key, items[key]})
	}
	data, err := json.Marshal(pairs)
	if err != nil {
		return "null"
	}
	return `{"items":` + asciiJSON(data) + "}"
}

// asciiJSON writes every character past ASCII as \u escapes; in JSON they are only ever inside strings.
func asciiJSON(data []byte) string {
	var out strings.Builder
	out.Grow(len(data))
	for _, r := range string(data) {
		switch {
		case r < 0x7f:
			out.WriteRune(r)
		case r > 0xffff:
			high, low := utf16.EncodeRune(r)
			fmt.Fprintf(&out, `\u%04x\u%04x`, high, low)
		default:
			fmt.Fprintf(&out, `\u%04x`, r)
		}
	}
	return out.String()
}

// handleSessionPageStore applies a page's write to the store of its grant.
func (s *Server) handleSessionPageStore(w http.ResponseWriter, r *http.Request, token string) {
	grant, err := s.sessionPageGrantWithin(token, sessionPageStoreWriteGrace)
	if err != nil || grant.Store == "" {
		http.Error(w, "This page link expired. Open the file again in Mewla.", http.StatusUnauthorized)
		return
	}
	// A sender that trickles its body does not hold the others back for long.
	_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(sessionPageStoreReadWithin))
	s.pageStores.writing.Lock()
	defer s.pageStores.writing.Unlock()
	var write sessionPageStoreWrite
	err = json.NewDecoder(http.MaxBytesReader(w, r.Body, maxSessionPageStoreBody)).Decode(&write)
	if tooLarge := new(http.MaxBytesError); errors.As(err, &tooLarge) {
		http.Error(w, errSessionPageStoreFull.Error(), http.StatusRequestEntityTooLarge)
		return
	}
	if err != nil || write.Writer == "" || len(write.Writer) > 64 {
		http.Error(w, "invalid page storage write", http.StatusBadRequest)
		return
	}
	switch err := s.applySessionPageStore(grant, write); {
	case errors.Is(err, errSessionPageStoreFull):
		http.Error(w, err.Error(), http.StatusRequestEntityTooLarge)
	case err != nil:
		http.Error(w, "the computer could not keep this", http.StatusInternalServerError)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

func (s *Server) applySessionPageStore(grant sessionPageGrant, write sessionPageStoreWrite) error {
	path := s.sessionPageStoreFilePath(grant)
	stores := &s.pageStores
	stores.mu.Lock()
	defer stores.mu.Unlock()
	writer := path + "\x00" + write.Writer
	if write.N <= stores.applied[writer] {
		return nil
	}
	items, err := readSessionPageStore(path)
	if err != nil {
		return err
	}
	if write.Clear {
		items = map[string]string{}
	}
	for _, change := range write.Changes {
		if change[0] == nil {
			return errors.New("a change without a key")
		}
		if change[1] == nil {
			delete(items, *change[0])
		} else {
			items[*change[0]] = *change[1]
		}
	}
	units := 0
	for key, value := range items {
		units += utf16Units(key) + utf16Units(value)
	}
	if units > maxSessionPageStoreUnits {
		return errSessionPageStoreFull
	}
	if len(items) == 0 {
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	} else {
		// "<" stays one byte on disk: this file is never put into a page as it is.
		var encoded bytes.Buffer
		encoder := json.NewEncoder(&encoded)
		encoder.SetEscapeHTML(false)
		if err := encoder.Encode(sessionPageStoreFile{Items: items}); err != nil {
			return err
		}
		data := encoded.Bytes()
		if len(data) > maxSessionPageStoreFileBytes {
			return errSessionPageStoreFull
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return err
		}
		if err := atomicfile.Write(path, data, 0o600); err != nil {
			return err
		}
	}
	// Forgetting it only lets a very late, older write of the same load through.
	if len(stores.applied) >= 1024 || stores.applied == nil {
		stores.applied = map[string]uint64{}
	}
	stores.applied[writer] = write.N
	if now := time.Now(); now.Sub(stores.pruned) >= sessionPageStorePruneEvery {
		stores.pruned = now
		pruneSessionPageStores(filepath.Dir(path), now, maxSessionPageStoresBytes)
	}
	return nil
}

func utf16Units(value string) int {
	units := 0
	for _, r := range value {
		units += utf16.RuneLen(r)
	}
	return units
}

// pruneSessionPageStores removes the stores unused past their age, then the longest unused until the rest fit.
func pruneSessionPageStores(dir string, now time.Time, total int64) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	var kept []fs.FileInfo
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		if now.Sub(info.ModTime()) > sessionPageStoreAge {
			_ = os.Remove(filepath.Join(dir, info.Name()))
			continue
		}
		kept = append(kept, info)
	}
	sort.Slice(kept, func(i, j int) bool { return kept[i].ModTime().After(kept[j].ModTime()) })
	var size int64
	for _, info := range kept {
		if size += info.Size(); size > total {
			_ = os.Remove(filepath.Join(dir, info.Name()))
		}
	}
}
