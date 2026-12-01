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
