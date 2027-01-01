package push

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"

	"github.com/daoleno/mewla/daemon/applog"
)

// The registrations file keeps what each paired phone registered (its Expo
// token, server reference, platform, alert setting and whether it takes live
// state) across daemon restarts. Without it a restart forgot every phone until
// its app next connected, and a phone whose app the system had stopped heard
// nothing at all (12-03: dozens of dev-daemon reloads a day froze the live
// notification and widgets and stopped notifications).

const registrationsVersion = 1

type storedRegistrations struct {
	Version int                  `json:"version"`
	Devices []storedRegistration `json:"devices"`
}

type storedRegistration struct {
	DeviceID  string `json:"device_id"`
	Token     string `json:"token"`
	ServerRef string `json:"server_ref,omitempty"`
	Platform  string `json:"platform,omitempty"`
	Locale    string `json:"locale,omitempty"`
	Zone      string `json:"zone,omitempty"`
	Quiet     bool   `json:"quiet,omitempty"`
	Live      bool   `json:"live,omitempty"`
	Refresh   bool   `json:"live_refresh,omitempty"`
}

// Persist loads the registrations kept at path, keeping only devices trusted
// still says are paired, and keeps the file current from then on. A missing
// file is an empty one; an unreadable one is reported and rewritten by the next
// registration.
func (c *Client) Persist(path string, trusted func(deviceID string) bool) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.storePath = path
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read push registrations: %w", err)
	}
	var stored storedRegistrations
	if err := json.Unmarshal(data, &stored); err != nil {
		return fmt.Errorf("read push registrations: %w", err)
	}
	dropped := false
	for _, device := range stored.Devices {
		if device.DeviceID == "" || device.Token == "" {
			continue
		}
		if trusted != nil && !trusted(device.DeviceID) {
			dropped = true
			continue
		}
		if c.registrations == nil {
			c.registrations = map[string]registration{}
		}
		c.registrations[device.DeviceID] = registration{
			deviceID: device.DeviceID, token: device.Token, serverRef: device.ServerRef,
			platform: device.Platform, quiet: device.Quiet, locale: device.Locale, zone: device.Zone,
		}
		if device.Live {
			if c.liveDevices == nil {
				c.liveDevices = map[string]bool{}
			}
			c.liveDevices[device.DeviceID] = true
		}
		if device.Refresh {
			if c.liveRefresh == nil {
				c.liveRefresh = map[string]bool{}
			}
			c.liveRefresh[device.DeviceID] = true
		}
	}
	if dropped {
		c.saveLocked()
	}
	return nil
}

// saveLocked writes the registrations; c.mu is held for writing. A failure is
// logged: the phones register again when they connect.
func (c *Client) saveLocked() {
	if c.storePath == "" {
		return
	}
	stored := storedRegistrations{Version: registrationsVersion, Devices: []storedRegistration{}}
	for id, r := range c.registrations {
		stored.Devices = append(stored.Devices, storedRegistration{
			DeviceID: id, Token: r.token, ServerRef: r.serverRef, Platform: r.platform, Quiet: r.quiet, Locale: r.locale, Zone: r.zone, Live: c.liveDevices[id], Refresh: c.liveRefresh[id],
		})
	}
	sort.Slice(stored.Devices, func(i, j int) bool { return stored.Devices[i].DeviceID < stored.Devices[j].DeviceID })
	data, err := json.MarshalIndent(stored, "", "  ")
	if err == nil {
		err = writePrivate(c.storePath, data)
	}
	if err != nil {
		logger.Warn("could not keep device registrations across restarts", applog.Err(err))
	}
}

func writePrivate(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}
