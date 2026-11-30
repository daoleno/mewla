//go:build !darwin || screenfake

package screen

// RunPhoneLayoutIfAsked is the Mac's phone layout helper; nothing else has one.
func RunPhoneLayoutIfAsked() bool { return false }
