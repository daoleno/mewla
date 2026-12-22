package screen

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/modelfacts"
)

// A fake streaming model: it watches the feed, finds the blue target and clicks it, naming the picture it
// decided on. The page moves the target when it is hit.
func TestAStreamingModelWorksTheLiveFeed(t *testing.T) {
	s, backend, dir := newAgentService(t)
	undo := modelfacts.DeclareLiveInput("fake", "fake-stream", modelfacts.LiveInput{Screen: modelfacts.ScreenStream, Audio: true})
	defer undo()
	models := map[string]string{"%stream": "fake-stream", "%frames": "claude-sonnet-5-6"}
	s.SetWorkerLiveInput(func(worker string) modelfacts.LiveInput { return modelfacts.LiveInputOf("fake", models[worker]) })

	if _, err := s.OpenFeed(context.Background(), "%frames"); !errors.Is(err, ErrNotStreaming) {
		t.Fatalf("a Worker on a screenshot model got a feed: %v", err)
	}
	if got := s.LiveInputFor("%stream"); got.Screen != modelfacts.ScreenStream || !got.Audio {
		t.Fatalf("live input %+v", got)
	}

	cells := []image.Point{{300, 200}, {900, 500}, {200, 650}, {1100, 150}, {640, 400}}
	var at atomic.Int32
	backend.Paint(targetAt(cells[0]), paintBlue)
	backend.AfterPointer = func(int) {
		pointers, _ := backend.Snapshot()
		last := pointers[len(pointers)-1]
		cur := cells[int(at.Load())%len(cells)]
		if last.Buttons&1 != 0 && image.Pt(last.X, last.Y).In(targetAt(cur)) {
			n := at.Add(1)
			go func() {
				backend.Paint(targetAt(cur), color0)
				backend.Paint(targetAt(cells[int(n)%len(cells)]), paintBlue)
			}()
		}
	}
	defer func() { backend.AfterPointer = nil }()

	feed, err := s.OpenFeed(context.Background(), "%stream")
	if err != nil {
		t.Fatal(err)
	}
	defer feed.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	hits, dropped := 0, 0
	for hits < 4 {
		frame, err := feed.Next(ctx)
		if err != nil {
			t.Fatalf("next after %d hits: %v", hits, err)
		}
		p, ok := findBlue(t, frame.Image)
		if !ok {
			continue
		}
		before := at.Load()
		result, err := feed.Act(ctx, AgentAction{Action: "left_click", Coordinate: []int{p.X, p.Y}, Frame: frame.ID})
		if err != nil {
			t.Fatal(err)
		}
		if result.dropped {
			dropped++
			continue
		}
		if len(result.Image) != 0 {
			t.Fatal("a feed's action answered with a picture")
		}
		waitFor(t, func() bool { return at.Load() > before })
		hits++
	}

	// A click decided on a picture from before the target moved is not sent.
	old, err := feed.Next(ctx)
	if err != nil {
		t.Fatal(err)
	}
	p, _ := findBlue(t, old.Image)
	cur := cells[int(at.Load())%len(cells)]
	backend.Paint(targetAt(cur), color0)
	backend.Paint(targetAt(cells[(int(at.Load())+1)%len(cells)]), paintBlue)
	if _, err := feed.Next(ctx); err != nil {
		t.Fatal(err)
	}
	presses0 := presses(backend)
	result, err := feed.Act(ctx, AgentAction{Action: "left_click", Coordinate: []int{p.X, p.Y}, Frame: old.ID})
	if err != nil || !result.dropped || presses(backend) != presses0 {
		t.Fatalf("a stale click from the feed: %q, %v, %d presses", result.Text, err, presses(backend)-presses0)
	}
	if _, err := feed.Act(ctx, AgentAction{Action: "left_click", Coordinate: []int{p.X, p.Y}}); err == nil {
		t.Fatal("a feed's click without its frame was taken")
	}
	// Every action is audited like the computer tool's.
	raw, _ := os.ReadFile(filepath.Join(dir, "screen-agent-audit.jsonl"))
	audit := string(raw)
	if !strings.Contains(audit, `"dropped":true`) || strings.Count(audit, `"action":"left_click"`) < hits+1 {
		t.Fatalf("audit: %s", audit)
	}

	// The person's Stop ends the feed and refuses its actions.
	s.StopAgentFor("%stream")
	if _, err := feed.Next(ctx); !errors.Is(err, ErrStoppedByPerson) {
		t.Fatalf("next after Stop: %v", err)
	}
	if _, err := feed.Act(ctx, AgentAction{Action: "left_click", Coordinate: []int{10, 10}, Frame: old.ID}); !errors.Is(err, ErrStoppedByPerson) {
		t.Fatalf("an action after Stop: %v", err)
	}
	t.Logf("%d hits, %d dropped as stale on the way", hits, dropped)
}

// A model that reads slowly gets the newest picture, never a backlog, and the capture goes on meanwhile.
func TestAFeedSkipsToTheNewestPicture(t *testing.T) {
	s, backend, _ := newAgentService(t)
	undo := modelfacts.DeclareLiveInput("fake", "fake-stream", modelfacts.LiveInput{Screen: modelfacts.ScreenStream})
	defer undo()
	s.SetWorkerLiveInput(func(string) modelfacts.LiveInput { return modelfacts.LiveInputOf("fake", "fake-stream") })
	feed, err := s.OpenFeed(context.Background(), "%stream")
	if err != nil {
		t.Fatal(err)
	}
	defer feed.Close()
	first, err := feed.Next(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 10; i++ {
		backend.Paint(image.Rect(0, 0, 100, 100), paintRed)
		backend.Paint(image.Rect(0, 0, 100, 100), paintBlue)
	}
	backend.Paint(image.Rect(200, 200, 400, 400), paintRed)
	agent := s.agents["%stream"]
	waitFor(t, func() bool {
		agent.mu.Lock()
		defer agent.mu.Unlock()
		return agent.latest.RGBAAt(300, 300) == paintRed
	})
	next, err := feed.Next(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if next.ID != first.ID+1 {
		t.Fatalf("the feed sent a backlog: frame %d after %d", next.ID, first.ID)
	}
	img, _ := jpeg.Decode(bytes.NewReader(next.Image))
	if r, _, _, _ := img.At(150, 150).RGBA(); r>>8 < 180 {
		t.Fatal("the feed's picture is not the newest")
	}
}

var color0 = color.RGBA{G: 96, A: 255}

func findBlue(t *testing.T, picture []byte) (image.Point, bool) {
	t.Helper()
	img, err := jpeg.Decode(bytes.NewReader(picture))
	if err != nil {
		t.Fatal(err)
	}
	var sx, sy, n int
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y += 2 {
		for x := b.Min.X; x < b.Max.X; x += 2 {
			r, g, bl, _ := img.At(x, y).RGBA()
			if bl>>8 > 200 && r>>8 < 90 && g>>8 > 100 && g>>8 < 190 {
				sx, sy, n = sx+x, sy+y, n+1
			}
		}
	}
	if n < 20 {
		return image.Point{}, false
	}
	return image.Pt(sx/n, sy/n), true
}
