package link

import (
	"context"
	"log/slog"
	"math/rand/v2"
	"time"
)

// A computer registers with the relay of lowest round trip, but only when it
// connects. 12-11 23:52 the Hong Kong relay restarted for a few seconds, a Mac
// in Hong Kong fell back to Quebec, and stayed there for good, its writes
// stalling across the Pacific. Now a computer that registered while a relay
// could not be measured looks at that relay again every few minutes; once it
// answers clearly nearer, twice ReprobeSettle apart, the computer registers
// there, reports it (its hostname follows), and keeps the old registration for
// MoveDrain so clients still holding the old address are served.
const (
	defaultReprobeInterval = 3 * time.Minute
	defaultReprobeSettle   = time.Minute
	// Quebec is reached through the wildcard record (TTL 300), a later relay
	// through an exact one (TTL 60): the old route outlives both.
	defaultMoveDrain = 6 * time.Minute
	// A relay is nearer only by a clear margin, so two relays about as far
	// apart never trade the computer back and forth.
	nearerRatio  = 0.7
	nearerMargin = 20 * time.Millisecond
)

// relayRTTForTest is a relay's round trip in tests of the choice, in place of
// the measured one: on a busy machine that one says more about the machine.
var relayRTTForTest func(RelayCandidate) time.Duration

func relayRTT(candidate RelayCandidate, measured time.Duration) time.Duration {
	if relayRTTForTest == nil {
		return measured
	}
	return relayRTTForTest(candidate)
}

// nearer reports whether a relay measured at rtt is clearly nearer than one
// measured at current.
func nearer(rtt, current time.Duration) bool {
	return rtt < time.Duration(float64(current)*nearerRatio) && current-rtt >= nearerMargin
}

// relayWatch is what a computer knows of the relays it is not on.
type relayWatch struct {
	// unknown are the relays not yet seen healthy, by candidateKey.
	unknown map[string]RelayCandidate
	// nearerSince is when an unknown relay first answered nearer.
	nearerSince map[string]time.Time
}

func newRelayWatch(unknown []RelayCandidate) *relayWatch {
	watch := &relayWatch{unknown: map[string]RelayCandidate{}, nearerSince: map[string]time.Time{}}
	for _, candidate := range unknown {
		watch.unknown[candidateKey(candidate)] = candidate
	}
	return watch
}

// next is how long until the next look, and false when there is nothing to
// look at: every other relay is known healthy and not nearer.
func (watch *relayWatch) next(config ConnectorConfig) (time.Duration, bool) {
	if len(watch.unknown) == 0 {
		return 0, false
	}
	if len(watch.nearerSince) > 0 {
		return config.ReprobeSettle, true
	}
	// Jitter keeps the computers that fell back together from coming back
	// in lockstep.
	interval := config.ReprobeInterval
	return interval*4/5 + rand.N(interval*2/5+1), true
}

// serveRelays serves the registered relay until it fails, moving to a nearer
// one when watch finds it. The relay left keeps serving for MoveDrain.
func (connector *Connector) serveRelays(ctx context.Context, selected *registeredRelay, unknown []RelayCandidate) error {
	watch := newRelayWatch(unknown)
	serve := func(relay *registeredRelay) chan error {
		done := make(chan error, 1)
		go func() { done <- connector.runRegisteredRelay(ctx, relay) }()
		return done
	}
	done := serve(selected)
	for {
		var tick <-chan time.Time
		var timer *time.Timer
		if wait, ok := watch.next(connector.config); ok {
			timer = time.NewTimer(wait)
			tick = timer.C
		}
		select {
		case err := <-done:
			if timer != nil {
				timer.Stop()
			}
			return err
		case <-tick:
		}
		next := connector.lookAtRelays(ctx, selected, watch)
		if next == nil {
			continue
		}
		// The new route is up and reported before the old one goes.
		old, oldDone := selected, done
		selected = next
		connector.use(selected)
		logger.Info("relay moved to a nearer one",
			slog.String("from", old.candidate.Name), slog.String("to", selected.candidate.Name),
			slog.Duration("rtt_from", old.rtt.Round(time.Millisecond)), slog.Duration("rtt_to", selected.rtt.Round(time.Millisecond)),
			slog.Duration("old_route_kept", connector.config.MoveDrain))
		done = serve(selected)
		go connector.drain(ctx, old, oldDone)
		// The relay left is known healthy and farther: nothing more to see there.
		delete(watch.unknown, candidateKey(old.candidate))
	}
}

// drain keeps a relay that is no longer this computer's for MoveDrain, then
// closes its route. Streams already attached through it are their own
// connections and finish on their own.
func (connector *Connector) drain(ctx context.Context, relay *registeredRelay, done <-chan error) {
	timer := time.NewTimer(connector.config.MoveDrain)
	defer timer.Stop()
	select {
	case <-timer.C:
		_ = relay.conn.Close()
	case <-done:
		return
	case <-ctx.Done():
		// runRegisteredRelay closes its connection on ctx.
	}
	<-done
}

// lookAtRelays measures the relays not yet seen healthy, by registering with
// them as selectRelay does (never again with the relay the computer is on: a
// second registration there would replace the live one). It returns the
// registration to move to once a relay has answered nearer for ReprobeSettle.
func (connector *Connector) lookAtRelays(ctx context.Context, current *registeredRelay, watch *relayWatch) *registeredRelay {
	var move *registeredRelay
	for key, candidate := range watch.unknown {
		if ctx.Err() != nil {
			break
		}
		relay, err := registerRelay(ctx, connector.config, candidate, connector.auth, connector.identity)
		if err != nil {
			delete(watch.nearerSince, key)
			continue
		}
		if !nearer(relay.rtt, current.rtt) {
			// Healthy, and not nearer: the computer is where it should be.
			_ = relay.conn.Close()
			delete(watch.unknown, key)
			delete(watch.nearerSince, key)
			continue
		}
		since, seen := watch.nearerSince[key]
		if !seen {
			watch.nearerSince[key] = time.Now()
		}
		if !seen || time.Since(since) < connector.config.ReprobeSettle || (move != nil && move.rtt <= relay.rtt) {
			_ = relay.conn.Close()
			continue
		}
		if move != nil {
			_ = move.conn.Close()
		}
		move = relay
	}
	if move != nil {
		delete(watch.unknown, candidateKey(move.candidate))
		delete(watch.nearerSince, candidateKey(move.candidate))
	}
	return move
}
