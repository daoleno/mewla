//go:build !linux && !darwin

package watcher

// KeepSharedServicesApart: no units to keep a service apart from here.
func KeepSharedServicesApart() {}
