//go:build linux || darwin

package main

import (
	"errors"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

type heavyLock struct{ file *os.File }

func openHeavyLock(path string) (*heavyLock, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	file, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o644)
	if err != nil {
		return nil, err
	}
	return &heavyLock{file: file}, nil
}

// try takes the lock if it is free; it never waits.
func (l *heavyLock) try() (bool, error) {
	err := unix.Flock(int(l.file.Fd()), unix.LOCK_EX|unix.LOCK_NB)
	if errors.Is(err, unix.EWOULDBLOCK) {
		return false, nil
	}
	return err == nil, err
}

func (l *heavyLock) unlock() { _ = unix.Flock(int(l.file.Fd()), unix.LOCK_UN) }

func (l *heavyLock) Close() error { return l.file.Close() }

// write replaces the lock file's content with raw.
func (l *heavyLock) write(raw []byte) error {
	if err := l.file.Truncate(0); err != nil {
		return err
	}
	_, err := l.file.WriteAt(raw, 0)
	return err
}
