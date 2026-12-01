//go:build linux

package userunit

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// childOOMScoreRaise is how far above this process's own oom_score_adj the
// processes it started are put: 200 is a fifth of memory added to each
// one's score, so the kernel picks any of them before the daemon unless the
// daemon outgrows them by that much.
const childOOMScoreRaise = 200

// LowerOwnOOMScore puts this process's oom_score_adj as low as an
// unprivileged process may: down to the floor its privileged ancestor set
// (0 for a login session, 100 under most user managers), never below. It
// returns the value it now has.
func LowerOwnOOMScore() (int, error) {
	current, err := readOOMScore("self")
	if err != nil {
		return 0, err
	}
	for _, value := range []int{0, 100} {
		if value >= current {
			break
		}
		if err := writeOOMScore("self", value); err == nil {
			return value, nil
		} else if !errors.Is(err, os.ErrPermission) {
			return current, err
		}
	}
	return current, nil
}

// RaiseChildrenOOMScore puts every process in this process's own cgroup,
// except itself, its ancestors (a dev runner whose death would take it down)
// and those running its own executable (the session host), at least
// childOOMScoreRaise above this process's oom_score_adj. It
// returns how many it raised. A process that exits meanwhile is skipped.
func RaiseChildrenOOMScore() (int, error) {
	own, err := readOOMScore("self")
	if err != nil {
		return 0, err
	}
	target := min(own+childOOMScoreRaise, 1000)
	raw, err := os.ReadFile("/proc/self/cgroup")
	if err != nil {
		return 0, err
	}
	path := ""
	for _, line := range strings.Split(string(raw), "\n") {
		if rest, ok := strings.CutPrefix(strings.TrimSpace(line), "0::"); ok {
			path = rest
		}
	}
	if path == "" {
		return 0, nil
	}
	procs, err := os.ReadFile(filepath.Join("/sys/fs/cgroup", path, "cgroup.procs"))
	if err != nil {
		return 0, err
	}
	keep := map[int]bool{os.Getpid(): true}
	for pid := os.Getppid(); pid > 1 && !keep[pid]; pid = parentPID(pid) {
		keep[pid] = true
	}
	// The daemon's own program in another role (the session host, whose end
	// would end every Session; its helpers) stays as safe as the daemon.
	self, _ := os.Readlink("/proc/self/exe")
	var pids []int
	for _, field := range strings.Fields(string(procs)) {
		pid, err := strconv.Atoi(field)
		if err != nil || keep[pid] {
			continue
		}
		if exe, err := os.Readlink("/proc/" + field + "/exe"); err == nil && self != "" && exe == self {
			continue
		}
		pids = append(pids, pid)
	}
	return raiseOOMScores(pids, target), nil
}

// raiseOOMScores puts each of pids at target at least; it returns how many
// it raised.
func raiseOOMScores(pids []int, target int) int {
	raised := 0
	for _, pid := range pids {
		name := strconv.Itoa(pid)
		score, err := readOOMScore(name)
		if err != nil || score >= target {
			continue
		}
		if writeOOMScore(name, target) == nil {
			raised++
		}
	}
	return raised
}

func parentPID(pid int) int {
	raw, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return 0
	}
	// The command name is in parentheses and may hold spaces: the fields
	// after its closing parenthesis are state, then ppid.
	text := string(raw)
	fields := strings.Fields(text[strings.LastIndexByte(text, ')')+1:])
	if len(fields) < 2 {
		return 0
	}
	ppid, _ := strconv.Atoi(fields[1])
	return ppid
}

func readOOMScore(pid string) (int, error) {
	raw, err := os.ReadFile("/proc/" + pid + "/oom_score_adj")
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(strings.TrimSpace(string(raw)))
}

func writeOOMScore(pid string, value int) error {
	return os.WriteFile("/proc/"+pid+"/oom_score_adj", []byte(strconv.Itoa(value)), 0)
}
