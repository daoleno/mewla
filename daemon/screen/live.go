package screen

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/jpeg"
	"time"

	"github.com/daoleno/mewla/daemon/modelfacts"
	xdraw "golang.org/x/image/draw"
)

// A model takes in the screen one of two ways (modelfacts.ScreenInput): a
// picture per turn, through the computer tool's screenshot loop, or as a live
// feed it watches while it works. Which one is the model's, never a setting:
// the daemon reads it off the model a Worker runs. A Worker on a streaming
// model gets a Feed: the newest picture whenever the screen changes, and an
// action channel. Every action passes the gates the computer tool's do (Stop,
// the agents switch, a locked screen, the screen slot, the person's input
// told, the audit) and the frame check against the picture it names; the feed
// itself is Stop's to end.

// ErrNotStreaming is the answer to a feed for a Worker whose model takes the
// screen as pictures, one per turn.
var ErrNotStreaming = errors.New("this Worker's model takes the screen as screenshots, one per turn: use the computer tool")

// feedFrames is how many of a feed's pictures are kept for its actions to
// name: a streaming model decides on a picture a few frames old.
const feedFrames = 8

// SetWorkerLiveInput tells the Service what each Worker's model takes in
// live (by the model it runs).
func (s *Service) SetWorkerLiveInput(of func(worker string) modelfacts.LiveInput) {
	s.agentMu.Lock()
	defer s.agentMu.Unlock()
	s.liveInput = of
}

// LiveInputFor is what the Worker's model takes in live: frames unless its
// model is declared otherwise.
func (s *Service) LiveInputFor(worker string) modelfacts.LiveInput {
	s.agentMu.Lock()
	of := s.liveInput
	s.agentMu.Unlock()
	if of == nil {
		return modelfacts.LiveInput{Screen: modelfacts.ScreenFrames}
	}
	in := of(worker)
	if in.Screen == "" {
		in.Screen = modelfacts.ScreenFrames
	}
	return in
}

// Feed is a Worker's live feed of the screen.
type Feed struct {
	s      *Service
	worker string
	agent  *agentSession
	ctx    context.Context
	done   func()
	sent   uint64
}

// FeedFrame is one picture of the feed: its frame number, which an action
// decided on it names, a JPEG at the agent's scale, and what the person did at
// the computer since the last one (never what they typed).
type FeedFrame struct {
	ID            uint64
	Image         []byte
	Width, Height int
	At            time.Time
	Heard         string
}

// OpenFeed opens the Worker's live feed, which only a Worker on a streaming
// model has. It ends with Close, with the person's Stop (Next then says so),
// or when agents may no longer use the screen.
func (s *Service) OpenFeed(ctx context.Context, worker string) (*Feed, error) {
	if s.LiveInputFor(worker).Screen != modelfacts.ScreenStream {
		return nil, ErrNotStreaming
	}
	if err := s.agentBlocked(); err != nil {
		return nil, err
	}
	// The feed is a call that lasts: a Stop ends it as it ends any action under way.
	callCtx, done, err := s.beginCall(context.WithoutCancel(ctx), worker)
	if err != nil {
		return nil, err
	}
	if _, err := s.AgentReady(callCtx); err != nil {
		done()
		return nil, err
	}
	agent, err := s.agentFor(callCtx, worker)
	if err != nil {
		done()
		return nil, err
	}
	s.frames.keepFrames(worker, feedFrames)
	select {
	case <-agent.ready:
	case <-time.After(agentFirstFrame):
		agent.endUse()
		done()
		return nil, errors.New("the screen did not answer in time")
	case <-callCtx.Done():
		agent.endUse()
		done()
		return nil, context.Cause(callCtx)
	}
	return &Feed{s: s, worker: worker, agent: agent, ctx: callCtx, done: func() { agent.endUse(); done() }}, nil
}

// Next waits for the screen to differ from the last picture sent and sends
// the newest: a model that reads slowly skips pictures, it never gets a
// backlog, and the capture never waits for it.
func (f *Feed) Next(ctx context.Context) (FeedFrame, error) {
	a := f.agent
	for {
		if err := context.Cause(f.ctx); err != nil {
			return FeedFrame{}, err
		}
		a.mu.Lock()
		seq, changed, frameErr := a.seq, a.changed, a.frameErr
		var frame *shownFrame
		var at time.Time
		if frameErr == nil && seq > f.sent && a.latest != nil {
			bounds := a.latest.Rect
			a.scale = max(1, float64(max(bounds.Dx(), bounds.Dy()))/AgentLongEdge)
			w, h := a.agentSize()
			dst := image.NewRGBA(image.Rect(0, 0, w, h))
			xdraw.ApproxBiLinear.Scale(dst, dst.Rect, a.latest, bounds, xdraw.Src, nil)
			frame = &shownFrame{img: dst, scale: a.scale, bounds: bounds}
			at = a.latestAt
		}
		a.mu.Unlock()
		if frameErr != nil {
			if errors.Is(frameErr, ErrCaptureStopped) {
				frameErr = ErrDisplayAsleep
			}
			return FeedFrame{}, frameErr
		}
		if frame != nil {
			f.sent = seq
			frame.id = f.s.frames.id()
			frame.front = a.frontPID(ctx)
			var out bytes.Buffer
			if err := jpeg.Encode(&out, frame.img, &jpeg.Options{Quality: 70}); err != nil {
				return FeedFrame{}, err
			}
			f.s.frames.answered(f.worker, frame)
			return FeedFrame{ID: frame.id, Image: out.Bytes(), Width: frame.img.Rect.Dx(), Height: frame.img.Rect.Dy(), At: at, Heard: a.heard()}, nil
		}
		select {
		case <-changed:
		case <-ctx.Done():
			return FeedFrame{}, ctx.Err()
		case <-f.ctx.Done():
			return FeedFrame{}, context.Cause(f.ctx)
		case <-a.ctx.Done():
			return FeedFrame{}, context.Cause(a.ctx)
		}
	}
}

// Act performs one action decided on a picture of the feed, which it must
// name (Frame). It answers in text; the feed shows what it did. An action
// whose place changed since its picture is not sent (dropped, with why).
func (f *Feed) Act(ctx context.Context, action AgentAction) (AgentResult, error) {
	if action.Frame == 0 && len(aimsAt(action)) > 0 {
		return AgentResult{}, errors.New("an action from the live feed names the frame it was decided on")
	}
	if err := context.Cause(f.ctx); err != nil {
		return AgentResult{}, err
	}
	action.noShot = true
	result, err := f.s.call(ctx, f.worker, action, false)
	if result.dropped {
		// The feed shows the screen as it is now; its picture here is not needed.
		result.Image, result.Width, result.Height = nil, 0, 0
	}
	return result, err
}

// Close ends the feed.
func (f *Feed) Close() { f.done() }
