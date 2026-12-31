package stills

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/daoleno/mewla/daemon/applog"
	"github.com/daoleno/mewla/daemon/vdisplay"
)

// A page nobody watched stands in its window as wide as a desktop, and its
// kept pictures with it: shown on a phone once the page is gone, such a one is
// a strip nobody can read (12-31, a sign-in page its agent had closed). So a
// page has its last picture taken laid out for the phone that looks at this
// computer: as its agent's turn ends, and before a call that closes it. The
// agent is not on the page at either moment, and finds it as it left it.

const (
	partedSuffix = "-phone.webp"
	phoneFile    = "phone.json"
	// phoneWidest is the widest full view, in points, that is a phone's.
	phoneWidest = 600
	// partWithin bounds taking a last picture: the agent's call waits for it.
	partWithin = 4 * time.Second
	// partStill is how long the page is given to lay itself out, at least and
	// at most: its picture is taken once it no longer changes.
	partStill   = 250 * time.Millisecond
	partSettles = 5
	// endedEvery is how often the ends of turns are looked for, while a page waits for one.
	endedEvery = 2 * time.Second
)

// OfPhone says whether a view is a phone's, held upright: a tablet's page is wider.
func (s Shape) OfPhone() bool {
	return s.Width >= 200 && s.Width <= phoneWidest && s.Height > s.Width && s.DPR > 0
}

// Phone notes the full view of the phone that looks at this computer, for the
// pictures of pages it does not watch. Any other view is none of a phone's.
func (b *Book) Phone(shape Shape) {
	if !shape.OfPhone() {
		return
	}
	b.mu.Lock()
	same := b.phone == shape
	b.phone = shape
	b.mu.Unlock()
	if same {
		return
	}
	raw, _ := json.Marshal(shape)
	err := os.MkdirAll(b.dir, 0o700)
	if err == nil {
		err = os.WriteFile(filepath.Join(b.dir, phoneFile), raw, 0o600)
	}
	if err != nil {
		logger.Warn("couldn't note the phone's view", applog.Err(err))
	}
}

func (b *Book) loadPhone() {
	raw, err := os.ReadFile(filepath.Join(b.dir, phoneFile))
	if err != nil {
		return
	}
	var shape Shape
	if json.Unmarshal(raw, &shape) == nil && shape.Width > 0 && shape.Height > shape.Width {
		b.phone = shape
	}
}

// SetEnded says how a Worker's turn is known to be over, and has the last
// picture of its page taken then. rested, when not nil, hears it too.
func (b *Book) SetEnded(ended func(worker string) bool, rested func(worker string)) {
	b.mu.Lock()
	b.ended = ended
	b.mu.Unlock()
	go func() {
		tick := time.NewTicker(endedEvery)
		defer tick.Stop()
		for {
			select {
			case <-b.stop:
				return
			case <-tick.C:
				for _, worker := range b.over() {
					b.Part(worker)
					if rested != nil {
						rested(worker)
					}
				}
			}
		}
	}()
}

// over are the Workers that used their page and whose turn has ended since.
func (b *Book) over() []string {
	b.mu.Lock()
	var used []string
	for worker := range b.toPart {
		if b.due[worker] == nil {
			used = append(used, worker)
		}
	}
	ended := b.ended
	b.mu.Unlock()
	var out []string
	for _, worker := range used {
		if ended(worker) {
			out = append(out, worker)
		}
	}
	return out
}

// Part takes the last picture of a Worker's page, laid out for the phone.
func (b *Book) Part(worker string) {
	if !named(worker) {
		return
	}
	b.partMu.Lock()
	defer b.partMu.Unlock()
	b.mu.Lock()
	used, phone := b.toPart[worker], b.phone
	delete(b.toPart, worker)
	b.mu.Unlock()
	if !used || phone.Width == 0 {
		return
	}
	started := time.Now()
	if err := b.part(worker, phone); err != nil && !errors.Is(err, ErrNone) {
		logger.Debug("no last picture of an agent's page", slog.String("worker_id", worker), applog.Err(err))
		return
	}
	logger.Debug("took the last picture of an agent's page", slog.String("worker_id", worker), slog.Duration("took", time.Since(started)))
}

func (b *Book) part(worker string, phone Shape) error {
	var info vdisplay.Info
	for _, i := range b.screens.List() {
		if i.ID == worker {
			info = i
		}
	}
	// A page left for the person is theirs, and one brought in front of them is as they have it.
	if info.Browser == 0 || info.Left || info.Handoff || info.Front {
		return ErrNone
	}
	ctx, cancel := context.WithTimeout(context.Background(), partWithin)
	defer cancel()
	// Nothing to lay out a page with nothing on it for.
	glance, err := b.screens.Glance(worker)
	if err != nil {
		return err
	}
	picture, err := glance.Next(ctx, 0)
	if err == nil {
		_, err = b.encode(worker, picture)
	}
	glance.Close()
	if err != nil {
		return err
	}
	open := b.screens.View
	if info.Viewers > 0 || (info.Laid && picture.Height > picture.Width) {
		open = b.screens.Glance // in the shape of a view that is open, or was a moment ago: it stays so
	}
	view, err := open(worker)
	if err != nil {
		return err
	}
	defer view.Close()
	if view.Fit != nil {
		if view.Parting != nil {
			view.Parting()
		}
		if !view.Fit(phone.Width, phone.Height, phone.DPR).On {
			return ErrNone
		}
	}
	var still Still
	for range partSettles {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(partStill):
		}
		next, err := view.Next(ctx, 0)
		if err != nil {
			return err
		}
		if next.Seq == picture.Seq && still.WebP != nil {
			break
		}
		picture = next
		if still, err = encode(next); err != nil && !errors.Is(err, ErrNone) {
			return err
		}
	}
	// A page that kept its own shape all the same (a size its agent pinned, a view somebody has open) has its picture already.
	if still.WebP == nil || still.Width > still.Height {
		return ErrNone
	}
	return b.writeParted(worker, still)
}

func (b *Book) partedPath(worker string, at int64) string {
	return filepath.Join(b.dir, worker, strconv.FormatInt(at, 10)+partedSuffix)
}

func (b *Book) writeParted(worker string, still Still) error {
	if err := os.MkdirAll(filepath.Join(b.dir, worker), 0o700); err != nil {
		return err
	}
	at := b.now().UnixMilli()
	if err := os.WriteFile(b.partedPath(worker, at), still.WebP, 0o600); err != nil {
		return err
	}
	work := b.Work(worker)
	if work != "" {
		if err := os.WriteFile(filepath.Join(b.dir, worker, workFile), []byte(work), 0o600); err != nil {
			return err
		}
	}
	b.mu.Lock()
	before := b.parted[worker]
	b.parted[worker] = at
	if b.kept[worker] == nil {
		b.kept[worker] = []int64{}
	}
	b.mu.Unlock()
	if before > 0 {
		_ = os.Remove(b.partedPath(worker, before))
	}
	return nil
}
