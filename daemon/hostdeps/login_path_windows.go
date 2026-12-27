//go:build windows

package hostdeps

// Windows reads the person's environment from the registry
// (platform.RefreshEnvironment); there is no login shell to ask.
func LoginShellPathDirs() []string { return nil }

// LoginShellEnv: see LoginShellPathDirs.
func LoginShellEnv(string) string { return "" }

func nodeInstallDirs(string) []string { return nil }

func LoginSettingsKnown() bool { return false }

func SessionLookPath(name string) (string, error) { return LookPath(name) }
func RefreshLoginSettings(string, string) bool    { return false }
