//go:build linux || darwin

package platform

import "golang.org/x/sys/unix"

// DiskFree is how many bytes this user can still write to the disk path is on.
func DiskFree(path string) (uint64, error) {
	var st unix.Statfs_t
	if err := unix.Statfs(path, &st); err != nil {
		return 0, err
	}
	return uint64(st.Bavail) * uint64(st.Bsize), nil
}
