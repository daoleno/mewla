package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/daoleno/mewla/daemon/computers"
)

// A Worker that runs on another computer names files there. The app opens
// them through this computer, which reads each one from that computer over
// the paired channel and serves it as it serves a local Session's file: the
// app talks to one computer only. A file up to maxSessionFileBinaryBytes is
// copied whole into a private cache; a larger one (a film) is never copied: its
// pieces are read as they are served, so a Range request reads its own range.

// remoteFileWait bounds one fetch of a file (or of one piece of a large one)
// from the other computer.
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
		return s.openRemoteStream(computer, cwd, info)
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

// openRemoteStream opens a file on computer without copying it.
func (s *Server) openRemoteStream(computer, cwd string, info computers.FileInfo) (*resolvedSessionFile, error) {
	pieces := &remotePieces{computers: s.computers, computer: computer, info: info}
	resolved, err := finishOpenSessionFile(remoteStream{io.NewSectionReader(pieces, 0, info.Size), pieces}, remoteFileInfo{info}, "", info.Path)
	if err != nil {
		return nil, err
	}
	adoptRemotePath(resolved, info.Path, cwd)
	return resolved, nil
}

// remotePieces reads a file of another computer a piece at a time, holding the
// last one. A file whose size changed since it was opened ends the read.
type remotePieces struct {
	computers *computers.Manager
	computer  string
	info      computers.FileInfo

	mu    sync.Mutex
	at    int64
	piece []byte
}

// A read this small asks for no more than itself: the type sniffed from a
// file's first bytes must not fetch a piece of the film.
const remoteSmallRead = 512

func (p *remotePieces) ReadAt(into []byte, offset int64) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	read := 0
	for read < len(into) {
		next := offset + int64(read)
		if next >= p.info.Size {
			return read, io.EOF
		}
		if next < p.at || next >= p.at+int64(len(p.piece)) {
			limit := 1 << 30 // as much as one answer carries
			if len(into)-read <= remoteSmallRead {
				limit = len(into) - read
			}
			ctx, cancel := context.WithTimeout(context.Background(), remoteFileWait)
			data, size, err := p.computers.ReadPiece(ctx, p.computer, p.info.Path, next, limit)
			cancel()
			if err != nil {
				return read, fmt.Errorf("read %s on %s: %w", p.info.Path, p.computers.NameOf(p.computer), err)
			}
			if size != p.info.Size || len(data) == 0 {
				return read, fmt.Errorf("%w while reading; refresh the preview", errSessionFileChanged)
			}
			p.at, p.piece = next, data
		}
		read += copy(into[read:], p.piece[next-p.at:])
	}
	return read, nil
}

// remoteStream is a large file of another computer as an opened file.
type remoteStream struct {
	*io.SectionReader
	pieces *remotePieces
}

func (r remoteStream) Close() error { return nil }
func (r remoteStream) Name() string { return r.pieces.info.Path }

// Stat asks the other computer again, so a text read sees a change.
func (r remoteStream) Stat() (os.FileInfo, error) {
	ctx, cancel := context.WithTimeout(context.Background(), remoteFileWait)
	defer cancel()
	info, err := r.pieces.computers.Stat(ctx, r.pieces.computer, r.pieces.info.Path)
	if err != nil {
		return nil, err
	}
	return remoteFileInfo{info}, nil
}

// remoteFileInfo is what the other computer said of its file.
type remoteFileInfo struct{ file computers.FileInfo }

func (i remoteFileInfo) Name() string       { return path.Base(i.file.Path) }
func (i remoteFileInfo) Size() int64        { return i.file.Size }
func (i remoteFileInfo) Mode() os.FileMode  { return 0 }
func (i remoteFileInfo) ModTime() time.Time { return i.file.ModTime }
func (i remoteFileInfo) IsDir() bool        { return i.file.Dir }
func (i remoteFileInfo) Sys() any           { return nil }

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
