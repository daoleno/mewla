//go:build linux

package userunit

import (
	"os"
	"os/exec"
	"strconv"
	"testing"
)

func TestParentPID(t *testing.T) {
	if got := parentPID(os.Getpid()); got != os.Getppid() {
		t.Fatalf("parentPID(self) = %d, want %d", got, os.Getppid())
	}
}

// A child is raised to the target; one already above it is left alone.
func TestRaiseOOMScores(t *testing.T) {
	own, err := readOOMScore("self")
	if err != nil {
		t.Skip(err)
	}
	if own+childOOMScoreRaise > 1000 {
		t.Skipf("own oom_score_adj %d leaves no room", own)
	}
	child := exec.Command("sleep", "30")
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = child.Process.Kill(); _ = child.Wait() }()
	target := own + childOOMScoreRaise
	if raised := raiseOOMScores([]int{child.Process.Pid}, target); raised != 1 {
		t.Fatalf("raised %d, want 1", raised)
	}
	if got, _ := readOOMScore(strconv.Itoa(child.Process.Pid)); got != target {
		t.Fatalf("child oom_score_adj = %d, want %d", got, target)
	}
	if raised := raiseOOMScores([]int{child.Process.Pid}, own); raised != 0 {
		t.Fatalf("lowered or rewrote a higher score: %d", raised)
	}
}
