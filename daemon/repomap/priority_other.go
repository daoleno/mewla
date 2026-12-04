//go:build !unix

package repomap

// LowerPriority is a no-op where the process priority is not set this way.
func LowerPriority() {}
