//go:build linux

package watcher

import (
	"os"
	"path/filepath"
	"testing"
)

// A daemon in a slice with MemoryMax (a container's limit) is judged by that
// limit: the OOM killer strikes there while the host has plenty.
func TestCgroupMemoryViewTakesTheTighterLimit(t *testing.T) {
	root := t.TempDir()
	old := cgroupRoot
	cgroupRoot = root
	t.Cleanup(func() { cgroupRoot = old })
	write := func(rel, value string) {
		t.Helper()
		path := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(value+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	const mib = 1 << 20
	slice := "user.slice/proof.slice"
	write(slice+"/memory.max", "2147483648") // 2 GiB on the slice
	write(slice+"/memory.current", "1900000000")
	write(slice+"/memory.stat", "anon 1800000000\nfile 100000000\n")
	write(slice+"/memory.swap.max", "0")
	write(slice+"/memory.swap.current", "0")
	write(slice+"/d.service/memory.max", "max")
	write("user.slice/memory.max", "max")
	host := MemoryResource{TotalBytes: 30 << 30, AvailableBytes: 14 << 30, SwapTotalBytes: 15 << 30, SwapUsedBytes: 1 << 30}
	got := cgroupMemoryView("0::/"+slice+"/d.service\n", host)
	if got.TotalBytes != 2147483648 || got.AvailableBytes != 2147483648-1800000000 || got.SwapTotalBytes != 0 {
		t.Fatalf("view = %+v (available %d MiB)", got, got.AvailableBytes/mib)
	}
	// No limit anywhere: the host.
	if same := cgroupMemoryView("0::/user.slice/other.service\n", host); same != host {
		t.Fatalf("unlimited: %+v", same)
	}
	// A limit looser than what the host has left: the host.
	write(slice+"/memory.max", "107374182400")
	if same := cgroupMemoryView("0::/"+slice+"/d.service\n", host); same != host {
		t.Fatalf("loose limit: %+v", same)
	}
}
