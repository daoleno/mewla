// Package nearmedia keeps a copy of Friends' pictures on a server near the
// people who look at them. It only reads: what it lacks it fetches from the
// pictures' public host (the origin), and whatever it cannot serve at once
// (the origin is slow, too many people at a time) it answers with a redirect
// there, so a reader is never worse off than without it.
//
// A picture deleted at the origin leaves this copy too: every kept picture is
// asked after again and again, and one whose existence was not confirmed for
// a while is not served and is dropped.
package nearmedia

import (
	"container/list"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/time/rate"

	"github.com/daoleno/mewla/daemon/applog"
)

var logger = applog.Component("pictures")

// maxPictureBytes is the largest picture kept: Friends takes no larger one.
const maxPictureBytes = 10 << 20

// writeChunk is how much one write to a reader takes from the bandwidth.
const writeChunk = 32 << 10

var (
	errGone = errors.New("the origin has no such picture")
	errBusy = errors.New("too many pictures are being fetched")
)

// Config configures a Cache. Zero values take the defaults.
type Config struct {
	// Origin is the pictures' public host, for example
	// https://friends-media.mewla.ai.
	Origin string
	// Dir holds the copies and nothing else.
	Dir string
	// MaxBytes bounds the copies on disk; the longest unread go first.
	// Default 1 GiB.
	MaxBytes int64
	// BytesPerSecond is what all readers together get. Default 6 MiB/s.
	BytesPerSecond int
	// MaxTransfers is how many pictures are sent at a time, and
	// MaxTransfersPerIP how many of those to one address. Defaults 96, 24.
	MaxTransfers      int
	MaxTransfersPerIP int
	// Recheck is how often the origin is asked whether a copy's picture still
	// exists. Default 15 minutes.
	Recheck time.Duration
	// MaxAge is how long after the last yes a copy may still be served.
	// Default 90 minutes.
	MaxAge time.Duration
	// Patience is how long a reader waits for a picture that is not here
	// before it is sent to the origin. Default 2.5 seconds.
	Patience time.Duration
	HTTP     *http.Client
	Now      func() time.Time
}

type entry struct {
	key  string
	size int64
	// alive is when the origin last said the picture exists; zero for a copy
	// found on disk at the start.
	alive time.Time
	place *list.Element
}

type fetch struct {
	done chan struct{}
	err  error
}

// Cache serves pictures and keeps them.
type Cache struct {
	config    Config
	limiter   *rate.Limiter
	transfers chan struct{}
	fetches   chan struct{}

	mu       sync.Mutex
	entries  map[string]*entry
	recent   *list.List // front is the most recently read
	total    int64
	fetching map[string]*fetch
	perIP    map[string]int

	hits, misses, redirects, gone, dropped, sent atomic.Int64
}

// New opens the cache and the copies an earlier run left.
func New(config Config) (*Cache, error) {
	config.Origin = strings.TrimRight(strings.TrimSpace(config.Origin), "/")
	if !strings.HasPrefix(config.Origin, "https://") && !strings.HasPrefix(config.Origin, "http://") {
		return nil, errors.New("the pictures' origin must be an http(s) address")
	}
	if config.Dir == "" {
		return nil, errors.New("the pictures need a directory")
	}
	defaultTo(&config.MaxBytes, 1<<30)
	defaultTo(&config.BytesPerSecond, 6<<20)
	defaultTo(&config.MaxTransfers, 96)
	defaultTo(&config.MaxTransfersPerIP, 24)
	defaultTo(&config.Recheck, 15*time.Minute)
	defaultTo(&config.MaxAge, 90*time.Minute)
	defaultTo(&config.Patience, 2500*time.Millisecond)
	if config.HTTP == nil {
		config.HTTP = &http.Client{Transport: &http.Transport{
			ForceAttemptHTTP2:     true,
			MaxIdleConnsPerHost:   8,
			IdleConnTimeout:       90 * time.Second,
			TLSHandshakeTimeout:   5 * time.Second,
			ResponseHeaderTimeout: 10 * time.Second,
		}}
	}
	if config.Now == nil {
		config.Now = time.Now
	}
	c := &Cache{
		config:    config,
		limiter:   rate.NewLimiter(rate.Limit(config.BytesPerSecond), max(config.BytesPerSecond, writeChunk)),
		transfers: make(chan struct{}, config.MaxTransfers),
		fetches:   make(chan struct{}, 8),
		entries:   map[string]*entry{},
		recent:    list.New(),
		fetching:  map[string]*fetch{},
		perIP:     map[string]int{},
	}
	return c, c.open()
}

func defaultTo[T int | int64 | time.Duration](value *T, fallback T) {
	if *value <= 0 {
		*value = fallback
	}
}

// open lists the directory. The copies there are served again once the origin
// confirmed them.
func (c *Cache) open() error {
	if err := os.MkdirAll(c.config.Dir, 0o700); err != nil {
		return fmt.Errorf("create the pictures' directory: %w", err)
	}
	files, err := os.ReadDir(c.config.Dir)
	if err != nil {
		return fmt.Errorf("read the pictures' directory: %w", err)
	}
	type found struct {
		key  string
		size int64
		at   time.Time
	}
	var kept []found
	for _, file := range files {
		if strings.HasPrefix(file.Name(), partPrefix) {
			_ = os.Remove(filepath.Join(c.config.Dir, file.Name()))
			continue
		}
		info, err := file.Info()
		if err != nil || !info.Mode().IsRegular() || contentType(file.Name()) == "" {
			continue
		}
		kept = append(kept, found{file.Name(), info.Size(), info.ModTime()})
	}
	sort.Slice(kept, func(i, j int) bool { return kept[i].at.Before(kept[j].at) })
	for _, file := range kept {
		c.add(file.key, file.size, time.Time{})
	}
	return nil
}

const partPrefix = ".part-"

// contentType is the type a key's picture is served as, and "" for anything
// that is not the key of a Friends picture: 32 lowercase hex digits and a
// picture's extension. A key is never a path.
func contentType(key string) string {
	name, extension, _ := strings.Cut(key, ".")
	if len(name) != 32 || strings.Trim(name, "0123456789abcdef") != "" {
		return ""
	}
	switch extension {
	case "webp":
		return "image/webp"
	case "jpg":
		return "image/jpeg"
	case "png":
		return "image/png"
	}
	return ""
}

func (c *Cache) path(key string) string { return filepath.Join(c.config.Dir, key) }

// add records a copy and makes room for it.
func (c *Cache) add(key string, size int64, alive time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if old := c.entries[key]; old != nil {
		c.total += size - old.size
		old.size, old.alive = size, alive
		c.recent.MoveToFront(old.place)
	} else {
		e := &entry{key: key, size: size, alive: alive}
		e.place = c.recent.PushFront(e)
		c.entries[key] = e
		c.total += size
	}
	for c.total > c.config.MaxBytes && c.recent.Len() > 0 {
		c.removeLocked(c.recent.Back().Value.(*entry))
	}
}

func (c *Cache) removeLocked(e *entry) {
	delete(c.entries, e.key)
	c.recent.Remove(e.place)
	c.total -= e.size
	if err := os.Remove(c.path(e.key)); err != nil && !errors.Is(err, os.ErrNotExist) {
		logger.Warn("a picture's copy was not removed", slog.Any("err", err))
	}
}

func (c *Cache) drop(key string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if e := c.entries[key]; e != nil {
		c.removeLocked(e)
		c.dropped.Add(1)
	}
}

// openFresh opens the copy of key, or returns nil when there is none the
// origin confirmed lately.
func (c *Cache) openFresh(key string) *os.File {
	c.mu.Lock()
	defer c.mu.Unlock()
	e := c.entries[key]
	if e == nil || c.config.Now().Sub(e.alive) >= c.config.MaxAge {
		return nil
	}
	file, err := os.Open(c.path(key))
	if err != nil {
		c.removeLocked(e)
		return nil
	}
	c.recent.MoveToFront(e.place)
	return file
}

func (c *Cache) has(key string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.entries[key] != nil
}

// Handler serves GET and HEAD of /<key>, and /healthz.
func (c *Cache) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "ok\n") })
	mux.HandleFunc("GET /{key}", c.serve)
	return mux
}

func (c *Cache) serve(w http.ResponseWriter, r *http.Request) {
	key := r.PathValue("key")
	kind := contentType(key)
	if kind == "" {
		http.NotFound(w, r)
		return
	}
	release, ok := c.reserve(r)
	if !ok {
		c.redirect(w, r, key)
		return
	}
	defer release()
	file := c.openFresh(key)
	if file != nil {
		c.hits.Add(1)
	} else {
		c.misses.Add(1)
		if err := c.wait(r.Context(), key); errors.Is(err, errGone) {
			w.Header().Set("Cache-Control", "no-store")
			http.NotFound(w, r)
			return
		}
		if file = c.openFresh(key); file == nil {
			c.redirect(w, r, key)
			return
		}
	}
	defer file.Close()
	header := w.Header()
	header.Set("Content-Type", kind)
	header.Set("X-Content-Type-Options", "nosniff")
	header.Set("Cache-Control", "public, max-age=31536000, immutable")
	header.Set("Access-Control-Allow-Origin", "*")
	header.Set("ETag", `"`+key+`"`)
	http.ServeContent(&paced{ResponseWriter: w, ctx: r.Context(), cache: c}, r, key, time.Time{}, file)
}

func (c *Cache) redirect(w http.ResponseWriter, r *http.Request, key string) {
	c.redirects.Add(1)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Access-Control-Allow-Origin", "*")
	http.Redirect(w, r, c.config.Origin+"/"+key, http.StatusFound)
}

// reserve takes one of the transfers, or says there is none for this reader.
func (c *Cache) reserve(r *http.Request) (func(), bool) {
	ip, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		ip = r.RemoteAddr
	}
	select {
	case c.transfers <- struct{}{}:
	default:
		return nil, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.perIP[ip] >= c.config.MaxTransfersPerIP {
		<-c.transfers
		return nil, false
	}
	c.perIP[ip]++
	return func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.perIP[ip]--; c.perIP[ip] == 0 {
			delete(c.perIP, ip)
		}
		<-c.transfers
	}, true
}

// wait brings key here or confirms the copy of it, for as long as a reader is
// asked to wait. What it started goes on without the reader.
func (c *Cache) wait(ctx context.Context, key string) error {
	c.mu.Lock()
	running := c.fetching[key]
	if running == nil {
		select {
		case c.fetches <- struct{}{}:
		default:
			c.mu.Unlock()
			return errBusy
		}
		running = &fetch{done: make(chan struct{})}
		c.fetching[key] = running
		go func() {
			err := c.bring(key)
			c.mu.Lock()
			running.err = err
			delete(c.fetching, key)
			c.mu.Unlock()
			<-c.fetches
			close(running.done)
		}()
	}
	c.mu.Unlock()
	patience := time.NewTimer(c.config.Patience)
	defer patience.Stop()
	select {
	case <-running.done:
		return running.err
	case <-patience.C:
		return context.DeadlineExceeded
	case <-ctx.Done():
		return ctx.Err()
	}
}

// bring asks the origin whether the picture exists and, unless it is here
// already, fetches it at the same time. Both answers are needed: the origin's
// edge goes on answering GET with a deleted picture for a while.
func (c *Cache) bring(key string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if c.has(key) {
		alive, err := c.ask(ctx, key)
		c.answered(key, alive, err)
		return err
	}
	type answer struct {
		alive time.Time
		err   error
	}
	asked := make(chan answer, 1)
	go func() {
		alive, err := c.ask(ctx, key)
		if err != nil {
			cancel()
		}
		asked <- answer{alive, err}
	}()
	part, size, err := c.download(ctx, key)
	exists := <-asked
	if part != "" {
		defer os.Remove(part)
	}
	if errors.Is(exists.err, errGone) || errors.Is(err, errGone) {
		c.gone.Add(1)
		return errGone
	}
	if exists.err != nil {
		return exists.err
	}
	if err != nil {
		return err
	}
	if err := os.Rename(part, c.path(key)); err != nil {
		logger.Warn("a picture was not kept", slog.Any("err", err))
		return err
	}
	c.add(key, size, exists.alive)
	return nil
}

// ask returns when the origin's yes was true: HEAD goes past the origin's edge
// to the bucket, and should it ever be answered by the edge, its Age is how
// old that yes is.
func (c *Cache) ask(ctx context.Context, key string) (time.Time, error) {
	at := c.config.Now()
	request, err := http.NewRequestWithContext(ctx, http.MethodHead, c.config.Origin+"/"+key, nil)
	if err != nil {
		return time.Time{}, err
	}
	response, err := c.config.HTTP.Do(request)
	if err != nil {
		return time.Time{}, err
	}
	response.Body.Close()
	switch response.StatusCode {
	case http.StatusOK:
		if age, err := strconv.Atoi(response.Header.Get("Age")); err == nil && age > 0 {
			at = at.Add(-time.Duration(age) * time.Second)
		}
		return at, nil
	case http.StatusNotFound, http.StatusGone:
		return time.Time{}, errGone
	}
	return time.Time{}, fmt.Errorf("the origin answered %s", response.Status)
}

// answered records what ask said about a copy that is here. No answer leaves
// it as it was: it is served until MaxAge.
func (c *Cache) answered(key string, alive time.Time, err error) {
	if errors.Is(err, errGone) {
		c.drop(key)
		return
	}
	if err != nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if e := c.entries[key]; e != nil && alive.After(e.alive) {
		e.alive = alive
	}
}

func (c *Cache) download(ctx context.Context, key string) (string, int64, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, c.config.Origin+"/"+key, nil)
	if err != nil {
		return "", 0, err
	}
	response, err := c.config.HTTP.Do(request)
	if err != nil {
		return "", 0, err
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusNotFound || response.StatusCode == http.StatusGone {
		return "", 0, errGone
	}
	if response.StatusCode != http.StatusOK {
		return "", 0, fmt.Errorf("the origin answered %s", response.Status)
	}
	if kind := response.Header.Get("Content-Type"); kind != contentType(key) {
		return "", 0, fmt.Errorf("the origin answered with %q", kind)
	}
	file, err := os.CreateTemp(c.config.Dir, partPrefix+"*")
	if err != nil {
		return "", 0, err
	}
	size, err := io.Copy(file, io.LimitReader(response.Body, maxPictureBytes+1))
	if closed := file.Close(); err == nil {
		err = closed
	}
	if err == nil && size > maxPictureBytes {
		err = errors.New("the picture is too large to keep")
	}
	if err == nil && response.ContentLength >= 0 && size != response.ContentLength {
		err = io.ErrUnexpectedEOF
	}
	return file.Name(), size, err
}

// Run asks after every copy now and then every Recheck, until ctx ends.
func (c *Cache) Run(ctx context.Context) {
	ticker := time.NewTicker(c.config.Recheck)
	defer ticker.Stop()
	for {
		c.Check(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// Check asks the origin after every copy, a few at a time, and drops the ones
// that are gone or were not confirmed for MaxAge.
func (c *Cache) Check(ctx context.Context) {
	c.mu.Lock()
	keys := make(chan string, len(c.entries))
	for key := range c.entries {
		keys <- key
	}
	c.mu.Unlock()
	close(keys)
	var workers sync.WaitGroup
	for range 4 {
		workers.Go(func() {
			for key := range keys {
				if ctx.Err() != nil {
					return
				}
				asking, cancel := context.WithTimeout(ctx, 10*time.Second)
				alive, err := c.ask(asking, key)
				cancel()
				c.answered(key, alive, err)
			}
		})
	}
	workers.Wait()
	if ctx.Err() != nil {
		return
	}
	c.mu.Lock()
	for _, e := range c.entries {
		if c.config.Now().Sub(e.alive) >= c.config.MaxAge {
			c.removeLocked(e)
			c.dropped.Add(1)
		}
	}
	c.mu.Unlock()
	stats := c.Stats()
	logger.Info("copies checked", slog.Int("pictures", stats.Pictures), slog.Int64("bytes", stats.Bytes),
		slog.Int64("hits", stats.Hits), slog.Int64("misses", stats.Misses), slog.Int64("redirects", stats.Redirects),
		slog.Int64("dropped", stats.Dropped), slog.Int64("sent", stats.Sent))
}

// Stats counts since the start.
type Stats struct {
	Pictures  int   `json:"pictures"`
	Bytes     int64 `json:"bytes"`
	Hits      int64 `json:"hits"`
	Misses    int64 `json:"misses"`
	Redirects int64 `json:"redirects"`
	Gone      int64 `json:"gone"`
	Dropped   int64 `json:"dropped"`
	Sent      int64 `json:"sent_bytes"`
}

func (c *Cache) Stats() Stats {
	c.mu.Lock()
	defer c.mu.Unlock()
	return Stats{
		Pictures: len(c.entries), Bytes: c.total,
		Hits: c.hits.Load(), Misses: c.misses.Load(), Redirects: c.redirects.Load(),
		Gone: c.gone.Load(), Dropped: c.dropped.Load(), Sent: c.sent.Load(),
	}
}

// paced writes within the bandwidth all readers share.
type paced struct {
	http.ResponseWriter
	ctx   context.Context
	cache *Cache
}

func (p *paced) Write(data []byte) (int, error) {
	written := 0
	for len(data) > 0 {
		chunk := data[:min(len(data), writeChunk)]
		if err := p.cache.limiter.WaitN(p.ctx, len(chunk)); err != nil {
			return written, err
		}
		n, err := p.ResponseWriter.Write(chunk)
		written += n
		p.cache.sent.Add(int64(n))
		if err != nil {
			return written, err
		}
		data = data[n:]
	}
	return written, nil
}
