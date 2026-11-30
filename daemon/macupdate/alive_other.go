//go:build !unix

package macupdate

func alive(int) bool { return false }
