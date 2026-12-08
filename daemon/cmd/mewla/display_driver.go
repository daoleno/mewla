package main

import (
	"flag"
	"fmt"
	"io"
)

const displayDriverUsage = `Usage: mewla display-driver install -package ZIP -user SID [-log FILE]

Installs the agents' display driver on Windows (the Virtual Display Driver
Mewla pins). Mewla runs it as administrator, with the person's consent, when
Settings › Agents › Virtual screen is turned on; it is not for people to run.
`

// runDisplayDriverCommand is the agents' display driver's installer (display_driver_windows.go): its usage here, on
// every computer, and its work only on Windows.
func runDisplayDriverCommand(args []string, stderr io.Writer) error {
	if len(args) == 0 || isHelpArg(args[0]) {
		fmt.Fprint(stderr, displayDriverUsage)
		return flag.ErrHelp
	}
	if args[0] != "install" {
		fmt.Fprint(stderr, displayDriverUsage)
		return fmt.Errorf("unknown display-driver command %q", args[0])
	}
	return installDisplayDriver(args[1:], stderr)
}
