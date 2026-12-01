package server

import (
	"context"
	"sync"
	"time"

	"github.com/daoleno/mewla/daemon/link"
)

// A view's two peers each need a TURN credential from the relay, and asking
// for them was the first thing a view did: the computer's offer waited on two
// control exchanges with the relay (up to 1.9 s on the owner's phone, 11-29).
// The credentials are made per request and last hours (12 h by default), so a
// few are asked for ahead, when a phone looks at Screen and after each view
// takes some, and a view takes those.

const (
	// turnPoolSize is how many credentials are kept ready: one view's two.
	turnPoolSize = 2
	// turnPoolMinLife is how long a kept credential must still last to be
	// given to a view.
	turnPoolMinLife = time.Hour
	// turnPoolFetchWait bounds one ask ahead.
	turnPoolFetchWait = 5 * time.Second
)

type turnPool struct {
	mu      sync.Mutex
	ready   []link.TURNCredentials
	filling bool
	// fetch asks the relay for one credential (link.TURN; tests replace it).
	fetch func(context.Context) (link.TURNCredentials, error)
	// fetched hears the TURN URLs of each credential asked ahead.
	fetched func(urls []string)
}

// urls are the TURN URLs of a credential kept ready (nil: none).
func (p *turnPool) urls() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.ready) == 0 {
		return nil
	}
	return p.ready[0].URLs
}

func (p *turnPool) ask(ctx context.Context) (link.TURNCredentials, error) {
	if p.fetch != nil {
		return p.fetch(ctx)
	}
	return link.TURN(ctx)
}

// take gives a credential kept ready, else asks the relay now; either way the
// pool is filled again behind it.
func (p *turnPool) take(ctx context.Context) (link.TURNCredentials, error) {
	now := time.Now()
	p.mu.Lock()
	for len(p.ready) > 0 {
		creds := p.ready[0]
		p.ready = p.ready[1:]
		if creds.ExpiresAt.Sub(now) > turnPoolMinLife {
			p.mu.Unlock()
			p.warm()
			return creds, nil
		}
	}
	p.mu.Unlock()
	creds, err := p.ask(ctx)
	if err == nil {
		p.warm()
	}
	return creds, err
}

// warm fills the pool in the background; a relay that has no TURN, or none,
// leaves it empty.
func (p *turnPool) warm() {
	p.mu.Lock()
	if p.filling || len(p.ready) >= turnPoolSize {
		p.mu.Unlock()
		return
	}
	p.filling = true
	p.mu.Unlock()
	go func() {
		defer func() {
			p.mu.Lock()
			p.filling = false
			p.mu.Unlock()
		}()
		for {
			p.mu.Lock()
			full := len(p.ready) >= turnPoolSize
			p.mu.Unlock()
			if full {
				return
			}
			ctx, cancel := context.WithTimeout(context.Background(), turnPoolFetchWait)
			creds, err := p.ask(ctx)
			cancel()
			if err != nil {
				return
			}
			p.mu.Lock()
			p.ready = append(p.ready, creds)
			fetched := p.fetched
			p.mu.Unlock()
			if fetched != nil {
				fetched(creds.URLs)
			}
		}
	}()
}
