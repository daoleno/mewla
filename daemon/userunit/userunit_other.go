//go:build !linux

package userunit

import "time"

// Available: no user manager outside Linux.
func Available() bool { return false }

// NestingSliceOf: no Session slices outside Linux.
func NestingSliceOf(func(string) bool) string { return "" }

// PlaceInScope: no user manager outside Linux.
func PlaceInScope(int, string, string) (string, error) { return "", ErrUnsupported }

// KeepThroughOOM: no user manager outside Linux.
func KeepThroughOOM(string, string) (OOMPlacement, error) { return OOMPlacement{}, nil }

// LowerOwnOOMScore: no OOM score outside Linux.
func LowerOwnOOMScore() (int, error) { return 0, nil }

// RaiseChildrenOOMScore: no OOM score outside Linux.
func RaiseChildrenOOMScore() (int, error) { return 0, nil }

// StopSession: no user manager outside Linux.
func StopSession(string, time.Duration) ([]string, error) { return nil, ErrUnsupported }

// PlaceApart: no user manager outside Linux.
func PlaceApart([]int, string, string) (string, error) { return "", ErrUnsupported }

// InMewlaUnit: no units outside Linux.
func InMewlaUnit(int) bool { return false }
