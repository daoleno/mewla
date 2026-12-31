//go:build darwin

package gc

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/daoleno/mewla/daemon/procspawn"
)

// ReadHolders asks lsof for every process's folder, program, libraries and
// open files. Without root it lists this user's processes; the state root is
// closed to other users.
//
// It is not ReadUsage: that one also starts the t/ sweep and the cache
// budget, which take things by rules that need Linux's record of reads.
func ReadHolders() (Usage, error) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cmd := procspawn.CommandContext(ctx, "gc lsof", procspawn.SystemTool("lsof"), "-nP", "-w", "-F", "pn")
	// Without a locale lsof prints a name that is not ASCII as escapes.
	cmd.Env = append(os.Environ(), "LC_ALL=en_US.UTF-8")
	out, err := cmd.Output()
	// It exits 1 when it could not look at something, too.
	var exit *exec.ExitError
	if err != nil && !(errors.As(err, &exit) && exit.ExitCode() == 1) {
		return Usage{}, fmt.Errorf("lsof: %w", err)
	}
	return parseHolders(out, os.Getpid())
}

// parseHolders reads lsof -F pn. The caller is always in a true list, so one
// without it is not believed.
func parseHolders(out []byte, self int) (Usage, error) {
	held := map[string]int{}
	pid, sawSelf := 0, false
	for _, line := range bytes.Split(out, []byte{'\n'}) {
		if len(line) < 2 {
			continue
		}
		switch line[0] {
		case 'p':
			pid, _ = strconv.Atoi(string(line[1:]))
			sawSelf = sawSelf || pid == self
		case 'n':
			if path := string(line[1:]); pid != self && strings.HasPrefix(path, "/") {
				held[filepath.Clean(path)] = pid
			}
		}
	}
	if !sawSelf {
		return Usage{}, errors.New("lsof did not list this process")
	}
	return newUsage(held), nil
}
