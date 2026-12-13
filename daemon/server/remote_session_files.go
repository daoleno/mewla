package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/daoleno/mewla/daemon/computers"
)

// A Worker that runs on another computer names files there. The app opens
// them through this computer, which reads each one from that computer over
// the paired channel into a private cache and serves it as it serves a local
// Session's file: the app talks to one computer only.

// remoteFileWait bounds one fetch of a file from the other computer.
const remoteFileWait = 2 * time.Minute

// remoteWorkerComputer names the computer a Worker of this computer runs on,
// or "" for a local one.
func (s *Server) remoteWorkerComputer(workerID string) string {
	if s == nil || s.computers == nil {
		return ""
	}
	// By the computer's pinned id: a second computer of the same name never
	// serves this Worker's files (review fix 4).
	if id := s.computers.WorkerComputerID(workerID); id != "" {
		return id
	}
	// Not proven yet (it has not connected since it paired): its calls
	// fail until it does, and it is never taken for a local Worker.
	return s.computers.WorkerComputer(workerID)
}

// remotePath resolves a reference against the Worker's folder there. The
// other computer's paths are its own (a Mac's /Users/…), so they are joined
// as slash paths, not as this computer's.
func remotePath(cwd, reference string) string {
	reference = strings.TrimSpace(reference)
	if strings.HasPrefix(reference, "/") || strings.HasPrefix(reference, "~") {
		return reference
	}
	return path.Join(cwd, reference)
}

// openRemoteSessionFile fetches a file of a Worker on computer and opens the
// copy, keeping the file's own path and folder for what the app shows.
func (s *Server) openRemoteSessionFile(computer, cwd, reference string) (*resolvedSessionFile, error) {
	target := remotePath(cwd, reference)
	ctx, cancel := context.WithTimeout(context.Background(), remoteFileWait)
	defer cancel()
	info, err := s.computers.Stat(ctx, computer, target)
	if err != nil {
		if strings.Contains(err.Error(), "no such file") {
			return nil, errSessionFileMissing
		}
		return nil, fmt.Errorf("read %s on %s: %w", target, s.computers.NameOf(computer), err)
	}
	if info.Dir || !info.Regular {
		return nil, fmt.Errorf("file reference is not a regular file")
	}
	if info.Size > maxSessionFileBinaryBytes {
		return nil, errSessionFileTooLarge
	}
	sum := sha256.Sum256([]byte(computer + "\x00" + info.Path))
	dir := filepath.Join(s.auth.StorageDir(), "computers", "files", hex.EncodeToString(sum[:8]))
	copyPath := filepath.Join(dir, path.Base(info.Path))
	if cached, err := os.Stat(copyPath); err != nil || cached.Size() != info.Size || !cached.ModTime().Equal(info.ModTime) {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, err
		}
		temp, err := os.CreateTemp(dir, ".fetch-*")
		if err != nil {
			return nil, err
		}
		_, _, readErr := s.computers.ReadFile(ctx, computer, info.Path, temp, maxSessionFileBinaryBytes)
		closeErr := temp.Close()
		if readErr != nil || closeErr != nil {
			os.Remove(temp.Name())
			return nil, fmt.Errorf("read %s on %s: %w", info.Path, s.computers.NameOf(computer), firstError(readErr, closeErr))
		}
		_ = os.Chtimes(temp.Name(), info.ModTime, info.ModTime)
		if err := os.Rename(temp.Name(), copyPath); err != nil {
			os.Remove(temp.Name())
			return nil, err
		}
	}
	resolved, err := openSessionFile(dir, path.Base(info.Path))
	if err != nil {
		return nil, err
	}
	adoptRemotePath(resolved, info.Path, cwd)
	return resolved, nil
}

// adoptRemotePath names a fetched copy by the file's own path on the other
// computer, and keys its generation by that path: a read checks the copy
// against the generation of the path it is named by, so a generation of the
// copy's own path made every text read say the file changed while reading.
func adoptRemotePath(resolved *resolvedSessionFile, remote, cwd string) {
	resolved.canonicalPath = remote
	if rel, ok := strings.CutPrefix(remote, strings.TrimSuffix(cwd, "/")+"/"); ok && cwd != "" {
		resolved.relativePath = rel
	} else {
		resolved.relativePath = remote
	}
	resolved.generation = sessionFileGeneration(remote, resolved.info)
}

// openComputerFile opens a file named by a paired computer's daemon id and an
// absolute path there, the form a "<computer>:<path>" link in a reply takes: no
// Session is behind it. The id names one computer (never a name, which two
// computers can share); the path is that computer's own.
func (s *Server) openComputerFile(raw clientMessage) (*resolvedSessionFile, error) {
	computer := strings.ToLower(strings.TrimSpace(raw.Computer))
	if strings.TrimSpace(raw.WorkerID) != "" {
		return nil, fmt.Errorf("name a Session or a computer, not both")
	}
	if len(computer) != 64 || strings.Trim(computer, "0123456789abcdef") != "" {
		return nil, fmt.Errorf("computer must be a paired computer's daemon id")
	}
	if s == nil || s.computers == nil {
		return nil, fmt.Errorf("no computers are paired")
	}
	target := strings.TrimSpace(raw.Path)
	if !computers.AbsoluteRemotePath(target) {
		return nil, fmt.Errorf("%s is not an absolute path", target)
	}
	return s.openRemoteSessionFile(computer, "", target)
}

// existingRemoteFiles answers which references name a file on the Worker's
// computer.
func (s *Server) existingRemoteFiles(computer, cwd string, references []string) []string {
	existing := []string{}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	for i, reference := range references {
		if i >= maxSessionFileExistsPaths {
			break
		}
		info, err := s.computers.Stat(ctx, computer, remotePath(cwd, reference))
		if err == nil && !info.Dir {
			existing = append(existing, reference)
		}
	}
	return existing
}

func firstError(errs ...error) error {
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}
