package screencast

import (
	"encoding/binary"
	"fmt"
	"math/rand"
	"os"
	"sort"
	"sync"
	"testing"
	"time"
)

// keepApart re-spaces only presses the link bunched: it never makes a press later than the person's own
// timing after the press before it, so no press waits past the latency the link already gave that one.
// Keys never wait, and a pointer move waits only for the press it came after.
func TestKeepApartAddsNoLatencyBeyondTheLinks(t *testing.T) {
	r := keepApartRun(t, rand.New(rand.NewSource(1)), linkProfile{oneWay: 20 * time.Millisecond, jitter: 4 * time.Millisecond}, 12, 120*time.Millisecond, true)
	for i, p := range r.presses {
		if p.added > 60*time.Millisecond {
			t.Fatalf("press %d on a steady link waited %v after it arrived", i, p.added)
		}
	}
	if r.keyWait > 60*time.Millisecond {
		t.Fatalf("a key waited %v", r.keyWait)
	}
	// One press held up by a loss, then the person goes on tapping elsewhere: no tap after it waits.
	r = keepApartRun(t, rand.New(rand.NewSource(3)), linkProfile{oneWay: 20 * time.Millisecond, jitter: 4 * time.Millisecond, loss: 0.25, rto: 250 * time.Millisecond}, 12, 150*time.Millisecond, false)
	for i, p := range r.presses {
		if p.added > 60*time.Millisecond {
			t.Fatalf("press %d elsewhere waited %v after it arrived", i, p.added)
		}
	}
}

// MEWLA_MEASURE_KEEPAPART=1 prints keepApart's added delay on the study's link profiles
// (mewla-skydive-1215 E3: direct, 4G-like, weak) for fast and spaced taps.
func TestMeasureKeepApart(t *testing.T) {
	if os.Getenv("MEWLA_MEASURE_KEEPAPART") == "" {
		t.Skip("measurement: set MEWLA_MEASURE_KEEPAPART=1")
	}
	links := []struct {
		name string
		link linkProfile
	}{
		{"direct", linkProfile{oneWay: time.Millisecond, jitter: time.Millisecond}},
		{"4G 20ms 0.5%", linkProfile{oneWay: 20 * time.Millisecond, jitter: 5 * time.Millisecond, loss: 0.005, rto: 250 * time.Millisecond}},
		{"weak 75ms 2%", linkProfile{oneWay: 75 * time.Millisecond, jitter: 15 * time.Millisecond, loss: 0.02, rto: 400 * time.Millisecond}},
	}
	for _, l := range links {
		for _, gap := range []time.Duration{150 * time.Millisecond, 400 * time.Millisecond, 1200 * time.Millisecond} {
			for _, same := range []bool{false, true} {
				keepApartReport(t, l.name, l.link, gap, same)
			}
		}
	}
}

func keepApartReport(t *testing.T, name string, link linkProfile, gap time.Duration, same bool) {
	{
		{
			r := keepApartRun(t, rand.New(rand.NewSource(7)), link, 60, gap, same)
			var added, e2e []time.Duration
			worse := 0
			for i, p := range r.presses {
				added = append(added, p.added)
				e2e = append(e2e, p.passed-p.made)
				// Later than both its own arrival and the person's spacing after the press before it.
				if i > 0 && p.passed-p.arrived > time.Millisecond && p.passed-p.made > r.presses[i-1].passed-r.presses[i-1].made+2*time.Millisecond {
					worse++
				}
			}
			fmt.Printf("KEEPAPART link=%q gap=%v same-place=%v presses=%d added p50=%v p95=%v max=%v e2e p50=%v p95=%v later-than-previous=%d key-wait-max=%v move-wait-max=%v\n",
				name, gap, same, len(r.presses), pct(added, .5), pct(added, .95), pct(added, 1), pct(e2e, .5), pct(e2e, .95), worse, r.keyWait, r.moveWait)
		}
	}
}

type linkProfile struct {
	oneWay, jitter time.Duration
	loss           float64
	rto            time.Duration
}

type pressTiming struct {
	made, arrived, passed, added time.Duration
}

type keepApartResult struct {
	presses           []pressTiming
	keyWait, moveWait time.Duration
}

// keepApartRun has the person tap n times gap apart (±20%), at one place or each elsewhere, through a reliable, ordered link: a message
// lost is sent again after rto and the ones behind it wait (head of line). Each tap is followed by a key
// and a pointer move, through the same paths as a viewer's. Times are from the run's start.
func keepApartRun(t *testing.T, rng *rand.Rand, link linkProfile, n int, gap time.Duration, samePlace bool) keepApartResult {
	t.Helper()
	type msg struct {
		at   time.Duration
		data []byte
		kind byte // 'p' press, 'k' key, 'm' move
		idx  int
	}
	var msgs []msg
	made := time.Duration(0)
	var seq uint32
	var madeAt []time.Duration
	lastArrive := time.Duration(0)
	for i := 0; i < n; i++ {
		made += gap + time.Duration((rng.Float64()-0.5)*0.4*float64(gap))
		madeAt = append(madeAt, made)
		delay := link.oneWay + time.Duration(rng.Float64()*float64(link.jitter))
		if link.loss > 0 && rng.Float64() < link.loss {
			delay += link.rto
		}
		arrive := max(made+delay, lastArrive) // ordered: never before the one sent earlier
		lastArrive = arrive
		seq++
		press := binary.BigEndian.AppendUint32(nil, seq)
		press = append(press, 249, 0, 0, 0)
		press = binary.BigEndian.AppendUint32(press, uint32(made/time.Millisecond))
		x, y := uint16(10), uint16(20)
		if !samePlace {
			x, y = uint16(40+rng.Intn(1200)), uint16(40+rng.Intn(700))
		}
		press = append(press, 5, 1)
		press = binary.BigEndian.AppendUint16(press, x)
		press = binary.BigEndian.AppendUint16(press, y)
		press = append(press, 5, 0)
		press = binary.BigEndian.AppendUint16(press, x)
		press = binary.BigEndian.AppendUint16(press, y)
		msgs = append(msgs, msg{at: arrive, data: press, kind: 'p', idx: i})
		seq++
		key := binary.BigEndian.AppendUint32(nil, seq)
		key = append(key, 4, 1, 0, 0, 0, 0, 0, 0x61)
		keyArrive := max(made+10*time.Millisecond+delay, lastArrive)
		lastArrive = keyArrive
		msgs = append(msgs, msg{at: keyArrive, data: key, kind: 'k', idx: i})
		// The move channel is unordered and never resent: it may come before the press it followed.
		move := binary.BigEndian.AppendUint32(nil, seq)
		move = append(move, 0, 30, 0, 40)
		msgs = append(msgs, msg{at: made + 20*time.Millisecond + link.oneWay, data: move, kind: 'm', idx: i})
	}
	sort.SliceStable(msgs, func(i, j int) bool { return msgs[i].at < msgs[j].at })

	var mu sync.Mutex
	passed := make([]time.Duration, n)
	start := time.Now()
	s := &Session{cfg: Config{Input: func(m []byte) error {
		if m[0] == 5 && m[1] == 1 {
			mu.Lock()
			for i := range passed {
				if passed[i] == 0 {
					passed[i] = time.Since(start)
					break
				}
			}
			mu.Unlock()
		}
		return nil
	}}}
	var result keepApartResult
	// The reliable channel is handled in order, one message after another; moves on their own.
	reliable := make(chan msg, len(msgs))
	done := make(chan struct{})
	go func() {
		defer close(done)
		for m := range reliable {
			began := time.Now()
			s.reliable(m.data)
			if m.kind == 'k' {
				result.keyWait = max(result.keyWait, time.Since(began))
			}
		}
	}()
	var moves sync.WaitGroup
	for _, m := range msgs {
		if d := m.at - time.Since(start); d > 0 {
			time.Sleep(d)
		}
		if m.kind == 'm' {
			moves.Add(1)
			go func(data []byte) {
				defer moves.Done()
				began := time.Now()
				s.move(data)
				mu.Lock()
				result.moveWait = max(result.moveWait, time.Since(began))
				mu.Unlock()
			}(m.data)
			continue
		}
		if m.kind == 'p' {
			mu.Lock()
			result.presses = append(result.presses, pressTiming{made: madeAt[m.idx], arrived: time.Since(start)})
			mu.Unlock()
		}
		reliable <- m
	}
	close(reliable)
	<-done
	moves.Wait()
	for i := range result.presses {
		result.presses[i].passed = passed[i]
		result.presses[i].added = max(0, passed[i]-result.presses[i].arrived)
	}
	return result
}

func pct(d []time.Duration, p float64) time.Duration {
	if len(d) == 0 {
		return 0
	}
	s := append([]time.Duration(nil), d...)
	sort.Slice(s, func(i, j int) bool { return s[i] < s[j] })
	return s[int(p*float64(len(s)-1))].Round(time.Millisecond)
}
