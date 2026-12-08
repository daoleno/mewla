//go:build !windows

package main

import (
	"errors"
	"io"
)

func installDisplayDriver([]string, io.Writer) error {
	return errors.New("the agents' display driver is Windows's")
}
