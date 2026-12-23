//go:build !darwin || screenfake

package screen

import "github.com/daoleno/mewla/daemon/screencast"

// systemClipboard is nil where Screen shares no clipboard of the computer's
// own: a Linux agent screen has one of its own (package vdisplay), and on
// Windows a paste is typed.
func systemClipboard() screencast.Clipboard { return nil }
