//go:build windows

package winvdd

import (
	"archive/zip"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

var (
	newdev                                 = windows.NewLazySystemDLL("newdev.dll")
	procUpdateDriverForPlugAndPlayDevicesW = newdev.NewProc("UpdateDriverForPlugAndPlayDevicesW")
	shell32                                = windows.NewLazySystemDLL("shell32.dll")
	procShellExecuteExW                    = shell32.NewProc("ShellExecuteExW")
	displayClass                           = windows.GUID{Data1: 0x4d36e968, Data2: 0xe325, Data3: 0x11ce, Data4: [8]byte{0xbf, 0xc1, 0x08, 0x00, 0x2b, 0xe1, 0x03, 0x18}}
	errNotAdmin                            = errors.New("installing the display driver needs administrator rights")
	settingsKey                            = `SOFTWARE\MikeTheTech\VirtualDisplayDriver`
	programData                            = os.Getenv("ProgramData")
)

// Home is where the installed driver keeps its package and Mewla its option.txt:
// %ProgramData%\Mewla\display. Administrators own it; the person who installed it
// may write its config folder, which the driver (Local Service) reads.
func Home() string {
	root := programData
	if root == "" {
		root = `C:\ProgramData`
	}
	return filepath.Join(root, "Mewla", "display")
}

// ConfigDir is the driver's VDDPATH: its option.txt.
func ConfigDir() string { return filepath.Join(Home(), "config") }

// Install installs the driver from the pinned package at zipPath, for the user
// whose SID is given (who may then write its modes). It runs elevated: Mewla
// starts it through Elevate, once, with the person's consent.
func Install(zipPath, userSID string) error {
	if !windows.GetCurrentProcessToken().IsElevated() {
		return errNotAdmin
	}
	sid, err := windows.StringToSid(userSID)
	if err != nil || !sid.IsValid() {
		return fmt.Errorf("not a user: %q", userSID)
	}
	home := Home()
	pkgDir := filepath.Join(home, "driver", DriverVersion)
	if err := os.MkdirAll(pkgDir, 0o755); err != nil {
		return err
	}
	// Only administrators write the driver's folder (another user may have made it first); the
	// installing user writes its modes.
	if err := icacls(home, "/reset", "/T", "/C", "/Q"); err != nil {
		return err
	}
	if err := icacls(home, "/setowner", "*S-1-5-32-544", "/T", "/C", "/Q"); err != nil {
		return err
	}
	if err := icacls(home, "/inheritance:r", "/grant:r", "*S-1-5-32-544:(OI)(CI)F", "*S-1-5-18:(OI)(CI)F", "*S-1-5-32-545:(OI)(CI)RX", "/Q"); err != nil {
		return err
	}
	// The package is copied in before it is checked, so what is checked is what is used.
	copied := filepath.Join(pkgDir, "package.zip")
	if err := copyFile(zipPath, copied); err != nil {
		return err
	}
	if err := CheckPackage(copied); err != nil {
		return err
	}
	inf, err := unpack(copied, pkgDir)
	if err != nil {
		return err
	}
	config := ConfigDir()
	if err := os.MkdirAll(config, 0o755); err != nil {
		return err
	}
	if err := icacls(config, "/grant:r", "*"+userSID+":(OI)(CI)M", "*S-1-5-19:(OI)(CI)RX", "/Q"); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(config, "option.txt"), []byte(Options(1, Grid())), 0o644); err != nil {
		return err
	}
	key, _, err := registry.CreateKey(registry.LOCAL_MACHINE, settingsKey, registry.SET_VALUE)
	if err != nil {
		return err
	}
	err = key.SetStringValue("VDDPATH", config)
	key.Close()
	if err != nil {
		return err
	}
	// The catalog's signer is trusted for this install only, so Windows asks nothing more than the consent
	// already given; a publisher the person trusted before stays trusted.
	untrust, err := trustSigner(filepath.Join(pkgDir, "MttVDD.cat"))
	if err != nil {
		return err
	}
	defer untrust()
	if !devicePresent() {
		if err := createDevice(); err != nil {
			return fmt.Errorf("couldn't add the display device: %w", err)
		}
	}
	return updateDriver(inf)
}

func icacls(path string, args ...string) error {
	out, err := exec.Command("icacls", append([]string{path}, args...)...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("icacls %s: %v: %s", path, err, strings.TrimSpace(string(out)))
	}
	return nil
}

func copyFile(from, to string) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(to)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// unpack takes the driver's three files out of the package into dir and answers its .inf.
func unpack(zipPath, dir string) (string, error) {
	r, err := zip.OpenReader(zipPath)
	if err != nil {
		return "", err
	}
	defer r.Close()
	want := map[string]bool{"mttvdd.inf": true, "mttvdd.dll": true, "mttvdd.cat": true}
	got := 0
	for _, f := range r.File {
		name := strings.ToLower(filepath.Base(f.Name))
		if !want[name] || f.FileInfo().IsDir() {
			continue
		}
		src, err := f.Open()
		if err != nil {
			return "", err
		}
		dst, err := os.Create(filepath.Join(dir, map[string]string{"mttvdd.inf": "MttVDD.inf", "mttvdd.dll": "MttVDD.dll", "mttvdd.cat": "MttVDD.cat"}[name]))
		if err != nil {
			src.Close()
			return "", err
		}
		_, err = io.Copy(dst, io.LimitReader(src, 8<<20))
		src.Close()
		if cerr := dst.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			return "", err
		}
		delete(want, name)
		got++
	}
	if len(want) > 0 {
		return "", fmt.Errorf("the display driver package lacks %v", want)
	}
	return filepath.Join(dir, "MttVDD.inf"), nil
}

// trustSigner adds the catalog's signer (checked: a valid signature by Publisher) to the computer's trusted
// publishers, and answers how to take it out again.
func trustSigner(cat string) (func(), error) {
	script := `$ErrorActionPreference='Stop'
$s = Get-AuthenticodeSignature -LiteralPath $env:MEWLA_VDD_CAT
if ($s.Status -ne 'Valid') { throw "the display driver's signature is $($s.Status)" }
$c = $s.SignerCertificate
if ($c.Subject -notmatch 'CN=` + Publisher + `(,|$)') { throw "the display driver is signed by $($c.Subject)" }
$st = New-Object System.Security.Cryptography.X509Certificates.X509Store('TrustedPublisher','LocalMachine')
$st.Open('ReadWrite')
$had = $st.Certificates.Find('FindByThumbprint', $c.Thumbprint, $false).Count -gt 0
if (-not $had) { $st.Add($c) }
$st.Close()
"$($c.Thumbprint) $had"`
	out, err := powershell(script, "MEWLA_VDD_CAT="+cat)
	if err != nil {
		return nil, err
	}
	fields := strings.Fields(out)
	if len(fields) != 2 {
		return nil, fmt.Errorf("couldn't read the display driver's signer: %q", out)
	}
	thumb, had := fields[0], fields[1] == "True"
	return func() {
		if had {
			return
		}
		_, _ = powershell(`$st = New-Object System.Security.Cryptography.X509Certificates.X509Store('TrustedPublisher','LocalMachine')
$st.Open('ReadWrite')
foreach ($c in $st.Certificates.Find('FindByThumbprint', $env:MEWLA_VDD_THUMB, $false)) { $st.Remove($c) }
$st.Close()`, "MEWLA_VDD_THUMB="+thumb)
	}, nil
}

func powershell(script string, env ...string) (string, error) {
	cmd := exec.Command(filepath.Join(os.Getenv("SystemRoot"), `System32\WindowsPowerShell\v1.0\powershell.exe`), "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-Command", "-")
	cmd.Stdin = strings.NewReader(script)
	cmd.Env = append(os.Environ(), env...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("%v: %s", err, strings.TrimSpace(string(out)))
	}
	return strings.TrimSpace(string(out)), nil
}

// devicePresent says whether the driver's root device exists (installed or not).
func devicePresent() bool {
	set, err := windows.SetupDiGetClassDevsEx(&displayClass, "", 0, 0, 0, "")
	if err != nil {
		return false
	}
	defer set.Close()
	for i := 0; ; i++ {
		data, err := set.EnumDeviceInfo(i)
		if err != nil {
			return false
		}
		v, err := set.DeviceRegistryProperty(data, windows.SPDRP_HARDWAREID)
		if err != nil {
			continue
		}
		if ids, ok := v.([]string); ok {
			for _, id := range ids {
				if strings.EqualFold(id, HardwareID) {
					return true
				}
			}
		}
	}
}

// createDevice adds the driver's root-enumerated device, as devcon install does.
func createDevice() error {
	set, err := windows.SetupDiCreateDeviceInfoListEx(&displayClass, 0, "")
	if err != nil {
		return err
	}
	defer set.Close()
	data, err := set.CreateDeviceInfo("Display", &displayClass, "", 0, windows.DICD_GENERATE_ID)
	if err != nil {
		return err
	}
	id, _ := windows.UTF16FromString(HardwareID)
	id = append(id, 0) // REG_MULTI_SZ: the list ends with an empty string
	buf := unsafe.Slice((*byte)(unsafe.Pointer(&id[0])), len(id)*2)
	if err := set.SetDeviceRegistryProperty(data, windows.SPDRP_HARDWAREID, buf); err != nil {
		return err
	}
	return set.CallClassInstaller(windows.DIF_REGISTERDEVICE, data)
}

func updateDriver(inf string) error {
	id, _ := windows.UTF16PtrFromString(HardwareID)
	path, _ := windows.UTF16PtrFromString(inf)
	var reboot int32
	const installflagForce = 0x1
	r, _, err := procUpdateDriverForPlugAndPlayDevicesW.Call(0, uintptr(unsafe.Pointer(id)), uintptr(unsafe.Pointer(path)), installflagForce, uintptr(unsafe.Pointer(&reboot)))
	if r == 0 {
		return fmt.Errorf("Windows refused the display driver: %w", err)
	}
	return nil
}

// Installed says whether the driver runs: its adapter is among the computer's displays.
func Installed() bool {
	_, ok := findAdapter()
	return ok
}

// Elevate runs this program again as administrator with args, which shows
// Windows's consent prompt at the computer, and waits for it to end.
func Elevate(args []string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	verb, _ := windows.UTF16PtrFromString("runas")
	file, _ := windows.UTF16PtrFromString(exe)
	quoted := make([]string, len(args))
	for i, a := range args {
		quoted[i] = windows.EscapeArg(a)
	}
	params, _ := windows.UTF16PtrFromString(strings.Join(quoted, " "))
	info := shellExecuteInfo{
		mask:       0x40 | 0x400, // SEE_MASK_NOCLOSEPROCESS | SEE_MASK_FLAG_NO_UI
		verb:       verb,
		file:       file,
		parameters: params,
		show:       0, // SW_HIDE
	}
	info.size = uint32(unsafe.Sizeof(info))
	if r, _, err := procShellExecuteExW.Call(uintptr(unsafe.Pointer(&info))); r == 0 {
		if errors.Is(err, windows.ERROR_CANCELLED) {
			return ErrDeclined
		}
		// The prompt went without an answer (closed, or the secure desktop ended).
		return fmt.Errorf("%w (%v)", ErrDeclined, err)
	}
	if info.process == 0 {
		return errors.New("the installer didn't start")
	}
	defer windows.CloseHandle(info.process)
	if _, err := windows.WaitForSingleObject(info.process, windows.INFINITE); err != nil {
		return err
	}
	var code uint32
	if err := windows.GetExitCodeProcess(info.process, &code); err != nil {
		return err
	}
	if code != 0 {
		return fmt.Errorf("the display driver installer ended with %d", code)
	}
	return nil
}

type shellExecuteInfo struct {
	size       uint32
	mask       uint32
	hwnd       uintptr
	verb       *uint16
	file       *uint16
	parameters *uint16
	directory  *uint16
	show       int32
	instApp    uintptr
	idList     uintptr
	class      *uint16
	keyClass   uintptr
	hotKey     uint32
	icon       uintptr
	process    windows.Handle
}
