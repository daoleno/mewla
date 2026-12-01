//go:build linux

package watcher

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// cgroupRoot is where cgroup v2 is mounted (a test seam).
var cgroupRoot = "/sys/fs/cgroup"

// cgroupMemoryView narrows the machine's memory to the memory limit this
// daemon runs under, when one binds tighter than the machine: a container,
// a slice with MemoryMax. Such a limit is where the OOM killer strikes first,
// while /proc/meminfo still shows the host's plenty. cgroup is the
// /proc/self/cgroup text; host is /proc/meminfo's view. It returns host
// unchanged when no ancestor has a limit or the limit leaves more available.
func cgroupMemoryView(cgroup string, host MemoryResource) MemoryResource {
	path := ""
	for _, line := range strings.Split(cgroup, "\n") {
		if rest, ok := strings.CutPrefix(strings.TrimSpace(line), "0::"); ok {
			path = rest
		}
	}
	if path == "" {
		return host
	}
	// The tightest memory.max from this cgroup up to the root.
	var dir string
	var limit uint64
	for current := filepath.Clean("/" + path); ; current = filepath.Dir(current) {
		if value, ok := readCgroupUint(filepath.Join(cgroupRoot, current, "memory.max")); ok && (limit == 0 || value < limit) {
			dir, limit = filepath.Join(cgroupRoot, current), value
		}
		if current == "/" {
			break
		}
	}
	if limit == 0 {
		return host
	}
	used, ok := readCgroupUint(filepath.Join(dir, "memory.current"))
	if !ok {
		return host
	}
	// Page cache is given back before the OOM killer runs.
	if raw, err := os.ReadFile(filepath.Join(dir, "memory.stat")); err == nil {
		for _, line := range strings.Split(string(raw), "\n") {
			if value, found := strings.CutPrefix(line, "file "); found {
				if file, err := strconv.ParseUint(strings.TrimSpace(value), 10, 64); err == nil {
					used -= min(file, used)
				}
			}
		}
	}
	available := limit - min(used, limit)
	if available >= host.AvailableBytes {
		return host
	}
	view := host
	view.TotalBytes, view.AvailableBytes, view.UsedBytes = limit, available, limit-available
	view.CommittedBytes = 0
	if swapMax, ok := readCgroupUint(filepath.Join(dir, "memory.swap.max")); ok {
		swapUsed, _ := readCgroupUint(filepath.Join(dir, "memory.swap.current"))
		view.SwapTotalBytes = min(swapMax, host.SwapTotalBytes)
		view.SwapUsedBytes = min(swapUsed, view.SwapTotalBytes)
	}
	return view
}

// readCgroupUint reads a cgroup file holding one number; "max" and
// unreadable files are not one.
func readCgroupUint(path string) (uint64, bool) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return 0, false
	}
	value, err := strconv.ParseUint(strings.TrimSpace(string(raw)), 10, 64)
	return value, err == nil
}
