package atomicfile

import (
	"crypto/sha256"
	"os"
	"sync"
)

// Memo writes files like Write but skips a write whose content is what Memo
// last wrote to that path and whose file is still there. A caller that saves a
// whole state file on every change thus costs the disk nothing when the state
// did not change. The zero value is ready to use; it is safe for concurrent use.
type Memo struct {
	mu   sync.Mutex
	last map[string][sha256.Size]byte
}

// Write atomically replaces path with data, unless this Memo already wrote
// exactly data there. It reports whether the file was written. The first
// write of each path in a process always writes: nothing is assumed about a
// file Memo did not write.
func (m *Memo) Write(path string, data []byte, perm os.FileMode) (bool, error) {
	sum := sha256.Sum256(data)
	m.mu.Lock()
	defer m.mu.Unlock()
	if last, ok := m.last[path]; ok && last == sum {
		// Still there, as a file of the size written: not removed or replaced.
		if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() && info.Size() == int64(len(data)) {
			return false, nil
		}
	}
	if err := Write(path, data, perm); err != nil {
		delete(m.last, path)
		return false, err
	}
	if m.last == nil {
		m.last = map[string][sha256.Size]byte{}
	}
	m.last[path] = sum
	return true, nil
}
