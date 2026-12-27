package push

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
)

// ErrNotLiveCapable means the registered device never said it can show live
// state, so it gets no data-only pushes (an iOS token cannot use them).
var ErrNotLiveCapable = errors.New("push device did not declare live state support")

// SetLiveCapable records whether a device asked for live state in its latest
// registration. Registering again updates it.
func (c *Client) SetLiveCapable(deviceID string, capable bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !capable {
		delete(c.liveDevices, deviceID)
	} else {
		if c.liveDevices == nil {
			c.liveDevices = map[string]bool{}
		}
		c.liveDevices[deviceID] = true
	}
	c.saveLocked()
}

// SetLiveRefresh records whether an app on the device reads the live counts, so
// an unchanged state is said again from time to time (server refreshLive).
func (c *Client) SetLiveRefresh(deviceID string, wanted bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.liveRefresh[deviceID] == wanted {
		return
	}
	if c.liveRefresh == nil {
		c.liveRefresh = map[string]bool{}
	}
	if wanted {
		c.liveRefresh[deviceID] = true
	} else {
		delete(c.liveRefresh, deviceID)
	}
	c.saveLocked()
}

// LiveRefresh reports whether any device wants the state said again.
func (c *Client) LiveRefresh() bool { return len(c.refreshTargets()) > 0 }

func (c *Client) refreshTargets() []registration {
	var targets []registration
	for _, r := range c.liveTargets() {
		c.mu.RLock()
		wanted := c.liveRefresh[r.deviceID]
		c.mu.RUnlock()
		if wanted {
			targets = append(targets, r)
		}
	}
	return targets
}

// SendLiveRefresh is SendLive to those devices alone.
func (c *Client) SendLiveRefresh(data map[string]any) error {
	return c.sendLive(c.refreshTargets(), data)
}

// LiveCapable reports whether any registered device takes live state.
func (c *Client) LiveCapable() bool { return len(c.liveTargets()) > 0 }

func (c *Client) liveTargets() []registration {
	var targets []registration
	for _, r := range c.snapshot() {
		c.mu.RLock()
		live := c.liveDevices[r.deviceID]
		c.mu.RUnlock()
		if live {
			targets = append(targets, r)
		}
	}
	return targets
}

// SendLive pushes a data-only, high-priority message (content-available on iOS): no title, body or sound,
// so the phone shows nothing by itself and its app code decides what to post.
// No channelId: Expo turns it into an FCM notification block, and a phone whose
// app is not running would then show an empty system notification instead of
// waking the app's service. Values are sent as strings, which is all an FCM data message carries.
// The ticket is handled like any other push (dead tokens dropped, credential
// problems reported once per token); live messages are not receipt-tracked,
// because a newer state always follows and a lost one costs nothing.
func (c *Client) SendLive(data map[string]any) error {
	if !c.HasToken() {
		return ErrNoRegistration
	}
	return c.sendLive(c.liveTargets(), data)
}

func (c *Client) sendLive(targets []registration, data map[string]any) error {
	if len(targets) == 0 {
		return ErrNotLiveCapable
	}
	var failures []error
	for _, target := range targets {
		if err := c.sendLiveTo(target, data); err != nil {
			failures = append(failures, err)
		}
	}
	if len(failures) == len(targets) {
		return errors.Join(failures...)
	}
	return nil
}

// SendAsk wakes the app on one device to answer this computer's question about its own data (daemon/phonedata).
// The push carries no question and no data: the phone connects and is asked there. It goes only to a phone whose
// app takes data-only pushes; an older app would leave it unseen anyway.
func (c *Client) SendAsk(deviceID string) error {
	for _, r := range c.liveTargets() {
		if r.deviceID == deviceID {
			return c.sendData(r, map[string]string{"mewla_ask": "1"})
		}
	}
	return ErrNotLiveCapable
}

func (c *Client) sendLiveTo(registration registration, data map[string]any) error {
	flat := make(map[string]string, len(data)+2)
	for key, value := range data {
		switch typed := value.(type) {
		case string:
			flat[key] = typed
		default:
			encoded, err := json.Marshal(typed)
			if err != nil {
				return fmt.Errorf("marshal live push %s: %w", key, err)
			}
			flat[key] = string(encoded)
		}
	}
	flat["mewla_live"] = "1"
	return c.sendData(registration, flat)
}

// sendData sends one data-only message; server_ref is added to it.
func (c *Client) sendData(registration registration, flat map[string]string) error {
	token := registration.token
	// The phone ignores state from a server that is not its current one.
	flat["server_ref"] = registration.serverRef

	body, err := json.Marshal(map[string]any{
		"to":       token,
		"data":     flat,
		"priority": "high",
		"ttl":      120,
		// iOS only (Android ignores it): a silent push that wakes the app to apply the state. It is
		// best effort; iOS does not deliver it to a force-quit app and throttles it.
		"contentAvailable": true,
	})
	if err != nil {
		return fmt.Errorf("marshal live push: %w", err)
	}
	respBody, status, err := c.post(expoPushURL, body)
	if err != nil {
		return fmt.Errorf("send live push: %w", err)
	}
	if status != http.StatusOK {
		return fmt.Errorf("push API returned %d%s", status, describeAPIErrors(respBody, token))
	}
	var response struct {
		Data struct {
			Status  string `json:"status"`
			Message string `json:"message"`
			Details struct {
				Error string `json:"error"`
			} `json:"details"`
		} `json:"data"`
	}
	if err := json.Unmarshal(respBody, &response); err != nil {
		return fmt.Errorf("decode push ticket: %w", err)
	}
	ticket := response.Data
	if ticket.Status == "ok" {
		return nil
	}
	if ticket.Details.Error == errDeviceNotRegistered {
		c.dropToken(token)
	}
	problem := describeProblem(ticket.Details.Error, ticket.Message, token) + receiptHint(ticket.Details.Error)
	if isCredentialError(ticket.Details.Error) {
		c.logCredentialFailureOnce(token, "send"+problem)
		return fmt.Errorf("push API rejected live state%s: %w", problem, ErrCredentials)
	}
	return fmt.Errorf("push API rejected live state%s", problem)
}
