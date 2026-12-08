package winvdd

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

// The driver Mewla installs: one release of VirtualDrivers/Virtual-Display-Driver,
// its x64 driver-only package (MttVDD.inf, MttVDD.dll, MttVDD.cat), pinned by
// its SHA-256 and checked again by the elevated installer before it is used.
const (
	DriverVersion = "26.12.3"
	PackageURL    = "https://github.com/VirtualDrivers/Virtual-Display-Driver/releases/download/" + DriverVersion + "/VirtualDisplayDriver-x64.Driver.Only.zip"
	PackageSHA256 = "9238068c6288e05445381e7bfb111d71e1a554d44f5f9293d5156d181c83c066"
	// HardwareID is the driver's root-enumerated device.
	HardwareID = `Root\MttVDD`
	// Publisher is who signs the driver's catalog.
	Publisher = "SignPath Foundation"
)

// ErrDeclined: the person did not give administrator consent (or nobody
// answered Windows's prompt).
var ErrDeclined = errors.New("Windows asked for administrator consent to add Mewla's agents' display and it was not given")

// Fetch puts the pinned package in dir (once) and answers its path.
func Fetch(ctx context.Context, dir string) (string, error) {
	path := filepath.Join(dir, "VirtualDisplayDriver-x64-"+DriverVersion+".zip")
	if CheckPackage(path) == nil {
		return path, nil
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, PackageURL, nil)
	if err != nil {
		return "", err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("couldn't download the display driver: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("couldn't download the display driver: %s", resp.Status)
	}
	tmp, err := os.CreateTemp(dir, "vdd-*.zip")
	if err != nil {
		return "", err
	}
	defer os.Remove(tmp.Name())
	if _, err := io.Copy(tmp, io.LimitReader(resp.Body, 16<<20)); err != nil {
		tmp.Close()
		return "", fmt.Errorf("couldn't download the display driver: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return "", err
	}
	if err := CheckPackage(tmp.Name()); err != nil {
		return "", err
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return "", err
	}
	return path, nil
}

// CheckPackage says whether the file at path is the pinned package.
func CheckPackage(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return err
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != PackageSHA256 {
		return fmt.Errorf("the display driver package is not the one Mewla pins (sha256 %s)", got)
	}
	return nil
}
