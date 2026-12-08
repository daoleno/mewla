//go:build windows

package main

import (
	"errors"
	"flag"
	"io"
	"os"

	"github.com/daoleno/mewla/daemon/winvdd"
)

// runDisplayDriverCommand is the agents' display driver's installer, which the
// daemon runs elevated (winvdd.Elevate) when the person turns on Settings ›
// Agents › Virtual screen: `mewla display-driver install -package ZIP -user SID -log FILE`.
// It is not for people to run.
func runDisplayDriverCommand(args []string, stderr io.Writer) error {
	if len(args) == 0 || args[0] != "install" {
		return errors.New("usage: mewla display-driver install -package ZIP -user SID [-log FILE]")
	}
	fs := flag.NewFlagSet("display-driver install", flag.ContinueOnError)
	fs.SetOutput(stderr)
	pkg := fs.String("package", "", "the pinned driver package")
	user := fs.String("user", "", "the SID of the user who may set its modes")
	log := fs.String("log", "", "a file to write a failure to")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	err := winvdd.Install(*pkg, *user)
	if err != nil && *log != "" {
		_ = os.WriteFile(*log, []byte(err.Error()), 0o644)
	}
	return err
}
