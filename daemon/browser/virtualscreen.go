package browser

import "github.com/daoleno/mewla/daemon/vdisplay"

// hasVirtualScreen says whether this computer can give agents the virtual
// screen (Linux with Xvnc); a variable so tests can choose.
var hasVirtualScreen = func() bool { return vdisplay.Capability() == nil }

// VirtualScreen says whether agents on this computer get the virtual screen:
// always, where the system can give one. Commands that run outside the daemon
// ask it too, so agents' tools see what the daemon decides.
func VirtualScreen() bool { return hasVirtualScreen() }

// VirtualScreen says whether new Workers get the agent browser on the virtual
// screen.
func (m *Manager) VirtualScreen() bool { return m != nil && VirtualScreen() }
