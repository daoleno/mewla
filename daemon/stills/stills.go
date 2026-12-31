// Package stills keeps the small pictures of agents' screens a chat shows, and
// what each agent does on its screen now. While someone looks, a Worker's
// newest picture is made a few times a second (Live); after its tool calls one
// is kept on disk (Ended), so a chat shows what the agent last saw once its
// screen is gone, after a restart too (Kept).
package stills

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/daoleno/mewla/daemon/agentstep"
	"github.com/daoleno/mewla/daemon/applog"
	"github.com/daoleno/mewla/daemon/lazyre"
	"github.com/daoleno/mewla/daemon/vdisplay"
	"github.com/gen2brain/webp"
	"golang.org/x/image/draw"
)

const (
	// maxWidth and maxHeight bound a picture: a phone's card at its own pixels.
	maxWidth, maxHeight = 720, 1600
	quality             = 60
	// between is the least time between two live pictures. A page scrolling all
	// the while is then some 100 KB a second on the phone's line, a still one none.
	between = 500 * time.Millisecond
	// linger keeps a Worker's pictures coming between two asks for them.
	linger = 5 * time.Second
	// settle is how long after a tool call its picture is taken: the page has
	// changed by then. keepGap is the least time between two kept ones.
	settle  = 700 * time.Millisecond
	keepGap = 4 * time.Second
	// spaced is how far apart a Worker's older kept pictures are, for a chat
	// that shows an earlier moment; the newest is always kept.
	spaced = 30 * time.Second
	// What is kept: this many pictures of a Worker, of this many Workers, this long.
	maxOfWorker = 60
	maxWorkers  = 200
	maxAge      = 14 * 24 * time.Hour
)

var logger = applog.Component("stills")

// ErrNone says there is no picture of the Worker's screen, or none with something on it (nothingOn).
var ErrNone = errors.New("no picture of this agent's screen")

// Screens are the agents' screens pictures are made from.
type Screens interface {
	Glance(worker string) (*vdisplay.Viewer, error)
	View(worker string) (*vdisplay.Viewer, error)
	List() []vdisplay.Info
}

// Still is one small picture (WebP) of a Worker's screen.
type Still struct {
	// Seq numbers live pictures: a later one's is higher, after a restart of
	// the daemon too. A kept picture has none.
	Seq           uint64
	At            time.Time
	Width, Height int
	WebP          []byte
	// Edge is the colour along the picture's foot ("#rrggbb"): what the page is
	// under it, for a view that is taller than the picture.
	Edge string
}

// Span says from when to when a Worker's kept pictures are.
type Span struct {
	ID string `json:"id"`
	// Work is the Work the Worker did then, "" for none.
	Work string `json:"work,omitempty"`
	// First and Last are Unix milliseconds.
	First int64 `json:"first"`
	Last  int64 `json:"last"`
	// Starts are when it began to use its screen, each after a rest of apart or
	// more, the latest maxStarts of them.
	Starts []int64 `json:"starts"`
}

const (
	apart     = 3 * time.Minute
	maxStarts = 8
)

func starts(times []int64) []int64 {
	var out []int64
	for i, t := range times {
		if i == 0 || t-times[i-1] >= apart.Milliseconds() {
			out = append(out, t)
		}
	}
	return out[max(0, len(out)-maxStarts):]
}

// Book is the pictures and steps of every Worker on this computer.
type Book struct {
	dir     string
	screens Screens
	now     func() time.Time
	settle  time.Duration
	// again is when a page that had nothing on it after a tool call is looked
	// at again: one that was only loading has something by then.
	again []time.Duration

	mu    sync.Mutex
	seq   uint64
	steps map[string]agentstep.Step
	lives map[string]*live
	// kept are the times (Unix milliseconds) of each Worker's kept pictures, oldest first.
	kept map[string][]int64
	due  map[string]*time.Timer
	// laid is when each Worker's page was last laid out for a chat (Lay), or was asked to be.
	laid map[string]time.Time
	// parted is when each Worker's page had its last picture taken for the
	// phone (Part), kept beside the others; toPart are those that used their
	// page since, and phone is the full view of the phone that looked last.
	parted map[string]int64
	toPart map[string]bool
	phone  Shape
	// partMu has one last picture taken at a time.
	partMu sync.Mutex
	// blank says whose page has nothing on it, as last looked at.
	blank map[string]bool
	// ended says a Worker's turn is over (SetEnded).
	ended func(worker string) bool
	stop  chan struct{}
	// workOf names the Work of a Worker (SetWorks); works is what it said, for a
	// while, and what is written beside the kept pictures.
	workOf func(worker string) string
	works  map[string]workName
}

type workName struct {
	id   string
	till time.Time
}

// workFresh is how long a Worker's Work is taken as known.
const workFresh = 20 * time.Second

// live is one Worker's pictures while somebody asks for them.
type live struct {
	still   Still
	changed chan struct{} // closed and replaced with each picture
	ended   bool
	waiting int
	asked   time.Time
}

// New opens the book kept under dir, for the agents' screens.
func New(dir string, screens Screens) *Book {
	b := &Book{dir: dir, screens: screens, now: time.Now, settle: settle, again: []time.Duration{2 * time.Second, 5 * time.Second}, steps: map[string]agentstep.Step{}, lives: map[string]*live{}, kept: map[string][]int64{}, due: map[string]*time.Timer{}, laid: map[string]time.Time{}, parted: map[string]int64{}, toPart: map[string]bool{}, blank: map[string]bool{}, stop: make(chan struct{}), works: map[string]workName{}}
	b.seq = uint64(b.now().UnixMilli())
	b.load()
	b.loadPhone()
	return b
}

// SetWorks says how a Worker's Work is found, before the book is used.
func (b *Book) SetWorks(workOf func(worker string) string) { b.workOf = workOf }

// Work is the Work a Worker does, "" for none.
func (b *Book) Work(worker string) string {
	now := b.now()
	b.mu.Lock()
	known, ok := b.works[worker]
	b.mu.Unlock()
	if b.workOf == nil || (ok && now.Before(known.till)) {
		return known.id
	}
	id := b.workOf(worker)
	if id == "" {
		id = known.id // a Work that was deleted or not yet told of
	}
	b.mu.Lock()
	b.works[worker] = workName{id: id, till: now.Add(workFresh)}
	b.mu.Unlock()
	return id
}

// Began notes what a Worker does on its screen now.
func (b *Book) Began(worker string, step agentstep.Step) {
	b.mu.Lock()
	if len(b.steps) > 4*maxWorkers {
		clear(b.steps) // Workers long gone; one that works says its next step soon
	}
	b.steps[worker] = step
	b.mu.Unlock()
}

// Step is what the Worker does on its screen, or did last.
func (b *Book) Step(worker string) *agentstep.Step {
	b.mu.Lock()
	defer b.mu.Unlock()
	if step, ok := b.steps[worker]; ok {
		return &step
	}
	return nil
}

// Ended keeps a picture of the Worker's screen once what its tool call changed
// has settled. Calls close together share one.
func (b *Book) Ended(worker string) {
	if !named(worker) {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.toPart[worker] = true
	if b.due[worker] != nil {
		return
	}
	wait := b.settle
	if times := b.kept[worker]; len(times) > 0 {
		wait = max(wait, time.UnixMilli(times[len(times)-1]).Add(keepGap).Sub(b.now()))
	}
	b.due[worker] = time.AfterFunc(min(wait, keepGap), func() {
		b.mu.Lock()
		delete(b.due, worker)
		b.mu.Unlock()
		b.keepSoon(worker, b.again)
	})
}

func (b *Book) keepSoon(worker string, again []time.Duration) {
	empty, err := b.keep(worker)
	if err != nil && !errors.Is(err, ErrNone) {
		logger.Debug("no picture kept of an agent's screen", slog.String("worker_id", worker), applog.Err(err))
	}
	// By what this look saw, not by Blank: a chat that watches the page may
	// have seen it load since, and keeps no picture.
	if len(again) == 0 || !empty {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.due[worker] == nil {
		b.due[worker] = time.AfterFunc(again[0], func() {
			b.mu.Lock()
			delete(b.due, worker)
			b.mu.Unlock()
			b.keepSoon(worker, again[1:])
		})
	}
}

// Blank says whether a Worker's page has nothing on it, as last looked at.
func (b *Book) Blank(worker string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.blank[worker]
}

// Look finds out whether a page nobody has looked at yet (after a restart of
// Mewla) has nothing on it, for Blank to say.
func (b *Book) Look(worker string) {
	b.mu.Lock()
	_, known := b.blank[worker]
	if !known {
		b.blank[worker] = false
	}
	b.mu.Unlock()
	if known {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		view, err := b.screens.Glance(worker)
		if err != nil {
			return
		}
		defer view.Close()
		if picture, err := view.Next(ctx, 0); err == nil {
			_, _ = b.encode(worker, picture)
		}
	}()
}

// encode makes a Worker's picture small and notes whether there is anything on it.
func (b *Book) encode(worker string, p vdisplay.Picture) (Still, error) {
	still, err := encode(p)
	if err == nil || errors.Is(err, ErrNone) {
		b.mu.Lock()
		b.blank[worker] = err != nil
		b.mu.Unlock()
	}
	return still, err
}

// Close ends what is under way.
func (b *Book) Close() {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, t := range b.due {
		t.Stop()
	}
	select {
	case <-b.stop:
	default:
		close(b.stop)
	}
}

// shown says whether a Worker's screen has something on it, and whether it is
// a page left for the person: theirs, so no picture of it is kept.
func (b *Book) shown(worker string) (shown, theirs bool) {
	for _, info := range b.screens.List() {
		if info.ID == worker {
			return info.Browser > 0 || info.Apps > 0, info.Left || info.Handoff
		}
	}
	return false, false
}

// keep keeps a picture of a Worker's screen, or says its page is empty.
func (b *Book) keep(worker string) (empty bool, err error) {
	shown, theirs := b.shown(worker)
	if !shown || theirs {
		return false, ErrNone
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	view, err := b.screens.Glance(worker)
	if err != nil {
		return false, err
	}
	defer view.Close()
	picture, err := view.Next(ctx, 0)
	if err != nil {
		return false, err
	}
	still, err := b.encode(worker, picture)
	if err != nil {
		return errors.Is(err, ErrNone), err
	}
	return false, b.write(worker, still)
}

func (b *Book) write(worker string, still Still) error {
	dir := filepath.Join(b.dir, worker)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	at := b.now().UnixMilli()
	if err := os.WriteFile(b.path(worker, at), still.WebP, 0o600); err != nil {
		return err
	}
	if work := b.Work(worker); work != "" {
		if err := os.WriteFile(filepath.Join(dir, workFile), []byte(work), 0o600); err != nil {
			return err
		}
	}
	b.mu.Lock()
	times := append(b.kept[worker], at)
	var drop []int64
	// The one before this goes when it is close to the one before it, and this one is close to that:
	// the last of a while of use stays.
	if n := len(times); n >= 3 && times[n-2]-times[n-3] < spaced.Milliseconds() && at-times[n-2] < spaced.Milliseconds() {
		drop = append(drop, times[n-2])
		times = slices.Delete(times, n-2, n-1)
	}
	if over := len(times) - maxOfWorker; over > 0 {
		drop = append(drop, times[:over]...)
		times = slices.Clone(times[over:])
	}
	b.kept[worker] = times
	b.mu.Unlock()
	for _, t := range drop {
		_ = os.Remove(b.path(worker, t))
	}
	b.trim()
	return nil
}

func (b *Book) path(worker string, at int64) string {
	return filepath.Join(b.dir, worker, strconv.FormatInt(at, 10)+".webp")
}

// workFile, beside a Worker's pictures, names its Work.
const workFile = "work"

// load reads which pictures are kept.
func (b *Book) load() {
	workers, err := os.ReadDir(b.dir)
	if err != nil {
		return
	}
	for _, w := range workers {
		if !w.IsDir() || !named(w.Name()) {
			continue
		}
		files, _ := os.ReadDir(filepath.Join(b.dir, w.Name()))
		var times []int64
		for _, f := range files {
			if at, ok := strings.CutSuffix(f.Name(), partedSuffix); ok {
				if n, err := strconv.ParseInt(at, 10, 64); err == nil {
					b.parted[w.Name()] = max(n, b.parted[w.Name()])
				}
				continue
			}
			at, err := strconv.ParseInt(strings.TrimSuffix(f.Name(), ".webp"), 10, 64)
			if err != nil {
				continue
			}
			if info, err := f.Info(); err == nil && blankFile(filepath.Join(b.dir, w.Name(), f.Name()), info.Size()) {
				continue
			}
			times = append(times, at)
		}
		if len(times) > 0 || b.parted[w.Name()] > 0 {
			slices.Sort(times)
			b.kept[w.Name()] = times
			if work, err := os.ReadFile(filepath.Join(b.dir, w.Name(), workFile)); err == nil {
				b.works[w.Name()] = workName{id: string(work)}
			}
		}
	}
	b.trim()
}

// trim forgets the Workers whose last picture is too old, and the oldest past
// maxWorkers.
func (b *Book) trim() {
	b.mu.Lock()
	spans := b.spansLocked()
	var gone []string
	oldest := b.now().Add(-maxAge).UnixMilli()
	for i, s := range spans {
		if i >= maxWorkers || s.Last < oldest {
			gone = append(gone, s.ID)
			delete(b.kept, s.ID)
			delete(b.parted, s.ID)
			delete(b.works, s.ID)
		}
	}
	b.mu.Unlock()
	for _, worker := range gone {
		_ = os.RemoveAll(filepath.Join(b.dir, worker))
	}
}

// Kept lists the Workers with kept pictures, the newest first.
func (b *Book) Kept() []Span {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.spansLocked()
}

func (b *Book) spansLocked() []Span {
	out := make([]Span, 0, len(b.kept))
	for worker, times := range b.kept {
		if at := b.parted[worker]; at > 0 {
			times = append(slices.Clone(times), at)
			slices.Sort(times)
		}
		if len(times) > 0 {
			out = append(out, Span{ID: worker, Work: b.works[worker].id, First: times[0], Last: times[len(times)-1], Starts: starts(times)})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Last != out[j].Last {
			return out[i].Last > out[j].Last
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// Before is the Worker's newest kept picture from before a time (zero: its
// newest of all). The one laid out for the phone (Part) is for a phone, or
// for want of any other.
func (b *Book) Before(worker string, before time.Time, phone bool) (Still, error) {
	if !named(worker) {
		return Still{}, ErrNone
	}
	b.mu.Lock()
	parted := b.parted[worker]
	if !before.IsZero() && parted >= before.UnixMilli() {
		parted = 0
	}
	var at int64
	for _, t := range b.kept[worker] {
		if before.IsZero() || t < before.UnixMilli() {
			at = t
		}
	}
	b.mu.Unlock()
	path := b.path(worker, at)
	if parted > 0 && (at == 0 || (phone && parted >= at)) {
		at, path = parted, b.partedPath(worker, parted)
	}
	if at == 0 {
		return Still{}, ErrNone
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return Still{}, ErrNone
	}
	picture, err := webp.Decode(bytes.NewReader(raw))
	if err != nil {
		return Still{}, ErrNone
	}
	return Still{At: time.UnixMilli(at), Width: picture.Bounds().Dx(), Height: picture.Bounds().Dy(), WebP: raw, Edge: edge(fullRange{picture})}, nil
}

// Live is the Worker's newest picture after the one numbered after, waiting
// for it: ErrNone when it has no screen now, ctx's error when nothing changed
// until it ended.
func (b *Book) Live(ctx context.Context, worker string, after uint64) (Still, error) {
	b.mu.Lock()
	l := b.lives[worker]
	b.mu.Unlock()
	if l == nil {
		if shown, _ := b.shown(worker); !shown {
			return Still{}, ErrNone
		}
		b.mu.Lock()
		if l = b.lives[worker]; l == nil {
			l = &live{changed: make(chan struct{}), asked: b.now()}
			b.lives[worker] = l
			go b.run(worker, l)
		}
		b.mu.Unlock()
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	l.waiting++
	defer func() {
		l.waiting--
		l.asked = b.now()
	}()
	for {
		if l.still.Seq > after {
			return l.still, nil
		}
		if l.ended {
			return Still{}, ErrNone
		}
		changed := l.changed
		b.mu.Unlock()
		select {
		case <-changed:
		case <-ctx.Done():
		}
		b.mu.Lock()
		if ctx.Err() != nil && l.still.Seq <= after {
			return Still{}, ctx.Err()
		}
	}
}

// Shape is a phone's full view of a screen, Width x Height points at DPR pixels a point.
type Shape struct {
	Width, Height int
	DPR           float64
}

// The layout made for a chat stays vdisplay.AwayKeep: it is asked for again
// before that while the chat still shows it. One that could not be made (a page
// its agent gave a size, no browser window yet) is tried again after layRetry.
const (
	layAgain = vdisplay.AwayKeep - time.Minute
	layRetry = 15 * time.Second
)

// Lay lays a Worker's page out as the full view on the phone that shows its
// small picture will have it, so the picture can be read and the view opens on
// the page as it is. A view somebody has open keeps its own shape.
func (b *Book) Lay(worker string, shape Shape) {
	b.Phone(shape)
	var info vdisplay.Info
	for _, i := range b.screens.List() {
		if i.ID == worker {
			info = i
		}
	}
	if info.Browser == 0 || info.Viewers > 0 || info.Front || info.Left || info.Handoff || info.Stopped {
		return
	}
	now := b.now()
	b.mu.Lock()
	since := now.Sub(b.laid[worker])
	if since < layRetry || (info.Laid && since < layAgain) {
		b.mu.Unlock()
		return
	}
	if len(b.laid) > 4*maxWorkers {
		clear(b.laid)
	}
	b.laid[worker] = now
	b.mu.Unlock()
	view, err := b.screens.View(worker)
	if err != nil {
		return
	}
	defer view.Close()
	if view.Fit != nil && view.Away != nil && view.Fit(shape.Width, shape.Height, shape.DPR).On {
		view.Away()
	}
}

// run makes a Worker's pictures while they are asked for.
func (b *Book) run(worker string, l *live) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	defer func() {
		b.mu.Lock()
		l.ended = true
		close(l.changed)
		if b.lives[worker] == l {
			delete(b.lives, worker)
		}
		b.mu.Unlock()
	}()
	view, err := b.screens.Glance(worker)
	if err != nil {
		return
	}
	defer view.Close()
	go func() {
		tick := time.NewTicker(time.Second)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				b.mu.Lock()
				idle := l.waiting == 0 && b.now().Sub(l.asked) > linger
				b.mu.Unlock()
				if idle {
					cancel()
					return
				}
				// Nobody is told of a display that went while its picture stood still.
				if shown, _ := b.shown(worker); !shown {
					cancel()
					return
				}
			}
		}
	}()
	var seen uint64
	for {
		started := time.Now()
		picture, err := view.Next(ctx, seen)
		if err != nil {
			return
		}
		seen = picture.Seq
		still, err := b.encode(worker, picture)
		if errors.Is(err, ErrNone) {
			// Between two pages, or done with them: the last picture stands until there is something to see.
			select {
			case <-ctx.Done():
				return
			case <-time.After(between - time.Since(started)):
			}
			continue
		}
		if err != nil {
			return
		}
		b.mu.Lock()
		b.seq++
		still.Seq, still.At = b.seq, b.now()
		l.still = still
		close(l.changed)
		l.changed = make(chan struct{})
		b.mu.Unlock()
		select {
		case <-ctx.Done():
			return
		case <-time.After(between - time.Since(started)):
		}
	}
}

// encode makes a picture small: ErrNone when there is nothing on it.
func encode(p vdisplay.Picture) (Still, error) {
	if p.Width <= 0 || p.Height <= 0 || len(p.Pix) < p.Stride*(p.Height-1)+p.Width*4 {
		return Still{}, errors.New("the display has no picture")
	}
	src := image.NewRGBA(image.Rect(0, 0, p.Width, p.Height))
	for y := range p.Height {
		from, to := p.Pix[y*p.Stride:y*p.Stride+p.Width*4], src.Pix[y*src.Stride:]
		for x := 0; x < len(from); x += 4 {
			r, b := from[x+2], from[x]
			if p.RGB {
				r, b = b, r
			}
			to[x], to[x+1], to[x+2], to[x+3] = r, from[x+1], b, 255
		}
	}
	w, h := fitted(p.Width, p.Height)
	out := src
	if w != p.Width || h != p.Height {
		out = image.NewRGBA(image.Rect(0, 0, w, h))
		draw.ApproxBiLinear.Scale(out, out.Bounds(), src, src.Bounds(), draw.Src, nil)
	}
	if nothingOn(out) {
		return Still{}, ErrNone
	}
	var buf bytes.Buffer
	if err := webp.Encode(&buf, out, webp.Options{Quality: quality, Method: 2}); err != nil {
		return Still{}, err
	}
	return Still{Width: w, Height: h, WebP: buf.Bytes(), Edge: edge(out)}, nil
}

// fullRange is a decoded WebP in the colours it was made from: a WebP's black
// is 16 and its white 235, which the decoders leave so.
type fullRange struct{ image.Image }

func (f fullRange) At(x, y int) color.Color {
	r, g, b, _ := f.Image.At(x, y).RGBA()
	full := func(v uint32) uint8 { return uint8(min(255, max(0, (int(v>>8)-16)*255/219))) }
	return color.RGBA{R: full(r), G: full(g), B: full(b), A: 255}
}

// edge is the colour most of a picture's last row but one has, as close as the
// small picture keeps it.
func edge(img image.Image) string {
	box := img.Bounds()
	y := max(box.Min.Y, box.Max.Y-2)
	type sum struct{ n, r, g, b int }
	counts := map[[3]uint8]sum{}
	var most sum
	for x := box.Min.X; x < box.Max.X; x += 2 {
		r, g, b, _ := img.At(x, y).RGBA()
		near := [3]uint8{uint8(r >> 12), uint8(g >> 12), uint8(b >> 12)}
		c := counts[near]
		c = sum{c.n + 1, c.r + int(r>>8), c.g + int(g>>8), c.b + int(b>>8)}
		counts[near] = c
		if c.n > most.n {
			most = c
		}
	}
	return fmt.Sprintf("#%02x%02x%02x", most.r/most.n, most.g/most.n, most.b/most.n)
}

// fitted is a size within maxWidth x maxHeight, of the same shape, never larger.
func fitted(w, h int) (int, int) {
	scale := min(1, float64(maxWidth)/float64(w), float64(maxHeight)/float64(h))
	return max(1, int(float64(w)*scale+0.5)), max(1, int(float64(h)*scale+0.5))
}

var workerName = lazyre.New(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$`)

// named says whether a Worker's ID is safe as a directory's name.
func named(worker string) bool { return workerName.MatchString(worker) }
