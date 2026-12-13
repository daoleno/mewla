package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/daoleno/mewla/daemon/livetext"
	"github.com/daoleno/mewla/daemon/statedir"
)

// runBrainLiveText turns Brain Chat's live text on or off: the flag file the
// daemon reads (within a second, no restart).
func runBrainLiveText(args []string, stderr io.Writer) error {
	fs := flag.NewFlagSet("mewla brain live-text", flag.ContinueOnError)
	fs.SetOutput(stderr)
	stateDir := fs.String("state-dir", strings.TrimSpace(os.Getenv("MEWLA_STATE_DIR")), "state directory of the daemon")
	fs.Usage = func() {
		fmt.Fprintln(stderr, "Usage: mewla brain live-text [on | off | status] [flags]")
		fmt.Fprintln(stderr, "")
		fmt.Fprintln(stderr, "Chat shows a reply while it is written: Brain's (Claude, Codex or Pi) and a Codex or Pi Session's (on by default; off turns it off).")
		fmt.Fprintln(stderr, "")
		fs.PrintDefaults()
	}
	action := "status"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		action, args = args[0], args[1:]
	}
	if err := fs.Parse(args); err != nil {
		return err
	}
	root := strings.TrimSpace(*stateDir)
	if root == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return err
		}
		root = statedir.Default(home)
	}
	path := filepath.Join(root, livetext.FlagFile)
	switch action {
	case "on", "off":
		if err := os.MkdirAll(root, 0o700); err != nil {
			return err
		}
		if err := os.WriteFile(path, []byte(action+"\n"), 0o600); err != nil {
			return err
		}
	case "status":
	default:
		fs.Usage()
		return flag.ErrHelp
	}
	if livetext.FlagOn(root) {
		fmt.Println("on")
	} else {
		fmt.Println("off")
	}
	return nil
}
