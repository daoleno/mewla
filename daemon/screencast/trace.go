package screencast

import (
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/pion/webrtc/v4"
)

// pathTrace is how a view's path came about, for the daemon's "view ice" log
// line: the candidates each end gave by kind, ICE's and the link's states,
// the pairs the view was on, and at the end every pair's checks. Kinds and
// counts only, never an address.
type pathTrace struct {
	mu     sync.Mutex
	start  time.Time
	local  map[string]int
	remote map[string]int
	events []string
	final  string
	done   chan struct{}
}

func newPathTrace() *pathTrace {
	return &pathTrace{start: time.Now(), local: map[string]int{}, remote: map[string]int{}, done: make(chan struct{})}
}

func (t *pathTrace) at() string {
	return time.Since(t.start).Round(10 * time.Millisecond).String()
}

// event notes one moment ("ice:checking", "pair:host/prflx,near/near,v4").
func (t *pathTrace) event(name string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(t.events) < 40 {
		t.events = append(t.events, name+"@"+t.at())
	}
}

func (t *pathTrace) candidate(mine bool, kind string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	counts := t.remote
	if mine {
		counts = t.local
	}
	if counts[kind] == 0 {
		side := "theirs"
		if mine {
			side = "mine"
		}
		if len(t.events) < 40 {
			t.events = append(t.events, side+":"+kind+"@"+t.at())
		}
	}
	counts[kind]++
}

// finish takes the pair table from pc (before it closes), once.
func (t *pathTrace) finish(pc *webrtc.PeerConnection) {
	t.mu.Lock()
	defer t.mu.Unlock()
	select {
	case <-t.done:
		return
	default:
	}
	var b strings.Builder
	fmt.Fprintf(&b, "mine=%s theirs=%s events=%s", counts(t.local), counts(t.remote), orNone(strings.Join(t.events, ",")))
	table, udpBest := pairTable(pc)
	fmt.Fprintf(&b, " pairs=%s udp_best=%s", orNone(table), orNone(udpBest))
	t.final = b.String()
	close(t.done)
}

// report is the trace's line (waiting a moment for the session's end to take it).
func (t *pathTrace) report() string {
	select {
	case <-t.done:
	case <-time.After(2 * time.Second):
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.final == "" {
		return fmt.Sprintf("mine=%s theirs=%s events=%s pairs=?", counts(t.local), counts(t.remote), orNone(strings.Join(t.events, ",")))
	}
	return t.final
}

func counts(m map[string]int) string {
	var parts []string
	for kind, n := range m {
		parts = append(parts, fmt.Sprintf("%s:%d", kind, n))
	}
	sort.Strings(parts)
	return orNone(strings.Join(parts, ","))
}

func orNone(s string) string {
	if s == "" {
		return "none"
	}
	return s
}

// pairTable is every pair's kinds and checks ("host/near>prflx/near:succeeded:nominated:12/12/14:21ms:rx340"):
// state, nominated or not, the checks sent, answered and received, the round
// trip, and the viewer's packets (media feedback, input) that came in on it;
// the pairs that answered most first, at most 12. udpBest is the row of the
// UDP pair that answered most (on a view over TCP: why UDP lost, in one read).
func pairTable(pc *webrtc.PeerConnection) (table, udpBest string) {
	stats := pc.GetStats()
	type row struct {
		text      string
		responses uint64
		udp       bool
	}
	var rows []row
	for _, v := range stats {
		p, ok := v.(webrtc.ICECandidatePairStats)
		if !ok {
			continue
		}
		nominated := "-"
		if p.Nominated {
			nominated = "nominated"
		}
		rtt := "-"
		if p.CurrentRoundTripTime > 0 {
			rtt = fmt.Sprintf("%.0fms", p.CurrentRoundTripTime*1000)
		}
		rows = append(rows, row{
			text: fmt.Sprintf("%s>%s:%s:%s:%d/%d/%d:%s:rx%d", statsKind(stats, p.LocalCandidateID), statsKind(stats, p.RemoteCandidateID),
				p.State, nominated, p.RequestsSent, p.ResponsesReceived, p.RequestsReceived, rtt, p.PacketsReceived),
			responses: p.ResponsesReceived,
			udp:       statsProtocol(stats, p.LocalCandidateID) != "tcp" && statsProtocol(stats, p.RemoteCandidateID) != "tcp",
		})
	}
	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i].responses != rows[j].responses {
			return rows[i].responses > rows[j].responses
		}
		return rows[i].text < rows[j].text
	})
	var parts []string
	for i, r := range rows {
		if i == 12 {
			parts = append(parts, fmt.Sprintf("+%d", len(rows)-12))
			break
		}
		parts = append(parts, r.text)
	}
	for _, r := range rows {
		if r.udp {
			udpBest = r.text
			break
		}
	}
	return strings.Join(parts, ","), udpBest
}

// statsProtocol is a candidate's transport ("udp", "tcp") in a stats report.
func statsProtocol(stats webrtc.StatsReport, id string) string {
	c, _ := stats[id].(webrtc.ICECandidateStats)
	return c.Protocol
}

// statsKind is candidateKind for a candidate in a stats report, by its id,
// with "/tcp" for one over TCP ("host/near/tcp").
func statsKind(stats webrtc.StatsReport, id string) string {
	if c, ok := stats[id].(webrtc.ICECandidateStats); ok {
		kind := candidateKind(c.CandidateType.String(), c.IP)
		if c.Protocol == "tcp" {
			kind += "/tcp"
		}
		if c.CandidateType == webrtc.ICECandidateTypeRelay && c.RelayProtocol != "" {
			kind += "/" + c.RelayProtocol // how this end reaches its relay: udp, tcp, tls
		}
		return kind
	}
	return "none"
}
