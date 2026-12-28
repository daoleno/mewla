package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/daoleno/mewla/daemon/attachment"
	"github.com/daoleno/mewla/daemon/computers"
)

// Files attached to a message for a Worker elsewhere: the agent reads them by
// path where it runs, so they are copied into that computer's upload storage
// first. The copy is named by its content: a message sent again names the
// same path and is the same message.

const (
	lentFilePiece = 256 << 10
	// lentFileMax bounds one file: it crosses the computers' shared channel.
	lentFileMax = 200 << 20
	// lentFileWait bounds one piece on a slow link.
	lentFileWait = time.Minute
)

type lentFileArgs struct {
	Name string `json:"name"`
	Hash string `json:"hash"`
	Size int64  `json:"size"`
	// Offset and Data are one piece; without Data it asks what is there.
	Offset int64  `json:"offset,omitempty"`
	Data   []byte `json:"data,omitempty"`
}

type lentFileReply struct {
	// Path is where the whole file is; until then Have is how much arrived.
	Path string `json:"path,omitempty"`
	Have int64  `json:"have,omitempty"`
}

// lentFiles are the files on their way here for lent Sessions.
type lentFiles struct {
	mu sync.Mutex
	// shipped maps what this computer copied to a Worker's computer to its
	// own copy, so a picture sent from here is shown from here.
	shipped map[string]string
}

func (s *Server) serveLentAttach(ctx context.Context, call computers.LentCall) (any, error) {
	var in lentFileArgs
	if err := json.Unmarshal(call.Args, &in); err != nil {
		return nil, err
	}
	if raw, err := hex.DecodeString(in.Hash); err != nil || len(raw) != sha256.Size || in.Size < 0 || in.Offset < 0 {
		return nil, computers.CodedError("invalid_request", "bad attachment")
	}
	if in.Size > lentFileMax || in.Offset+int64(len(in.Data)) > in.Size {
		return nil, computers.CodedError("too_large", "a file for a Worker on another computer is kept to %d MB", lentFileMax>>20)
	}
	s.lentFiles.mu.Lock()
	defer s.lentFiles.mu.Unlock()
	base, name := "lent-"+in.Hash[:32], lentName(in.Name)
	stored := attachment.File{Name: name, Path: s.uploadStore.PathAs(base, name), Size: in.Size}
	if s.uploadStore.Exists(stored) {
		return lentFileReply{Path: stored.Path}, nil
	}
	partial := filepath.Join(s.auth.StorageDir(), "computers", "arriving", base)
	if err := os.MkdirAll(filepath.Dir(partial), 0o700); err != nil {
		return nil, err
	}
	removeOld(filepath.Dir(partial), 24*time.Hour)
	file, err := os.OpenFile(partial, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	have := info.Size()
	if have > in.Size {
		have = 0
	}
	if in.Offset == have {
		if _, err := file.WriteAt(in.Data, in.Offset); err != nil {
			return nil, err
		}
		have += int64(len(in.Data))
	}
	if err := file.Truncate(have); err != nil {
		return nil, err
	}
	if have < in.Size {
		return lentFileReply{Have: have}, nil
	}
	sum := sha256.New()
	if _, err := io.Copy(sum, io.NewSectionReader(file, 0, have)); err != nil {
		return nil, err
	}
	defer os.Remove(partial)
	if hex.EncodeToString(sum.Sum(nil)) != in.Hash {
		return nil, errors.New("the file arrived damaged; send it again")
	}
	saved, err := s.uploadStore.SaveAs(ctx, io.NewSectionReader(file, 0, have), attachment.File{Name: name, Size: have}, attachment.DefaultLimits(), base)
	if err != nil {
		return nil, err
	}
	return lentFileReply{Path: saved.Path}, nil
}

func removeOld(dir string, age time.Duration) {
	entries, _ := os.ReadDir(dir)
	for _, entry := range entries {
		if info, err := entry.Info(); err == nil && time.Since(info.ModTime()) > age {
			_ = os.Remove(filepath.Join(dir, entry.Name()))
		}
	}
}

// filesForWorker are a message's files as its Worker can read them: copied to
// the computer it runs on, when that is another one.
func (s *Server) filesForWorker(workerID string, files []attachment.File) ([]attachment.File, error) {
	if len(files) == 0 || s.computers == nil || !computers.IsRemoteWorkerID(workerID) {
		return files, nil
	}
	view, ok := s.computers.RemoteView(workerID)
	if !ok {
		return files, nil
	}
	if !view.Shares {
		return nil, errors.New("The computer this runs on has an older Mewla that takes no files. Update it there, or send text.")
	}
	out := make([]attachment.File, len(files))
	for i, file := range files {
		path, err := s.shipFile(workerID, file)
		if err != nil {
			return nil, fmt.Errorf("%s was not sent: %s", file.Name, computers.OfflineReason(err))
		}
		out[i] = file
		out[i].Path = path
		s.lentFiles.mu.Lock()
		if s.lentFiles.shipped == nil {
			s.lentFiles.shipped = map[string]string{}
		}
		s.lentFiles.shipped[workerID+"\x00"+path] = file.Path
		s.lentFiles.mu.Unlock()
	}
	return out, nil
}

func (s *Server) shipFile(workerID string, file attachment.File) (string, error) {
	local, err := os.Open(file.Path)
	if err != nil {
		return "", err
	}
	defer local.Close()
	info, err := local.Stat()
	if err != nil {
		return "", err
	}
	if info.Size() > lentFileMax {
		return "", computers.CodedError("too_large", "it is larger than %d MB, the most that is sent to another computer", lentFileMax>>20)
	}
	sum := sha256.New()
	if _, err := io.Copy(sum, local); err != nil {
		return "", err
	}
	args := lentFileArgs{Name: file.Name, Hash: hex.EncodeToString(sum.Sum(nil)), Size: info.Size()}
	piece := make([]byte, lentFilePiece)
	for failures := 0; ; {
		var reply lentFileReply
		ctx, cancel := context.WithTimeout(context.Background(), lentFileWait)
		err := s.computers.CallLent(ctx, workerID, computers.MethodAttach, args, &reply)
		cancel()
		if err != nil {
			// A piece may be sent again: it is written at its place.
			if failures++; !computers.IsOffline(err) || failures > 3 {
				return "", err
			}
			args.Offset, args.Data = 0, nil
			continue
		}
		if reply.Path != "" {
			return reply.Path, nil
		}
		n, err := local.ReadAt(piece, reply.Have)
		if err != nil && err != io.EOF || n == 0 {
			return "", fmt.Errorf("the file changed while it was sent: %w", err)
		}
		args.Offset, args.Data = reply.Have, piece[:n]
	}
}

// workerPicture is the local file behind a path a Worker elsewhere names:
// this computer's own copy of one sent from here, else one fetched now.
// closeFile ends the reading.
func (s *Server) workerPicture(workerID, reference string) (path string, closeFile func(), err error) {
	s.lentFiles.mu.Lock()
	own := s.lentFiles.shipped[workerID+"\x00"+strings.TrimSpace(reference)]
	s.lentFiles.mu.Unlock()
	if own != "" {
		if _, err := os.Stat(own); err == nil {
			return own, func() {}, nil
		}
	}
	cwd := ""
	if worker := s.lookupWorker(workerID); worker != nil {
		cwd = worker.Cwd
	}
	resolved, err := s.openRemoteSessionFile(s.remoteWorkerComputer(workerID), cwd, reference)
	if err != nil {
		return "", nil, err
	}
	if _, copied := resolved.file.(*os.File); !copied {
		// Too large to copy: no file of this computer to name.
		return "", nil, errSessionFileTooLarge
	}
	return resolved.file.Name(), func() { resolved.file.Close() }, nil
}
