package phone

import (
	"errors"
	"fmt"
	"testing"

	"pgregory.net/rapid"
)

type propTradeConn struct{}

func (propTradeConn) Send([]byte) error { return nil }
func (propTradeConn) Close(int, string) {}

// Bug e4a34075f: two ready Mewla apps on one phone (two paired devices) traded
// Phone use back and forth by themselves: a ready connection from the other
// app replaced the ready one each time it reconnected. Property: over any
// sequence of connections and disconnections from two apps in any state, none
// of them opened by the person, the connection with Phone use changes to
// another app only when the current one is not ready or gone; the same app
// reconnecting always takes its own place.
func TestPropReadyPhoneAppsNeverTradeByThemselves(t *testing.T) {
	states := []string{StateReady, StateReady, StateSetup, StatePersonInCharge, StateStopped}
	rapid.Check(t, func(t *rapid.T) {
		m := NewManager(Options{})
		type holder struct {
			device, state string
			link          *Link
		}
		var cur *holder
		steps := rapid.IntRange(1, 16).Draw(t, "steps")
		for i := 0; i < steps; i++ {
			if cur != nil && rapid.IntRange(0, 4).Draw(t, fmt.Sprintf("detach%d", i)) == 0 {
				cur.link.Detach()
				cur = nil
				continue
			}
			device := rapid.SampledFrom([]string{"app-a", "app-b"}).Draw(t, fmt.Sprintf("device%d", i))
			state := rapid.SampledFrom(states).Draw(t, fmt.Sprintf("state%d", i))
			link, err := m.Attach(Hello{Version: Version, State: state, Device: device}, propTradeConn{})
			waits := cur != nil && cur.device != device && cur.state == StateReady
			switch {
			case waits && err == nil:
				t.Fatalf("step %d: %s (%s) took Phone use from %s, which is ready", i, device, state, cur.device)
			case waits && !errors.Is(err, ErrStandby):
				t.Fatalf("step %d: %s (%s) refused with %v, want standby", i, device, state, err)
			case !waits && err != nil:
				t.Fatalf("step %d: %s (%s) refused: %v", i, device, state, err)
			case !waits:
				cur = &holder{device: device, state: state, link: link}
			}
		}
	})
}
