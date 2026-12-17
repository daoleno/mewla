//go:build linux

package main

import (
	"bufio"
	"fmt"
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"github.com/daoleno/mewla/daemon/watcher"
)

// heavyLockHolder finds the process whose flock holds path, in /proc/locks,
// and when it started.
func heavyLockHolder(path string) (int, time.Time, bool) {
	info, err := os.Stat(path)
	if err != nil {
		return 0, time.Time{}, false
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, time.Time{}, false
	}
	want := fmt.Sprintf("%02x:%02x:%d", unix.Major(uint64(st.Dev)), unix.Minor(uint64(st.Dev)), st.Ino)
	file, err := os.Open("/proc/locks")
	if err != nil {
		return 0, time.Time{}, false
	}
	defer file.Close()
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		pid, ok := flockHolderOf(scanner.Text(), want)
		if ok {
			return pid, processStart(pid), true
		}
	}
	return 0, time.Time{}, false
}

// flockHolderOf reads one /proc/locks line ("1: FLOCK ADVISORY WRITE 123
// 08:02:4567 0 EOF"); a waiter's line ("1: -> FLOCK …") holds nothing.
func flockHolderOf(line, device string) (int, bool) {
	fields := strings.Fields(line)
	if len(fields) < 6 || fields[1] != "FLOCK" {
		return 0, false
	}
	if !strings.EqualFold(fields[5], device) {
		return 0, false
	}
	pid, err := strconv.Atoi(fields[4])
	return pid, err == nil && pid > 0
}

// processStart is when pid started: its start in clock ticks after boot.
func processStart(pid int) time.Time {
	raw, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return time.Time{}
	}
	text := string(raw)
	end := strings.LastIndexByte(text, ')')
	if end < 0 {
		return time.Time{}
	}
	fields := strings.Fields(text[end+1:])
	if len(fields) < 20 {
		return time.Time{}
	}
	ticks, err := strconv.ParseInt(fields[19], 10, 64)
	if err != nil {
		return time.Time{}
	}
	stat, err := os.ReadFile("/proc/stat")
	if err != nil {
		return time.Time{}
	}
	for _, line := range strings.Split(string(stat), "\n") {
		if rest, ok := strings.CutPrefix(line, "btime "); ok {
			boot, err := strconv.ParseInt(strings.TrimSpace(rest), 10, 64)
			if err != nil {
				return time.Time{}
			}
			return time.Unix(boot, 0).Add(time.Duration(ticks) * time.Second / 100)
		}
	}
	return time.Time{}
}

// readHeavyMachine reads memory and pressure straight from /proc: a heavy job
// must start while the daemon reloads, so it never asks the daemon.
func readHeavyMachine() heavyMachine {
	m := heavyMachine{}
	raw, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return m
	}
	var haveAvail bool
	for _, line := range strings.Split(string(raw), "\n") {
		name, rest, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		kb, err := strconv.ParseUint(strings.TrimSuffix(strings.TrimSpace(rest), " kB"), 10, 64)
		if err != nil {
			continue
		}
		switch name {
		case "MemTotal":
			m.TotalBytes = kb << 10
		case "MemAvailable":
			m.AvailBytes, haveAvail = kb<<10, true
		}
	}
	m.Known = haveAvail && m.TotalBytes > 0
	var psi watcher.PressureSnapshot
	var have int
	for name, into := range map[string]*watcher.PressureResource{"cpu": &psi.CPU, "memory": &psi.Memory, "io": &psi.IO} {
		if raw, err := os.ReadFile("/proc/pressure/" + name); err == nil {
			*into = watcher.ParsePSI(string(raw))
			have++
		}
	}
	if have > 0 {
		m.Busy, m.Load = heavyPressureReadings(psi)
	}
	return m
}

// heavyProcTable lists every process with its parent, resident memory and the
// CPU time it has used so far.
func heavyProcTable() []heavyProc {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil
	}
	page := uint64(os.Getpagesize())
	var rows []heavyProc
	for _, entry := range entries {
		pid, err := strconv.Atoi(entry.Name())
		if err != nil {
			continue
		}
		raw, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
		if err != nil {
			continue
		}
		text := string(raw)
		end := strings.LastIndexByte(text, ')')
		if end < 0 {
			continue
		}
		f := strings.Fields(text[end+1:])
		if len(f) < 22 {
			continue
		}
		ppid, _ := strconv.Atoi(f[1])
		utime, _ := strconv.ParseFloat(f[11], 64)
		stime, _ := strconv.ParseFloat(f[12], 64)
		pages, _ := strconv.ParseUint(f[21], 10, 64)
		rows = append(rows, heavyProc{PID: pid, PPID: ppid, RSS: pages * page, CPUSeconds: (utime + stime) / 100})
	}
	return rows
}
