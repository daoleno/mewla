package phone

import (
	"errors"
	"testing"

	"pgregory.net/rapid"
)

// Bug bb52c9f04: a second Mewla install on the phone that was still setting
// up connected and took Phone use from the install that was ready, so the
// agent lost a working phone to one that could do nothing. Property: over
// any run of connections from installs (any device, any state) and
// disconnections, a connection that is not ready never takes the place of
// another device's ready one; it is told to stand by and the ready one stays.
func TestPropPhoneSetupNeverDisplacesReady(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		m := NewManager(Options{})
		type current struct {
			link   *Link
			device string
			state  string
		}
		var cur *current
		var links []*Link
		defer func() {
			for _, l := range links {
				l.Detach()
			}
		}()
		t.Repeat(map[string]func(*rapid.T){
			"connect": func(t *rapid.T) {
				device := rapid.SampledFrom([]string{"phone-app", "phone-dev", "phone-preview"}).Draw(t, "device")
				state := rapid.SampledFrom([]string{StateReady, StateSetup, StatePersonInCharge, StateStopped}).Draw(t, "state")
				link, err := m.Attach(Hello{Version: Version, State: state, Device: device}, propNopConn{})
				mustWait := cur != nil && cur.state == StateReady && cur.device != device && state != StateReady
				if mustWait {
					if !propStandby(err) {
						t.Fatalf("%s (%s) connected over %s (ready): err %v", device, state, cur.device, err)
					}
					return
				}
				if err != nil {
					if propStandby(err) && state == StateReady {
						return // another ready install may wait too (a later rule)
					}
					t.Fatalf("%s (%s) refused: %v", device, state, err)
				}
				links = append(links, link)
				cur = &current{link: link, device: device, state: state}
			},
			"disconnect": func(t *rapid.T) {
				if cur == nil {
					t.Skip("no phone")
				}
				cur.link.Detach()
				cur = nil
			},
		})
	})
}

type propNopConn struct{}

func (propNopConn) Send([]byte) error { return nil }
func (propNopConn) Close(int, string) {}

// propStandby: the refusal that tells an install to wait ("standby").
func propStandby(err error) bool {
	var phoneErr *Error
	return errors.As(err, &phoneErr) && phoneErr.Code == "standby"
}
