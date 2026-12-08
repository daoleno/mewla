//go:build windows

package winvdd

import (
	"errors"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unsafe"

	"github.com/daoleno/mewla/daemon/applog"
	"golang.org/x/sys/windows"
)

var logger = applog.Component("winvdd")

var (
	user32                       = windows.NewLazySystemDLL("user32.dll")
	procEnumDisplayDevicesW      = user32.NewProc("EnumDisplayDevicesW")
	procEnumDisplaySettingsExW   = user32.NewProc("EnumDisplaySettingsExW")
	procChangeDisplaySettingsExW = user32.NewProc("ChangeDisplaySettingsExW")
)

// The display settings calls (user32): a display device is one of the
// desktop's outputs; the driver's is the one its adapter string names.

type displayDevice struct {
	cb           uint32
	DeviceName   [32]uint16
	DeviceString [128]uint16
	StateFlags   uint32
	DeviceID     [128]uint16
	DeviceKey    [128]uint16
}

// devMode is DEVMODEW, the display half of its unions.
type devMode struct {
	DeviceName         [32]uint16
	SpecVersion        uint16
	DriverVersion      uint16
	Size               uint16
	DriverExtra        uint16
	Fields             uint32
	PositionX          int32
	PositionY          int32
	DisplayOrientation uint32
	DisplayFixedOutput uint32
	Color              int16
	Duplex             int16
	YResolution        int16
	TTOption           int16
	Collate            int16
	FormName           [32]uint16
	LogPixels          uint16
	BitsPerPel         uint32
	PelsWidth          uint32
	PelsHeight         uint32
	DisplayFlags       uint32
	DisplayFrequency   uint32
	ICMMethod          uint32
	ICMIntent          uint32
	MediaType          uint32
	DitherType         uint32
	Reserved1          uint32
	Reserved2          uint32
	PanningWidth       uint32
	PanningHeight      uint32
}

const (
	stateAttached = 0x1
	statePrimary  = 0x4

	dmPosition         = 0x20
	dmDisplayOrient    = 0x80
	dmPelsWidth        = 0x80000
	dmPelsHeight       = 0x100000
	dmDisplayFrequency = 0x400000

	cdsUpdateRegistry = 0x1
	cdsNoReset        = 0x10000000

	enumCurrentSettings = ^uintptr(0) // ENUM_CURRENT_SETTINGS (-1)

	adapterName = "Virtual Display Driver"
	pipeName    = `\\.\pipe\MTTVirtualDisplayPipe`
)

type output struct {
	name     string
	adapter  string
	attached bool
	primary  bool
}

func outputs() []output {
	var out []output
	for i := uint32(0); ; i++ {
		var dd displayDevice
		dd.cb = uint32(unsafe.Sizeof(dd))
		if r, _, _ := procEnumDisplayDevicesW.Call(0, uintptr(i), uintptr(unsafe.Pointer(&dd)), 0); r == 0 {
			return out
		}
		out = append(out, output{
			name:     windows.UTF16ToString(dd.DeviceName[:]),
			adapter:  windows.UTF16ToString(dd.DeviceString[:]),
			attached: dd.StateFlags&stateAttached != 0,
			primary:  dd.StateFlags&statePrimary != 0,
		})
	}
}

// findAdapter is the driver's output (\\.\DISPLAYn).
func findAdapter() (output, bool) {
	for _, o := range outputs() {
		if strings.EqualFold(o.adapter, adapterName) {
			return o, true
		}
	}
	return output{}, false
}

func current(name string) (devMode, bool) {
	var dm devMode
	dm.Size = uint16(unsafe.Sizeof(dm))
	n, _ := windows.UTF16PtrFromString(name)
	r, _, _ := procEnumDisplaySettingsExW.Call(uintptr(unsafe.Pointer(n)), enumCurrentSettings, uintptr(unsafe.Pointer(&dm)), 0)
	return dm, r != 0
}

// Modes are the modes Windows offers for the driver's monitor now.
func Modes() []Mode {
	o, ok := findAdapter()
	if !ok {
		return nil
	}
	n, _ := windows.UTF16PtrFromString(o.name)
	seen := map[Mode]bool{}
	var out []Mode
	for i := uintptr(0); ; i++ {
		var dm devMode
		dm.Size = uint16(unsafe.Sizeof(dm))
		if r, _, _ := procEnumDisplaySettingsExW.Call(uintptr(unsafe.Pointer(n)), i, uintptr(unsafe.Pointer(&dm)), 0); r == 0 {
			return out
		}
		m := Mode{int(dm.PelsWidth), int(dm.PelsHeight)}
		if !seen[m] {
			seen[m] = true
			out = append(out, m)
		}
	}
}

// Bounds is where the driver's monitor is on the desktop (pixels), and
// whether it is attached at all.
func Bounds() (image.Rectangle, bool) {
	o, ok := findAdapter()
	if !ok || !o.attached {
		return image.Rectangle{}, false
	}
	dm, ok := current(o.name)
	if !ok || dm.PelsWidth == 0 {
		return image.Rectangle{}, false
	}
	return image.Rect(int(dm.PositionX), int(dm.PositionY), int(dm.PositionX)+int(dm.PelsWidth), int(dm.PositionY)+int(dm.PelsHeight)), true
}

// Others are the other attached monitors (pixels): the person's.
func Others() []image.Rectangle {
	var out []image.Rectangle
	for _, o := range outputs() {
		if !o.attached || strings.EqualFold(o.adapter, adapterName) {
			continue
		}
		if dm, ok := current(o.name); ok && dm.PelsWidth > 0 {
			out = append(out, image.Rect(int(dm.PositionX), int(dm.PositionY), int(dm.PositionX)+int(dm.PelsWidth), int(dm.PositionY)+int(dm.PelsHeight)))
		}
	}
	return out
}

// Place is where a monitor of mode m goes beside the person's: off their right
// bottom corner, touching theirs at that corner only, so the pointer does not
// wander onto it.
func Place(others []image.Rectangle, m Mode) image.Point {
	var all image.Rectangle
	for _, r := range others {
		all = all.Union(r)
	}
	return all.Max
}

func change(name string, dm *devMode, flags uintptr) error {
	n, _ := windows.UTF16PtrFromString(name)
	dm.Size = uint16(unsafe.Sizeof(*dm))
	r, _, _ := procChangeDisplaySettingsExW.Call(uintptr(unsafe.Pointer(n)), uintptr(unsafe.Pointer(dm)), 0, flags, 0)
	if int32(r) != 0 { // DISP_CHANGE_SUCCESSFUL
		return fmt.Errorf("Windows refused the display change (%d)", int32(r))
	}
	return nil
}

func apply() error {
	r, _, _ := procChangeDisplaySettingsExW.Call(0, 0, 0, 0, 0)
	if int32(r) != 0 {
		return fmt.Errorf("Windows refused the display change (%d)", int32(r))
	}
	return nil
}

// Attach puts the driver's monitor on the desktop in mode m (or changes its
// mode where it is), and answers where it is.
func Attach(m Mode) (image.Rectangle, error) {
	o, ok := findAdapter()
	if !ok {
		return image.Rectangle{}, errors.New("the agents' display driver isn't running")
	}
	at := Place(Others(), m)
	if o.attached {
		if b, ok := Bounds(); ok {
			at = b.Min
		}
	}
	dm := devMode{Fields: dmPosition | dmPelsWidth | dmPelsHeight | dmDisplayFrequency, PositionX: int32(at.X), PositionY: int32(at.Y), PelsWidth: uint32(m.W), PelsHeight: uint32(m.H), DisplayFrequency: refresh}
	if err := change(o.name, &dm, cdsUpdateRegistry|cdsNoReset); err != nil {
		return image.Rectangle{}, err
	}
	if err := apply(); err != nil {
		return image.Rectangle{}, err
	}
	for deadline := time.Now().Add(3 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		if b, ok := Bounds(); ok && b.Dx() == m.W && b.Dy() == m.H {
			// Windows recommends a scale for each mode; the agents' display keeps 100% (dpi_windows.go).
			// A scale it can't hold is said, not a reason to go without the display.
			if err := keepScale100(o.name); err != nil {
				logger.Warn("the agents' display keeps the scale Windows gave it", applog.Err(err))
			}
			return b, nil
		}
		if time.Now().After(deadline) {
			b, _ := Bounds()
			return b, fmt.Errorf("the agents' display is %v, not %v", b, m)
		}
	}
}

// Detach takes the driver's monitor off the desktop: Windows moves what is
// on it to the person's.
func Detach() error {
	o, ok := findAdapter()
	if !ok || !o.attached {
		return nil
	}
	dm := devMode{Fields: dmPosition | dmPelsWidth | dmPelsHeight}
	if err := change(o.name, &dm, cdsUpdateRegistry|cdsNoReset); err != nil {
		return err
	}
	return apply()
}

// WriteModes makes the driver offer modes from its next start, and answers
// whether that changed anything (then Reload makes it so now).
func WriteModes(count int, modes []Mode) (bool, error) {
	path := filepath.Join(ConfigDir(), "option.txt")
	want := Options(count, modes)
	if got, err := os.ReadFile(path); err == nil && string(got) == want {
		return false, nil
	}
	if err := os.WriteFile(path, []byte(want), 0o644); err != nil {
		return false, err
	}
	return true, nil
}

// Reload restarts the driver's monitors with what option.txt says: they leave
// the desktop and come back.
func Reload() error { return send("RELOAD_DRIVER") }

func send(command string) error {
	name, _ := windows.UTF16PtrFromString(pipeName)
	h, err := windows.CreateFile(name, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		return fmt.Errorf("the agents' display driver doesn't answer: %w", err)
	}
	defer windows.CloseHandle(h)
	msg, _ := windows.UTF16FromString(command)
	buf := unsafe.Slice((*byte)(unsafe.Pointer(&msg[0])), len(msg)*2)
	var n uint32
	return windows.WriteFile(h, buf, &n, nil)
}
