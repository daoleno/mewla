package friends

import (
	"context"
	"net/http"
	"net/http/httptrace"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// A new TLS connection to the service costs a computer far from it several
// round trips: from Chengdu to Quebec about 2 s, against 0.3 s over one that
// is already open. So reads, which may be sent twice, go over connections kept
// for the process, and the notifier's read once a minute keeps one warm.
//
// keptIdle lets go of a connection before the service does (110 s in
// mewla-account), so a call never starts on one just closed.
const keptIdle = 100 * time.Second

// keptSilence is how long a reused connection may take to begin its answer
// before it is taken for dead (the computer slept, or changed networks).
var keptSilence = 3 * time.Second

// kept holds one transport per trusted CA of the service.
var kept struct {
	sync.Mutex
	byCA map[string]*http.Transport
}

// keptClient is fresh with connections kept for the process: the same trust
// and time limit.
func keptClient(caPEM string, fresh *http.Client) *http.Client {
	base, ok := fresh.Transport.(*http.Transport)
	if !ok {
		return nil
	}
	caPEM = strings.TrimSpace(caPEM)
	kept.Lock()
	defer kept.Unlock()
	transport := kept.byCA[caPEM]
	if transport == nil {
		transport = base.Clone()
		transport.IdleConnTimeout = keptIdle
		// A connection whose other end is gone is found and closed while idle.
		transport.HTTP2 = &http.HTTP2Config{SendPingTimeout: 30 * time.Second, PingTimeout: 10 * time.Second}
		if kept.byCA == nil {
			kept.byCA = map[string]*http.Transport{}
		}
		kept.byCA[caPEM] = transport
	}
	return &http.Client{Transport: transport, Timeout: fresh.Timeout}
}

// overKept is send over a kept connection. silent means a reused one gave no
// answer in keptSilence: it is closed with the other idle ones, and the caller
// sends again over a new one.
func (c *Client) overKept(ctx context.Context, method, path string, isJSON bool, raw []byte) (payload []byte, silent bool, err error) {
	attempt, cancel := context.WithCancel(ctx)
	defer cancel()
	var gaveUp atomic.Bool
	var timer *time.Timer
	var lock sync.Mutex
	stop := func() {
		lock.Lock()
		defer lock.Unlock()
		if timer != nil {
			timer.Stop()
		}
	}
	defer stop()
	traced := httptrace.WithClientTrace(attempt, &httptrace.ClientTrace{
		GotConn: func(info httptrace.GotConnInfo) {
			if !info.Reused {
				return
			}
			stop()
			lock.Lock()
			defer lock.Unlock()
			timer = time.AfterFunc(keptSilence, func() {
				gaveUp.Store(true)
				cancel()
			})
		},
		GotFirstResponseByte: stop,
	})
	payload, err = c.send(traced, c.Kept, method, path, isJSON, raw)
	if err != nil && gaveUp.Load() && ctx.Err() == nil {
		c.Kept.CloseIdleConnections()
		return nil, true, nil
	}
	return payload, false, err
}
