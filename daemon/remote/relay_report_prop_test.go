package remote

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"sync"
	"testing"
	"time"

	"pgregory.net/rapid"
)

// Bugs b6913ca93 and f669beba2: a newer relay report started while the one it
// replaced still had a request at the service (b6913ca93: at once; f669beba2:
// after cancelling that request at the client, while the service went on
// applying it), so the old relay could land last and the service kept it.
// Property: over any run of reports and service answers (in any order, taken
// or failed), the service never has two report requests in progress at once,
// requests arrive in report order, and once the newest report is taken the
// service holds the newest relay.
func TestPropRelayReportsLandInOrder(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		service := newPropRelayService()
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		reporter := &relayReporter{ctx: ctx, client: service, logf: func(string, ...any) {}, backoff: func(int) time.Duration { return 0 }}

		reported := 0
		taken := func() bool {
			service.mu.Lock()
			defer service.mu.Unlock()
			return service.taken[fmt.Sprint("r", reported)]
		}
		t.Repeat(map[string]func(*rapid.T){
			"report": func(t *rapid.T) {
				reported++
				reporter.report(fmt.Sprint("r", reported))
				service.settle(reported)
			},
			"answer": func(t *rapid.T) {
				if reported == 0 || taken() {
					t.Skip("nothing outstanding")
				}
				// The newest report is not taken: a request of it is at the
				// service or on its way.
				request := service.next(t, rapid.IntRange(0, 3).Draw(t, "which"))
				service.answer(request, rapid.Bool().Draw(t, "take"))
			},
			"await": func(t *rapid.T) {
				if reported == 0 || taken() {
					t.Skip("nothing outstanding")
				}
				service.next(t, 0) // a request of an outstanding report is at the service
			},
			"": func(t *rapid.T) {
				service.check(t)
			},
		})
		// The service takes whatever arrives until it has the newest report.
		for reported > 0 && !taken() {
			service.answer(service.next(t, 0), true)
		}
		service.check(t)
		service.mu.Lock()
		defer service.mu.Unlock()
		if want := fmt.Sprint("r", reported); reported > 0 && service.relay != want {
			t.Fatalf("the service keeps relay %q after the newest %q was taken", service.relay, want)
		}
	})
}

// propRelayService is the account service as the reporter meets it: a request
// arrives, stays in progress until the test answers it (applying it, or
// failing), and is applied even when the client stopped waiting for it.
type propRelayService struct {
	mu         sync.Mutex
	inProgress []*propRelayRequest
	arrived    chan struct{}
	relay      string
	taken      map[string]bool
	newest     int
	violation  string
}

type propRelayRequest struct {
	relay  string
	answer chan error
}

func newPropRelayService() *propRelayService {
	return &propRelayService{arrived: make(chan struct{}, 1000), taken: map[string]bool{}}
}

func (s *propRelayService) ReportRelay(ctx context.Context, relay string) error {
	request := &propRelayRequest{relay: relay, answer: make(chan error, 1)}
	s.mu.Lock()
	var n int
	fmt.Sscanf(relay, "r%d", &n)
	if s.violation == "" && len(s.inProgress) > 0 {
		s.violation = fmt.Sprintf("%s arrived while %s was still in progress", relay, s.inProgress[0].relay)
	}
	if s.violation == "" && n < s.newest {
		s.violation = fmt.Sprintf("%s arrived after r%d", relay, s.newest)
	}
	s.newest = max(s.newest, n)
	s.inProgress = append(s.inProgress, request)
	s.mu.Unlock()
	s.arrived <- struct{}{}
	select {
	case err := <-request.answer:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

// next is a request in progress (the which-th, wrapping), waiting for one to
// arrive.
func (s *propRelayService) next(t *rapid.T, which int) *propRelayRequest {
	deadline := time.After(5 * time.Second)
	for {
		s.mu.Lock()
		if len(s.inProgress) > 0 {
			request := s.inProgress[which%len(s.inProgress)]
			s.mu.Unlock()
			return request
		}
		s.mu.Unlock()
		select {
		case <-s.arrived:
		case <-deadline:
			t.Fatal("the newest report was never sent")
		}
	}
}

// settle gives a report a moment to reach the service: its request arrives,
// or it waits on an older one (then it does not arrive in the moment).
func (s *propRelayService) settle(report int) {
	for deadline := time.Now().Add(time.Millisecond); time.Now().Before(deadline); runtime.Gosched() {
		s.mu.Lock()
		arrived := s.newest >= report
		s.mu.Unlock()
		if arrived {
			return
		}
	}
}

func (s *propRelayService) answer(request *propRelayRequest, take bool) {
	s.mu.Lock()
	for i, r := range s.inProgress {
		if r == request {
			s.inProgress = append(s.inProgress[:i], s.inProgress[i+1:]...)
			break
		}
	}
	err := errors.New("service unavailable")
	if take {
		s.relay, s.taken[request.relay], err = request.relay, true, nil
	}
	s.mu.Unlock()
	request.answer <- err
}

func (s *propRelayService) check(t *rapid.T) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.violation != "" {
		t.Fatal(s.violation)
	}
}
