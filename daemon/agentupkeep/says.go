package agentupkeep

import (
	"context"
	"fmt"
	"os/exec"
	"regexp"
	"strings"
	"time"
)

const (
	stoppedTries = 3
	stoppedPause = time.Second
)

// versionOf reads the version a program runs as, by what it says.
func versionOf(says *regexp.Regexp) func(ctx context.Context, program string, env []string) (string, error) {
	return func(ctx context.Context, program string, env []string) (string, error) {
		return versionIn(ctx, says, program, env)
	}
}

func versionIn(ctx context.Context, says *regexp.Regexp, program string, env []string) (string, error) {
	for try := 1; ; try++ {
		version, err := askVersion(ctx, says, program, env)
		if err == nil || !stopping(endedBy(err)) || ctx.Err() != nil {
			return version, err
		}
		if try == stoppedTries {
			return "", fmt.Errorf("%w: %v", errAlwaysStopped, err)
		}
		if err := pause(ctx, stoppedPause); err != nil {
			return "", fmt.Errorf("%w: %w", errCheckLate, err)
		}
	}
}

func askVersion(ctx context.Context, says *regexp.Regexp, program string, env []string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, program, "--version")
	cmd.Dir, cmd.Env, cmd.WaitDelay = "/", env, 2*time.Second
	out, err := cmd.Output()
	if err != nil {
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		if noVerdict(err) {
			err = fmt.Errorf("%w: %w", errCheckLate, err)
		}
		return "", fmt.Errorf("it does not say its version: %w", err)
	}
	m := says.FindStringSubmatch(strings.TrimSpace(string(out)))
	if m == nil {
		return "", fmt.Errorf("it does not say its version: %.80q", out)
	}
	return m[1], nil
}
