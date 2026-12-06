package agentmail

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/daoleno/mewla/daemon/applog"
	"github.com/daoleno/mewla/daemon/remote"
)

// Backend serves the Mail Extension's tools from a Runtime.
type Backend struct {
	Runtime  *Runtime
	StateDir string
}

// TurnedOff releases every open address in the background: Mail was turned off.
func (b Backend) TurnedOff() {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		if n, err := b.Runtime.ReleaseAll(ctx); err != nil {
			logger.Warn("mail turned off, some addresses are released when the fetch loop tries again", applog.Err(err), slog.Int("released", n))
		} else if n > 0 {
			logger.Info("mail turned off, addresses released", slog.Int("released", n))
		}
	}()
}

// TurnedOn starts fetching at once: Mail was turned on, or on again after the
// computer signed in.
func (b Backend) TurnedOn() {
	b.Runtime.initChans()
	b.Runtime.setStatus(func(s *Status) { s.LastError, s.SignedOut = "", false })
	b.Runtime.wakeFetcher()
	// On again after a sign-in: an open page no longer offers Sign in.
	b.Runtime.tell()
}

// Health is what stands between Mail and new mail: "signed_out", "unreachable"
// (the last fetch failed; the fetch loop keeps trying) or "".
func (b Backend) Health() string {
	status := b.Runtime.CurrentStatus()
	switch {
	case status.SignedOut || !b.SignedIn():
		return "signed_out"
	case status.LastError != "":
		return "unreachable"
	}
	return ""
}

// SignedIn reports whether this computer is signed in to a Mewla account.
func (b Backend) SignedIn() bool {
	_, ok, err := remote.LoadAccount(b.StateDir)
	return err == nil && ok
}

// Invoke runs one Mail tool.
func (b Backend) Invoke(ctx context.Context, tool string, args map[string]any) ([]byte, error) {
	r := b.Runtime
	text := func(name string) string {
		value, _ := args[name].(string)
		return strings.TrimSpace(value)
	}
	number := func(name string) int {
		value, _ := args[name].(float64)
		return int(value)
	}
	flag := func(name string) bool {
		value, _ := args[name].(bool)
		return value
	}
	var result any
	var err error
	switch tool {
	case "create_mailbox":
		result, err = r.Create(ctx, text("for"), "", time.Duration(number("days"))*24*time.Hour)
	case "list_mailboxes":
		var mailboxes []Mailbox
		mailboxes, err = r.Mailboxes(ctx, flag("all"))
		if mailboxes == nil {
			mailboxes = []Mailbox{}
		}
		status := r.CurrentStatus()
		status.SignedOut = status.SignedOut || !b.SignedIn()
		result = map[string]any{"mailboxes": mailboxes, "status": status}
	case "wait_for_mail":
		wait := number("wait_s")
		if wait <= 0 {
			wait = 120
		}
		var view View
		view, err = r.Wait(ctx, WaitQuery{Address: text("address"), From: text("from"), Subject: text("subject"), Timeout: time.Duration(wait) * time.Second})
		if errors.Is(err, ErrWaitTimeout) || (err != nil && errors.Is(ctx.Err(), context.DeadlineExceeded)) {
			result, err = map[string]any{"arrived": false, "address": text("address"), "waited_s": wait}, nil
		} else {
			result = view
		}
	case "list_mail":
		var messages []Summary
		messages, err = r.Messages(ctx, text("address"), number("limit"))
		if messages == nil {
			messages = []Summary{}
		}
		result = map[string]any{"notice": ThirdPartyNotice, "messages": messages}
	case "read_mail":
		result, err = r.Read(ctx, text("id"), flag("html"))
	case "keep_mailbox":
		days := number("days")
		if days <= 0 {
			return nil, errors.New("days must be 1 to 90")
		}
		result, err = r.Keep(ctx, text("address"), time.Duration(days)*24*time.Hour)
	case "release_mailbox":
		err = r.Release(ctx, text("address"))
		result = map[string]any{"released": strings.ToLower(text("address"))}
	default:
		return nil, fmt.Errorf("Mail has no tool %q", tool)
	}
	if err != nil {
		return nil, err
	}
	return json.Marshal(result)
}
