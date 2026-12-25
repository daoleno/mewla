package platform

import "golang.org/x/sys/windows"

// DiskFree is how many bytes this user can still write to the disk path is on.
func DiskFree(path string) (uint64, error) {
	dir, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, err
	}
	var free uint64
	if err := windows.GetDiskFreeSpaceEx(dir, &free, nil, nil); err != nil {
		return 0, err
	}
	return free, nil
}
