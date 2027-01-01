package watcher

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"time"

	"github.com/daoleno/mewla/daemon/applog"
	"github.com/daoleno/mewla/daemon/atomicfile"
	"github.com/daoleno/mewla/daemon/lazyre"
)

// Account errors still escalate on their own. Only repeated refusals of
// the family make a bad login (as opposed to a bad request) an outage.
func accountRefusal(f ProviderActivityError) bool {
	switch strings.ToLower(strings.TrimSpace(f.Code)) {
	case "billing_error", "authentication_failed", "authentication_error", "unauthorized", "usage_limit_exceeded", "quota_exceeded", "invalid_grant", "auth_unavailable":
		return true
	}
	return f.HTTPStatus == 401 || f.HTTPStatus == 402 || f.HTTPStatus == 403
}

func familyRefusal(f ProviderActivityError) bool {
	return ClassifyProviderError(f) == ProviderErrorTransient || accountRefusal(f)
}

// HoldProviderError keeps a refusal for replay while its family is down.
func HoldProviderError(f ProviderActivityError, unavailable bool) bool {
	return ClassifyProviderError(f) == ProviderErrorTransient || unavailable && accountRefusal(f)
}

// Only extract the advertised delay from a classified refusal. Never show
// or keep the upstream error text in a notification.
var accountHint = lazyre.New(`(?i)\b(?:auth_unavailable|invalid_grant)\b`)
var retryDelay = lazyre.New(`(?i)\bretry[ -]after[: ]+((?:[0-9]+(?:\.[0-9]+)?(?:ms|h|m|s))+|[0-9]+)\b`)

func retryUntil(message string, at time.Time) time.Time {
	m := retryDelay.FindStringSubmatch(message)
	if m == nil {
		return time.Time{}
	}
	value := strings.ToLower(m[1])
	if last := value[len(value)-1]; last >= '0' && last <= '9' {
		value += "s"
	}
	d, err := time.ParseDuration(value)
	if err != nil || d <= 0 {
		return time.Time{}
	}
	return at.Add(d)
}

// PersistProviderOutages runs before the first poll. Only confirmed outages
// and their recovery windows survive a restart, never raw causes.
func (w *Watcher) PersistProviderOutages(path string) error {
	a := w.availability()
	a.mu.Lock()
	defer a.mu.Unlock()
	a.path = path
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	var saved map[string]providerAvailabilityState
	if err := json.Unmarshal(data, &saved); err != nil {
		return err
	}
	a.state = make(map[string]*providerAvailabilityState)
	for family, st := range saved {
		st.lastOK = st.Ended
		st.cause = st.Kind
		a.state[family] = &st
	}
	return nil
}

func (a *providerAvailability) saveLocked() {
	if a.path == "" {
		return
	}
	saved := map[string]*providerAvailabilityState{}
	for family, st := range a.state {
		if st.active() || !st.Ended.IsZero() {
			saved[family] = st
		}
	}
	data, err := json.Marshal(saved)
	if err == nil {
		err = atomicfile.Write(a.path, data, 0600)
	}
	if err != nil {
		logger.Warn("could not keep provider outages", applog.Err(err))
	}
}

// ProviderChanged makes the next held request the probe. A settings change
// alone cannot declare success.
func (w *Watcher) ProviderChanged(family string) {
	a := w.availability()
	a.mu.Lock()
	defer a.mu.Unlock()
	if st := a.state[family]; st.active() {
		st.Next = a.clock()
		st.Probes = 0
		a.saveLocked()
		if a.listener != nil {
			go a.listener()
		}
	}
}

// ProviderNotice has only the facts that can be shown on a lock screen.
type ProviderNotice struct {
	Provider            string
	Since, Until, Ended time.Time
	Account             bool
}

func (st *providerAvailabilityState) notice(family string, now time.Time) (ProviderNotice, bool) {
	if now.Before(st.Retry) {
		return ProviderNotice{}, false
	}
	if st.active() {
		// A generic timeout needs another refusal half an hour in. Silence
		// alone says nothing about whether a network problem has cleared.
		known := st.Account || st.Until.After(now)
		due := now.Sub(st.Since) >= 3*time.Minute && (known || st.LastErr.Sub(st.Since) >= 30*time.Minute)
		n := ProviderNotice{Provider: family, Since: st.Since, Account: st.Account}
		if st.Until.After(now) {
			n.Until = st.Until
		}
		return n, !st.Told && due
	}
	return ProviderNotice{Provider: family, Since: st.PreviousSince, Ended: st.Ended}, st.Told && !st.Ended.IsZero() && now.Sub(st.Ended) >= time.Minute && !st.LastErr.After(st.Ended)
}

// One sender, outside the poll and its mutex. An answer arriving during a
// send must still get its recovery notice if that send succeeded.
func (a *providerAvailability) tell(now time.Time, send func(ProviderNotice) error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for family, st := range a.state {
		notice, ok := st.notice(family, now)
		if !ok {
			continue
		}
		a.mu.Unlock()
		err := send(notice)
		a.mu.Lock()
		if err == nil {
			st.Told = notice.Ended.IsZero()
			st.Retry = time.Time{}
		} else if st.active() == notice.Ended.IsZero() {
			st.Retry = now.Add(5 * time.Minute)
		}
		a.saveLocked()
	}
}

func (w *Watcher) RunProviderNotices(ctx context.Context, send func(ProviderNotice) error) error {
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case now := <-ticker.C:
			w.availability().tell(now, send)
		}
	}
}
