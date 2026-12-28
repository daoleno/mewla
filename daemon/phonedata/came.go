package phonedata

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// Files that come here from the phone, one by one and in parts: each in its kind's private folder, whole or not at
// all, and deleted after a day unless somebody moved it.

const (
	cameMax = 200 << 20
	// cameKeep is how long a file that came here stays, when nobody moved it.
	cameKeep = 24 * time.Hour
)

// cameDirs are the folders of the kinds that bring files.
var cameDirs = map[string]string{KindPhotos: photosDir, KindFiles: filesDir, KindAudio: "phone-audio", KindCamera: "phone-camera", KindMicrophone: "phone-recordings"}

// filePart is a piece of one file. Size is the whole file's.
type filePart struct {
	Name  string `json:"name"`
	Type  string `json:"type"`
	Size  int64  `json:"size"`
	Bytes string `json:"bytes"`
}

var unsafeName = regexp.MustCompile(`[^\p{L}\p{N}._-]+`)

// safeName is what is harmless of a file's name on the phone.
func safeName(name string) string {
	name = strings.TrimLeft(unsafeName.ReplaceAllString(filepath.Base(name), "_"), "._-")
	if r := []rune(name); len(r) > 80 {
		name = string(r[len(r)-80:])
	}
	return name
}

// bring copies one file here in parts and puts it in place only when it is whole and still allowed. ask is the
// question for the part at an offset, name the file's name here, made of the phone's; tooBig is the other way for one that is too big.
func (m *Manager) bring(ctx context.Context, kind, folder string, ask func(offset int64) any, name func(string) string, tooBig string) (string, filePart, error) {
	m.mu.Lock()
	forgot := m.forgot
	m.mu.Unlock()
	dir := filepath.Join(m.opts.Dir, folder)
	var temp *os.File
	defer func() {
		if temp != nil {
			_ = temp.Close()
			_ = os.Remove(temp.Name())
		}
	}()
	var first filePart
	for offset := int64(0); ; {
		data, err := m.ask(ctx, kind, ask(offset))
		if err != nil {
			return "", first, err
		}
		var part filePart
		if json.Unmarshal(data, &part) != nil {
			return "", first, unreadable()
		}
		bytes, err := base64.StdEncoding.DecodeString(part.Bytes)
		if err != nil {
			return "", first, unreadable()
		}
		if offset == 0 {
			if first = part; first.Size > cameMax {
				return "", first, &Error{CodeFailed, fmt.Sprintf("The file is %d MB; up to %d MB can be copied this way. %s", part.Size>>20, cameMax>>20, tooBig)}
			}
			if err := os.MkdirAll(dir, 0o700); err != nil {
				return "", first, err
			}
			if temp, err = os.CreateTemp(dir, ".coming-*"); err != nil { // 0600
				return "", first, err
			}
		}
		offset += int64(len(bytes))
		if part.Size != first.Size || offset > first.Size || (len(bytes) == 0 && offset < first.Size) {
			return "", first, &Error{CodeFailed, "The file changed while it was copied; ask again."}
		}
		if _, err := temp.Write(bytes); err != nil {
			return "", first, err
		}
		if offset == first.Size {
			break
		}
	}
	if err := temp.Close(); err != nil {
		return "", first, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.forgot != forgot { // turned off or disconnected while it was on its way
		return "", first, refusal(Result{Code: CodeNotConnected})
	}
	path := filepath.Join(dir, name(first.Name))
	return path, first, os.Rename(temp.Name(), path)
}

// eachFile brings files one by one. One that cannot be read costs only itself and says why in its place; a phone that is
// gone or shut costs the rest too. When none came, that is the call's error.
func eachFile[T any](names []string, bring func(string) (T, error), failed func(string, error) T) ([]T, error) {
	var files []T
	var last error
	came := false
	for _, name := range names {
		file, err := bring(name)
		if err == nil {
			came = true
			files = append(files, file)
			continue
		}
		last = openMewla(err)
		var e *Error
		only := errors.As(err, &e) && e.Code == CodeFailed
		if !only && !came {
			return nil, last
		}
		files = append(files, failed(name, last))
		if !only {
			break
		}
	}
	if !came {
		return nil, last
	}
	return files, nil
}

// forgetCame deletes every file of a kind that came here and was not moved.
func (m *Manager) forgetCame(kind string) {
	_ = os.RemoveAll(filepath.Join(m.opts.Dir, cameDirs[kind]))
}

// pruneCame deletes the files that have been here longer than cameKeep.
func (m *Manager) pruneCame() {
	for _, folder := range cameDirs {
		dir := filepath.Join(m.opts.Dir, folder)
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if info, err := e.Info(); err == nil && info.ModTime().Before(m.opts.Now().Add(-cameKeep)) {
				_ = os.Remove(filepath.Join(dir, e.Name()))
			}
		}
		_ = os.Remove(dir) // only when it is empty
	}
}
