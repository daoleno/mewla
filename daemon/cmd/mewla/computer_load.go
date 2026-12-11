package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/daoleno/mewla/daemon/computers"
	"github.com/daoleno/mewla/daemon/watcher"
)

// computerLoad is what this computer tells the computers that may use it
// about its load: the sample its Resources page shows, cut to the figures a
// row has room for. The disk is the one that holds the home folder.
func computerLoad(snap watcher.MachineResourceSnapshot) (computers.Load, bool) {
	if snap.SampledAt.IsZero() {
		return computers.Load{}, false
	}
	load := computers.Load{SampledAt: snap.SampledAt.UTC(), State: string(snap.State), Cores: runtime.NumCPU()}
	if snap.CPU != nil {
		load.Load1 = snap.CPU.Load1
		load.CPUPercent = snap.CPU.UtilizationPercent
	}
	if snap.Memory != nil {
		load.MemoryTotal, load.MemoryUsed = snap.Memory.TotalBytes, snap.Memory.UsedBytes
	}
	if disk, ok := homeDisk(snap.Disks); ok {
		load.DiskTotal, load.DiskFree = disk.TotalBytes, disk.FreeBytes
	}
	return load, true
}

// homeDisk is the disk whose mount is the longest prefix of the home folder.
func homeDisk(disks []watcher.DiskResource) (watcher.DiskResource, bool) {
	home, _ := os.UserHomeDir()
	home = filepath.Clean(home)
	best, found := watcher.DiskResource{}, false
	for _, disk := range disks {
		mount := filepath.Clean(disk.Mount)
		if disk.TotalBytes == 0 || !(home == mount || mount == "/" || strings.HasPrefix(home, mount+"/")) {
			continue
		}
		if !found || len(mount) > len(best.Mount) {
			best, found = disk, true
		}
	}
	return best, found
}
