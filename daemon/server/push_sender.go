package server

import (
	"context"
	"errors"
	"log/slog"
)

// pushQueueLength is how many phone notifications may wait for the one before
// them: a minute of Expo answering nothing (its 10 s limit per device) behind a
// busy computer's Workers. Past it a notification is given up, never waited for.
const pushQueueLength = 256

var errPushBacklog = errors.New("push backlog full")

// pushSender sends the phone notifications the event loop decided on, in the
// order it decided them, on a goroutine of its own. Each one is an HTTP call to
// Expo that may take up to 10 s per device on a slow or blocked network (seen
// 12-18: exp.host "unexpected EOF" and Client.Timeout); made on the event loop,
// it held every update behind it: the Work and Brain changes of the very
// Worker the notification was about reached no app until it returned, so the
// phone said "done" while the Mac and the phone itself still showed it running.
type pushSender struct {
	queue chan pushJob
}

type pushJob struct {
	send   func() error
	failed func(error)
}

func newPushSender() *pushSender {
	return &pushSender{queue: make(chan pushJob, pushQueueLength)}
}

func (p *pushSender) run(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case job := <-p.queue:
			if err := job.send(); err != nil && job.failed != nil {
				job.failed(err)
			}
		}
	}
}

// sendPush hands a notification to the sender and returns at once. failed
// hears why one did not go out (its own error, or a full backlog). A Server
// that is not running (one a test drives handler by handler) sends inline.
func (s *Server) sendPush(send func() error, failed func(error)) {
	sender := s.pushes
	if sender == nil {
		if err := send(); err != nil && failed != nil {
			failed(err)
		}
		return
	}
	select {
	case sender.queue <- pushJob{send: send, failed: failed}:
	default:
		pushLogger.Warn("push backlog full; notification given up", slog.Int("queued", pushQueueLength))
		if failed != nil {
			failed(errPushBacklog)
		}
	}
}
