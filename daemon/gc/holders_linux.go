//go:build linux

package gc

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// ReadHolders is ReadUsage and the files processes only map: a library loaded
// from a folder is open to no one's fd. Like every reader without root it
// cannot see into another user's processes or a protected one, and the state
// root is closed to other users.
func ReadHolders() (Usage, error) {
	usage, ok := ReadUsage()
	if !ok {
		return Usage{}, errors.New("cannot read /proc")
	}
	held := usage.owner
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return Usage{}, err
	}
	self := os.Getpid()
	for _, entry := range entries {
		pid, err := strconv.Atoi(entry.Name())
		if err != nil || pid <= 1 || pid == self {
			continue
		}
		raw, err := os.ReadFile(filepath.Join("/proc", entry.Name(), "maps"))
		if err != nil {
			continue
		}
		for _, line := range strings.Split(string(raw), "\n") {
			if i := strings.IndexByte(line, '/'); i >= 0 {
				held[filepath.Clean(strings.TrimSuffix(line[i:], " (deleted)"))] = pid
			}
		}
	}
	return newUsage(held), nil
}
