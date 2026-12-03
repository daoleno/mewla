//go:build linux || darwin

package sessionhost

import (
	"bytes"
	"fmt"
	"sync"
	"testing"

	"pgregory.net/rapid"

	"github.com/daoleno/mewla/daemon/ghosttyvt"
)

// ATTACH-ATOMIC (spec/INVARIANTS.md, under TERM-RESUME). A viewer attaching to a Session gets a replay of the
// screen and then, on its tap, exactly the output after what the replay shows: nothing lost between the two, nothing
// twice. The fake screen's replay is every byte written so far (host_test.go), so for every viewer
//
//	replay ++ what its tap carried  is a prefix of the Session's output,
//
// equal to all of it for a viewer still attached once its tap is drained; Attached.OutputSeq is the replay's length;
// a viewer is never attached inside a sequence (the fake's Ground); a viewer that fell behind (its tap full) or was
// resized (redraw) ends with that reason and carries nothing after its end; once the program ended, a viewer
// attaching later gets the whole output as its replay and an ended tap.

// modelProgram is a program that does nothing (resize is all the model asks of it).
type modelProgram struct{}

func (modelProgram) Read([]byte) (int, error)    { select {} }
func (modelProgram) Write(p []byte) (int, error) { return len(p), nil }
func (modelProgram) Resize(int, int) error       { return nil }
func (modelProgram) Wait() (int, string)         { select {} }
func (modelProgram) Signal(string) error         { return nil }
func (modelProgram) Close() error                { return nil }
func (modelProgram) PID() int                    { return 1 }
func (modelProgram) Cwd() string                 { return "" }
func (modelProgram) Command() string             { return "" }

func newModelSession(t interface{ Fatalf(string, ...any) }) *session {
	scr, err := newFakeScreen(ghosttyvt.Options{Cols: 80, Rows: 24})
	if err != nil {
		t.Fatalf("screen: %v", err)
	}
	return &session{
		id: "model", alive: true, proc: modelProgram{}, host: &Server{}, screen: scr,
		status: newStatusRecords(), taps: map[*viewTap]struct{}{}, replies: make(chan []byte, 64),
		exited: make(chan struct{}), readerDone: make(chan struct{}),
	}
}

type modelViewer struct {
	attached Attached
	replay   []byte
	tap      *viewTap
	got      []byte
	ended    bool
	end      AttachEnd
	detached bool
}

// take drains what the tap holds now, without waiting.
func (v *modelViewer) take() {
	for !v.ended {
		select {
		case chunk, ok := <-v.tap.output:
			if !ok {
				v.ended, v.end = true, v.tap.end
				return
			}
			v.got = append(v.got, chunk...)
		default:
			return
		}
	}
}

func checkViewer(t interface{ Fatalf(string, ...any) }, where string, v *modelViewer, all []byte, whole bool) {
	seen := append(append([]byte(nil), v.replay...), v.got...)
	if !bytes.HasPrefix(all, seen) {
		t.Fatalf("%s: replay+tap is not the Session's output\nreplay %q\ntap    %q\nall    %q", where, v.replay, v.got, all)
	}
	if v.attached.OutputSeq != uint64(len(v.replay)) {
		t.Fatalf("%s: OutputSeq %d, replay %d bytes", where, v.attached.OutputSeq, len(v.replay))
	}
	if whole && !v.ended && !v.detached && !bytes.Equal(seen, all) {
		t.Fatalf("%s: an attached viewer misses output\nseen %q\nall  %q", where, seen, all)
	}
}

func TestAttachReplayAndTapAddUpOverRandomHistories(t *testing.T) {
	defer func(n int) { tapBuffer = n }(tapBuffer)
	tapBuffer = 4
	rapid.Check(t, func(rt *rapid.T) {
		s := newModelSession(rt)
		var all []byte
		var viewers []*modelViewer
		exited := false
		chunk := rapid.SampledFrom([]string{"a", "bc", "\x1b[1m", "\x1b", "[2J", "\x1b[", "31m", "\r\n", "héllo"})
		rt.Repeat(map[string]func(*rapid.T){
			"write": func(rt *rapid.T) {
				p := []byte(chunk.Draw(rt, "chunk"))
				if exited {
					return // an ended program writes nothing more
				}
				s.consume(p)
				all = append(all, p...)
			},
			"attach": func(rt *rapid.T) {
				redraw := rapid.Bool().Draw(rt, "redraw")
				attached, replay, tap, ok, err := s.attach(redraw)
				if err != nil {
					rt.Fatalf("attach: %v", err)
				}
				inside := bytes.HasSuffix(all, []byte("\x1b")) || bytes.HasSuffix(all, []byte("\x1b["))
				if !ok {
					if !inside {
						rt.Fatalf("attach refused between sequences: %q", all)
					}
					return
				}
				if inside {
					rt.Fatalf("attached inside a sequence: %q", all)
				}
				v := &modelViewer{attached: attached, replay: replay, tap: tap}
				if exited {
					v.take()
					if !v.ended || !bytes.Equal(replay, all) {
						rt.Fatalf("a viewer after the end: ended=%v replay %q all %q", v.ended, replay, all)
					}
				}
				viewers = append(viewers, v)
			},
			"read": func(rt *rapid.T) {
				if len(viewers) > 0 {
					viewers[rapid.IntRange(0, len(viewers)-1).Draw(rt, "viewer")].take()
				}
			},
			"resize": func(rt *rapid.T) {
				cols := rapid.IntRange(79, 81).Draw(rt, "cols")
				if err := s.resize(cols, 24); err != nil {
					rt.Fatalf("resize: %v", err)
				}
			},
			"detach": func(rt *rapid.T) {
				if len(viewers) == 0 {
					return
				}
				v := viewers[rapid.IntRange(0, len(viewers)-1).Draw(rt, "viewer")]
				s.detach(v.tap)
				v.take()
				v.detached = true
			},
			"exit": func(rt *rapid.T) {
				s.mu.Lock()
				s.endViewsLocked(AttachEnd{Reason: AttachExited})
				s.closed = false // the Session stays to be read; only its program ended
				s.mu.Unlock()
				exited = true
			},
			"": func(rt *rapid.T) {
				for i, v := range viewers {
					v.take()
					checkViewer(rt, fmt.Sprintf("viewer %d", i), v, all, true)
					if v.ended && v.end.Reason == "" {
						rt.Fatalf("viewer %d ended without a reason", i)
					}
				}
			},
		})
	})
}

// The same over real concurrency: the program's output keeps coming on one goroutine while viewers attach and read
// on others, as the host's reader and its attach requests do. A replay and its tap taken in two steps, with output
// landing between, shows here as a viewer missing it or seeing it twice.
func TestAttachIsAtomicWithOutputFlowing(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		s := newModelSession(rt)
		chunks := rapid.SliceOfN(rapid.SampledFrom([]string{"a", "bc", "\x1b[1m", "\r\n", "xyz"}), 50, 200).Draw(rt, "chunks")
		attachers := rapid.IntRange(1, 6).Draw(rt, "attachers")
		var all []byte
		for _, c := range chunks {
			all = append(all, c...)
		}
		var wg sync.WaitGroup
		viewers := make([]*modelViewer, attachers)
		start, written := make(chan struct{}), make(chan struct{})
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for _, c := range chunks {
				s.consume([]byte(c))
			}
			close(written)
		}()
		for i := range viewers {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				<-start
				for {
					attached, replay, tap, ok, err := s.attach(false)
					if err != nil {
						panic(err)
					}
					if !ok {
						continue
					}
					v := &modelViewer{attached: attached, replay: replay, tap: tap}
					viewers[i] = v
					// Read until all the output is written, then what the tap still holds: a viewer that missed
					// output must fail the check, not wait for it.
					for !v.ended {
						select {
						case chunk, ok := <-tap.output:
							if !ok {
								v.ended, v.end = true, tap.end
								continue
							}
							v.got = append(v.got, chunk...)
							continue
						case <-written:
						}
						v.take()
						break
					}
					return
				}
			}(i)
		}
		close(start)
		wg.Wait()
		for i, v := range viewers {
			checkViewer(rt, fmt.Sprintf("viewer %d", i), v, all, v.end.Reason != AttachBehind)
		}
	})
}
