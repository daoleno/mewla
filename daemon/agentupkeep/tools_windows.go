package agentupkeep

import (
	"context"
	"errors"
	"os"
	"os/exec"

	"github.com/daoleno/mewla/daemon/agentcopy"
)

// Windows shows versions and updates nothing yet (Keeper.off).

func ownGroup(*exec.Cmd) {}

func writable(string) bool { return false }

func ownedByRoot(string) bool { return false }

func removeOpen(*os.File) {}

func takeInstallLock(context.Context, string) (*os.File, error) {
	return nil, errors.New("no install on Windows")
}

func execAtWork(agentcopy.Copy) bool { return false }
