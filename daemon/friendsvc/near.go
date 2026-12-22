package friendsvc

import (
	"context"
	"log/slog"
	"net/http"
	"strings"
	"sync/atomic"
	"time"
)

// NearPictures is a second host of the same pictures, near the people whose
// computers use one relay (daemon/nearmedia). They get its address, with the
// pictures' own one as the fallback, for as long as it answers; everyone else
// gets the pictures' own address.
type NearPictures struct {
	// Relay is the name of the relay (mewla-account -relay name=…).
	Relay string
	// BaseURL is where the pictures are read, for example
	// https://friends-media-hk.mewla.ai.
	BaseURL string
	HTTP    *http.Client

	up atomic.Bool
}

const (
	nearProbeEvery = 20 * time.Second
	nearProbeWait  = 5 * time.Second
	// nearProbesDown is how many probes in a row fail before the address is
	// no longer handed out. One lost packet is not an outage.
	nearProbesDown = 2
)

// Watch probes the host until ctx ends. Nobody gets its address before the
// first good answer.
func (n *NearPictures) Watch(ctx context.Context) {
	ticker := time.NewTicker(nearProbeEvery)
	defer ticker.Stop()
	failed := 0
	for {
		if n.probe(ctx) {
			failed = 0
			if !n.up.Swap(true) {
				logger.Info("near pictures are up", slog.String("host", n.BaseURL))
			}
		} else if failed++; failed >= nearProbesDown && ctx.Err() == nil && n.up.Swap(false) {
			logger.Warn("near pictures are down", slog.String("host", n.BaseURL))
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (n *NearPictures) probe(ctx context.Context) bool {
	ctx, cancel := context.WithTimeout(ctx, nearProbeWait)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(n.BaseURL, "/")+"/healthz", nil)
	if err != nil {
		return false
	}
	client := n.HTTP
	if client == nil {
		client = http.DefaultClient
	}
	response, err := client.Do(request)
	if err != nil {
		return false
	}
	response.Body.Close()
	return response.StatusCode == http.StatusOK
}

type relayKey struct{}

// withRelay notes the relay of the computer a request came from.
func withRelay(ctx context.Context, relay string) context.Context {
	return context.WithValue(ctx, relayKey{}, relay)
}

// pictureURL is where the computer of ctx reads a picture, and where it reads
// it when that fails ("" when there is only one place).
func (s *Service) pictureURL(ctx context.Context, key string) (url, fallback string) {
	own := s.config.Media.URL(key)
	near := s.config.Near
	if relay, _ := ctx.Value(relayKey{}).(string); near == nil || relay == "" || relay != near.Relay || !near.up.Load() {
		return own, ""
	}
	return strings.TrimRight(near.BaseURL, "/") + "/" + key, own
}
