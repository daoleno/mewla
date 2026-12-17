//go:build darwin

package main

import (
	"encoding/binary"
	"fmt"
	"os/exec"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

// readHeavyMachine is the macOS equivalent of the Linux reading: the kernel's
// own free-memory percentage of RAM stands for available memory, its memory
// pressure level (normal, warn, critical) for PSI, and load per core for CPU.
func readHeavyMachine() heavyMachine {
	m := heavyMachine{}
	total, err := unix.SysctlUint64("hw.memsize")
	if err != nil {
		return m
	}
	m.TotalBytes = total
	if free, err := unix.SysctlUint32("kern.memorystatus_level"); err == nil && free <= 100 {
		m.AvailBytes = total / 100 * uint64(free)
		m.Known = true
	}
	var parts []string
	if level, err := unix.SysctlUint32("kern.memorystatus_vm_pressure_level"); err == nil {
		name := map[uint32]string{1: "normal", 2: "warn", 4: "critical"}[level]
		if name != "" {
			parts = append(parts, "memory pressure "+name)
			if name != "normal" {
				m.Busy = append(m.Busy, "memory pressure "+name)
			}
		}
	}
	if raw, err := unix.SysctlRaw("vm.loadavg"); err == nil && len(raw) >= 24 {
		// struct loadavg: fixpt_t ldavg[3] (uint32 each), then a long fscale at offset 16.
		if scale := binary.LittleEndian.Uint64(raw[16:]); scale > 0 {
			load1 := float64(binary.LittleEndian.Uint32(raw)) / float64(scale)
			if cores, err := unix.SysctlUint32("hw.logicalcpu"); err == nil && cores > 0 {
				perCore := load1 / float64(cores)
				parts = append(parts, fmt.Sprintf("load %.2f per core", perCore))
				if perCore > heavyMaxLoadPerCore {
					m.Busy = append(m.Busy, fmt.Sprintf("CPU load %.2f per core (over %.1f)", perCore, heavyMaxLoadPerCore))
				}
			}
		}
	}
	m.Load = strings.Join(parts, ", ")
	return m
}

// heavyProcTable is `ps` on macOS: pid, parent, resident KiB and cumulative CPU time.
func heavyProcTable() []heavyProc {
	out, err := exec.Command("ps", "-axo", "pid=,ppid=,rss=,time=").Output()
	if err != nil {
		return nil
	}
	var rows []heavyProc
	for _, line := range strings.Split(string(out), "\n") {
		f := strings.Fields(line)
		if len(f) < 4 {
			continue
		}
		pid, err1 := strconv.Atoi(f[0])
		ppid, err2 := strconv.Atoi(f[1])
		rss, err3 := strconv.ParseUint(f[2], 10, 64)
		if err1 != nil || err2 != nil || err3 != nil {
			continue
		}
		rows = append(rows, heavyProc{PID: pid, PPID: ppid, RSS: rss << 10, CPUSeconds: parsePSTime(f[3])})
	}
	return rows
}

// parsePSTime reads ps's cumulative CPU time: [[dd-]hh:]mm:ss[.ss].
func parsePSTime(text string) float64 {
	days := 0.0
	if d, rest, ok := strings.Cut(text, "-"); ok {
		days, _ = strconv.ParseFloat(d, 64)
		text = rest
	}
	total := 0.0
	for _, part := range strings.Split(text, ":") {
		n, _ := strconv.ParseFloat(part, 64)
		total = total*60 + n
	}
	return days*86400 + total
}
