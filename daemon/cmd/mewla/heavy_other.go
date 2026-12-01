//go:build !linux

package main

import "time"

// heavyLockHolder: only Linux lists who holds a lock (/proc/locks).
func heavyLockHolder(string) (int, time.Time, bool) { return 0, time.Time{}, false }
