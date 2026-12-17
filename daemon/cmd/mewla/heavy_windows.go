//go:build windows

package main

import "errors"

type heavyLock struct{}

func openHeavyLock(string) (*heavyLock, error) {
	return nil, errors.New("mewla heavy is not available on Windows yet")
}

func (l *heavyLock) try() (bool, error) { return false, nil }
func (l *heavyLock) unlock()            {}
func (l *heavyLock) Close() error       { return nil }
func (l *heavyLock) write([]byte) error { return nil }
