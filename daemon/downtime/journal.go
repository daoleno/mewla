package downtime

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// journalWait bounds each journal read: a start never waits long for a why.
const journalWait = 5 * time.Second

// JournalCause asks systemd's journal why the daemon of previous ended: the
// kernel's out-of-memory kills around its last renewal, and the result its
// systemd unit ended with. It needs journalctl and read access to the
// kernel's messages (the person's own journal always has the unit result).
func JournalCause(previous Mark, outage Outage) Outage {
	since := previous.AliveAt.Add(-5 * time.Second)
	until := previous.AliveAt.Add(Interval + 30*time.Second)
	kernel := readJournal([]string{"-k"}, since, until)
	var unit []byte
	if previous.Unit != "" {
		unit = readJournal([]string{"--user", "USER_UNIT=" + previous.Unit}, since, until)
	}
	return explain(outage, previous.PID, kernel, unit)
}

func readJournal(args []string, since, until time.Time) []byte {
	ctx, cancel := context.WithTimeout(context.Background(), journalWait)
	defer cancel()
	base := []string{"-o", "json", "--no-pager", "-q",
		"--since", "@" + strconv.FormatInt(since.Unix(), 10), "--until", "@" + strconv.FormatInt(until.Unix(), 10)}
	out, err := exec.CommandContext(ctx, "journalctl", append(base, args...)...).Output()
	if err != nil && len(out) == 0 {
		return nil
	}
	return out
}

// explain reads journal JSON lines: the kernel's "oom-kill:" records
// (key=value: task, pid, task_memcg) and the unit's UNIT_RESULT.
func explain(outage Outage, pid int, kernel, unit []byte) Outage {
	selfKilled := false
	var inUnit []string
	for _, message := range journalMessages(kernel, "MESSAGE") {
		rest, ok := strings.CutPrefix(message, "oom-kill:")
		if !ok {
			continue
		}
		fields := map[string]string{}
		for _, pair := range strings.Split(rest, ",") {
			if key, value, ok := strings.Cut(pair, "="); ok {
				fields[key] = value
			}
		}
		victim, _ := strconv.Atoi(fields["pid"])
		if victim == 0 {
			continue
		}
		if victim == pid {
			selfKilled = true
		}
		name := fmt.Sprintf("%s (pid %d)", fields["task"], victim)
		outage.Killed = append(outage.Killed, name)
		if outage.Unit != "" && strings.HasSuffix(fields["task_memcg"], "/"+outage.Unit) {
			inUnit = append(inUnit, name)
		}
	}
	result := ""
	for _, value := range journalMessages(unit, "UNIT_RESULT") {
		result = value
	}
	killed := strings.Join(outage.Killed, ", ")
	switch {
	case selfKilled:
		outage.Cause = "out of memory: the kernel killed Mewla itself"
	case result == "oom-kill" && len(inUnit) > 0:
		outage.Cause = "out of memory: the kernel killed " + strings.Join(inUnit, ", ") + " in Mewla's systemd unit " + outage.Unit + ", and systemd stopped the whole unit"
	case result == "oom-kill":
		outage.Cause = "out of memory: the kernel killed a process in Mewla's systemd unit " + outage.Unit + ", and systemd stopped the whole unit"
	case result != "" && result != "success":
		outage.Cause = "its systemd unit " + outage.Unit + " ended with result " + result
	case killed != "":
		outage.Cause = "the computer ran out of memory then (the kernel killed " + killed + ")"
	}
	return outage
}

// journalMessages is the string value of field in each JSON line of out.
func journalMessages(out []byte, field string) []string {
	var values []string
	scanner := bufio.NewScanner(bytes.NewReader(out))
	scanner.Buffer(make([]byte, 64<<10), 1<<20)
	for scanner.Scan() {
		var record map[string]any
		if json.Unmarshal(scanner.Bytes(), &record) != nil {
			continue
		}
		if value, ok := record[field].(string); ok {
			values = append(values, value)
		}
	}
	return values
}
