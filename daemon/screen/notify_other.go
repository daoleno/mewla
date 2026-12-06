//go:build !darwin

package screen

import "log/slog"

// Notify records the event in the daemon log; only macOS has a banner.
func Notify(title, body string) {
	_ = body // the body is the person's content: never logged
	logger.Debug("notification shown", slog.String("title", title))
}
