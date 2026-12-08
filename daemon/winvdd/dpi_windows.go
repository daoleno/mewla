//go:build windows

package winvdd

import (
	"fmt"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Windows gives each display a scale (100%, 125%, ...) that it recommends
// from the display's size and mode, so the agents' display would change scale
// with each shape it takes, and a browser window placed by its size in
// device-independent pixels would no longer fit it. Mewla keeps it at 100%:
// one pixel is one point there, whatever the shape. The scale is the signed-in
// user's own display setting (DisplayConfigSetDeviceInfo with the scale types
// Settings › Display uses), so no administrator is needed.

var (
	procGetDisplayConfigBufferSizes = user32.NewProc("GetDisplayConfigBufferSizes")
	procQueryDisplayConfig          = user32.NewProc("QueryDisplayConfig")
	procDisplayConfigGetDeviceInfo  = user32.NewProc("DisplayConfigGetDeviceInfo")
	procDisplayConfigSetDeviceInfo  = user32.NewProc("DisplayConfigSetDeviceInfo")
)

type luid struct {
	Low  uint32
	High int32
}

type pathInfo struct {
	SourceAdapter luid
	SourceID      uint32
	SourceMode    uint32
	SourceFlags   uint32
	_             [48]byte // target info
	Flags         uint32
}

type deviceInfoHeader struct {
	Type    int32
	Size    uint32
	Adapter luid
	ID      uint32
}

type sourceName struct {
	Header deviceInfoHeader
	GDI    [32]uint16
}

type dpiGet struct {
	Header        deviceInfoHeader
	Min, Cur, Max int32
}

type dpiSet struct {
	Header deviceInfoHeader
	Rel    int32
}

const (
	qdcOnlyActivePaths = 0x2
	infoSourceName     = 1
	infoGetDPIScale    = -3
	infoSetDPIScale    = -4
)

// sourceOf is the display configuration source of the GDI device name (\\.\DISPLAYn).
func sourceOf(gdi string) (luid, uint32, error) {
	var nPaths, nModes uint32
	if r, _, _ := procGetDisplayConfigBufferSizes.Call(qdcOnlyActivePaths, uintptr(unsafe.Pointer(&nPaths)), uintptr(unsafe.Pointer(&nModes))); r != 0 {
		return luid{}, 0, fmt.Errorf("display configuration: %d", r)
	}
	paths := make([]pathInfo, nPaths+1)
	modes := make([]byte, 64*(nModes+1))
	if r, _, _ := procQueryDisplayConfig.Call(qdcOnlyActivePaths, uintptr(unsafe.Pointer(&nPaths)), uintptr(unsafe.Pointer(&paths[0])), uintptr(unsafe.Pointer(&nModes)), uintptr(unsafe.Pointer(&modes[0])), 0); r != 0 {
		return luid{}, 0, fmt.Errorf("display configuration: %d", r)
	}
	for _, p := range paths[:nPaths] {
		name := sourceName{Header: deviceInfoHeader{Type: infoSourceName, Size: uint32(unsafe.Sizeof(sourceName{})), Adapter: p.SourceAdapter, ID: p.SourceID}}
		if r, _, _ := procDisplayConfigGetDeviceInfo.Call(uintptr(unsafe.Pointer(&name))); r != 0 {
			continue
		}
		if strings.EqualFold(windows.UTF16ToString(name.GDI[:]), gdi) {
			return p.SourceAdapter, p.SourceID, nil
		}
	}
	return luid{}, 0, fmt.Errorf("%s isn't on the desktop", gdi)
}

// keepScale100 gives the display named gdi the scale of 100%.
func keepScale100(gdi string) error {
	adapter, id, err := sourceOf(gdi)
	if err != nil {
		return err
	}
	get := dpiGet{Header: deviceInfoHeader{Type: infoGetDPIScale, Size: uint32(unsafe.Sizeof(dpiGet{})), Adapter: adapter, ID: id}}
	if r, _, _ := procDisplayConfigGetDeviceInfo.Call(uintptr(unsafe.Pointer(&get))); r != 0 {
		return fmt.Errorf("the display's scale can't be read: %d", r)
	}
	if get.Cur == get.Min {
		return nil
	}
	set := dpiSet{Header: deviceInfoHeader{Type: infoSetDPIScale, Size: uint32(unsafe.Sizeof(dpiSet{})), Adapter: adapter, ID: id}, Rel: get.Min}
	if r, _, _ := procDisplayConfigSetDeviceInfo.Call(uintptr(unsafe.Pointer(&set))); r != 0 {
		return fmt.Errorf("the display's scale can't be set: %d", r)
	}
	return nil
}
