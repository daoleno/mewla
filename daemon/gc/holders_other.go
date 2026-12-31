//go:build !linux && !darwin

package gc

import "errors"

// ReadHolders: only Linux and macOS can tell which paths processes hold.
func ReadHolders() (Usage, error) {
	return Usage{}, errors.New("not available on this platform")
}
