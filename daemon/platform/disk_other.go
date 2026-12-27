//go:build !linux && !darwin && !windows

package platform

import "errors"

// DiskFree is not read on this system.
func DiskFree(string) (uint64, error) { return 0, errors.ErrUnsupported }
