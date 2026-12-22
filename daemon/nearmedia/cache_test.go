package nearmedia

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// origin is the pictures' public host: a bucket behind an edge that goes on
// answering GET with a deleted picture.
type origin struct {
	*httptest.Server
	mu           sync.Mutex
	bucket, edge map[string]string
	gets, heads  atomic.Int64
	failing      atomic.Bool
	slow         atomic.Int64 // ms before a GET answers
	headAge      atomic.Int64
}

func newOrigin(t *testing.T) *origin {
	o := &origin{bucket: map[string]string{}, edge: map[string]string{}}
	o.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if o.failing.Load() {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		key := strings.TrimPrefix(r.URL.Path, "/")
		o.mu.Lock()
		body, ok := o.bucket[key]
		if r.Method == http.MethodGet {
			o.gets.Add(1)
			if cached, hit := o.edge[key]; hit {
				body, ok = cached, true
			} else if ok {
				o.edge[key] = body
			}
		} else {
			o.heads.Add(1)
		}
		o.mu.Unlock()
		if !ok {
			http.NotFound(w, r)
			return
		}
		if r.Method == http.MethodGet {
			time.Sleep(time.Duration(o.slow.Load()) * time.Millisecond)
		} else if age := o.headAge.Load(); age > 0 {
			w.Header().Set("Age", strconv.FormatInt(age, 10))
		}
		w.Header().Set("Content-Type", contentType(key))
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(o.Close)
	return o
}

func (o *origin) put(key, body string) { o.mu.Lock(); o.bucket[key] = body; o.mu.Unlock() }
func (o *origin) delete(key string)    { o.mu.Lock(); delete(o.bucket, key); o.mu.Unlock() }

func key(n int) string { return strings.Repeat("0", 31) + strconv.FormatInt(int64(n), 16) + ".webp" }

type clock struct{ ms atomic.Int64 }

func (c *clock) now() time.Time          { return time.UnixMilli(c.ms.Load()) }
func (c *clock) advance(d time.Duration) { c.ms.Add(d.Milliseconds()) }

func open(t *testing.T, o *origin, change func(*Config)) (*Cache, *clock) {
	t.Helper()
	at := &clock{}
	at.ms.Store(1_800_000_000_000)
	config := Config{Origin: o.URL, Dir: t.TempDir(), Now: at.now}
	if change != nil {
		change(&config)
	}
	cache, err := New(config)
	if err != nil {
		t.Fatal(err)
	}
	return cache, at
}

func get(c *Cache, path string, header ...string) *http.Response {
	r := httptest.NewRequest(http.MethodGet, path, nil)
	for i := 0; i+1 < len(header); i += 2 {
		r.Header.Set(header[i], header[i+1])
	}
	w := httptest.NewRecorder()
	c.Handler().ServeHTTP(w, r)
	return w.Result()
}

func body(t *testing.T, r *http.Response) string {
	t.Helper()
	data, err := io.ReadAll(r.Body)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func wantOrigin(t *testing.T, o *origin, r *http.Response, key string) {
	t.Helper()
	if r.StatusCode != http.StatusFound || r.Header.Get("Location") != o.URL+"/"+key || r.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("answer = %d to %q (%s), want a redirect to the origin", r.StatusCode, r.Header.Get("Location"), r.Header.Get("Cache-Control"))
	}
}

func TestAPictureIsFetchedOnceAndServedFromHere(t *testing.T) {
	o := newOrigin(t)
	o.put(key(1), "a picture")
	c, _ := open(t, o, nil)
	for range 3 {
		r := get(c, "/"+key(1))
		if r.StatusCode != 200 || body(t, r) != "a picture" || r.Header.Get("Content-Type") != "image/webp" || r.Header.Get("X-Content-Type-Options") != "nosniff" {
			t.Fatalf("answer = %d %v", r.StatusCode, r.Header)
		}
	}
	if o.gets.Load() != 1 {
		t.Fatalf("the origin was read %d times", o.gets.Load())
	}
	if r := get(c, "/"+key(1), "Range", "bytes=2-4"); r.StatusCode != http.StatusPartialContent || body(t, r) != "pic" {
		t.Fatalf("a range answered %d", r.StatusCode)
	}
}

func TestReadersOfOneMissingPictureShareTheFetch(t *testing.T) {
	o := newOrigin(t)
	o.put(key(1), "a picture")
	o.slow.Store(80)
	c, _ := open(t, o, nil)
	var readers sync.WaitGroup
	for range 12 {
		readers.Go(func() {
			if r := get(c, "/"+key(1)); r.StatusCode != 200 {
				t.Errorf("a reader got %d", r.StatusCode)
			}
		})
	}
	readers.Wait()
	if o.gets.Load() != 1 {
		t.Fatalf("the origin was read %d times", o.gets.Load())
	}
}

func TestOnlyPicturesAndOnlyReads(t *testing.T) {
	o := newOrigin(t)
	c, _ := open(t, o, nil)
	name := strings.Repeat("a", 32)
	for _, path := range []string{"/", "/" + name + ".mp4", "/" + name, "/" + strings.ToUpper(name) + ".jpg", "/a.jpg", "/..%2f" + name + ".jpg", "/x/" + name + ".jpg", "/" + name + ".jpg.png", "/stats"} {
		if r := get(c, path); r.StatusCode != http.StatusNotFound {
			t.Errorf("%s answered %d", path, r.StatusCode)
		}
	}
	for _, method := range []string{"PUT", "POST", "DELETE"} {
		w := httptest.NewRecorder()
		c.Handler().ServeHTTP(w, httptest.NewRequest(method, "/"+key(1), nil))
		if w.Code != http.StatusMethodNotAllowed {
			t.Errorf("%s answered %d", method, w.Code)
		}
	}
	if o.gets.Load()+o.heads.Load() != 0 {
		t.Fatal("a request that names no picture reached the origin")
	}
}

func TestADeletedPictureLeavesAtTheNextCheck(t *testing.T) {
	o := newOrigin(t)
	o.put(key(1), "a picture")
	o.put(key(2), "another")
	c, _ := open(t, o, nil)
	get(c, "/"+key(1))
	get(c, "/"+key(2))
	o.delete(key(1))
	c.Check(context.Background())
	if _, err := os.Stat(c.path(key(1))); !os.IsNotExist(err) {
		t.Fatalf("the deleted picture's copy is still on disk: %v", err)
	}
	// The origin's edge still has it. Neither a read nor the redirect brings it back.
	if o.edge[key(1)] == "" {
		t.Fatal("the test's edge should still hold the picture")
	}
	if r := get(c, "/"+key(1)); r.StatusCode != http.StatusNotFound {
		t.Fatalf("a deleted picture answered %d", r.StatusCode)
	}
	if _, err := os.Stat(c.path(key(1))); !os.IsNotExist(err) {
		t.Fatal("a deleted picture was kept again from the origin's edge")
	}
	if r := get(c, "/"+key(2)); r.StatusCode != 200 || o.gets.Load() > 3 {
		t.Fatalf("the other picture answered %d", r.StatusCode)
	}
}

func TestACopyNotConfirmedForLongIsNotServed(t *testing.T) {
	o := newOrigin(t)
	o.put(key(1), "a picture")
	c, at := open(t, o, nil)
	get(c, "/"+key(1))
	o.failing.Store(true)
	at.advance(89 * time.Minute)
	c.Check(context.Background())
	if r := get(c, "/"+key(1)); r.StatusCode != 200 {
		t.Fatalf("a copy confirmed 89 minutes ago answered %d", r.StatusCode)
	}
	at.advance(time.Minute)
	wantOrigin(t, o, get(c, "/"+key(1)), key(1))
	c.Check(context.Background())
	if stats := c.Stats(); stats.Pictures != 0 || stats.Bytes != 0 {
		t.Fatalf("an unconfirmed copy is still kept: %+v", stats)
	}
}

// Should the origin's edge ever answer the question itself, its yes is as old
// as it says.
func TestAnOldYesCountsAsOld(t *testing.T) {
	o := newOrigin(t)
	o.put(key(1), "a picture")
	o.headAge.Store(int64((100 * time.Minute).Seconds()))
	c, _ := open(t, o, nil)
	wantOrigin(t, o, get(c, "/"+key(1)), key(1))
}

func TestAnOriginThatIsSlowOrFailsIsLeftToTheReader(t *testing.T) {
	o := newOrigin(t)
	o.put(key(1), "a picture")
	o.slow.Store(300)
	c, _ := open(t, o, func(config *Config) { config.Patience = 40 * time.Millisecond })
	wantOrigin(t, o, get(c, "/"+key(1)), key(1))
	// The fetch went on: the next reader has it.
	deadline := time.Now().Add(3 * time.Second)
	for !c.has(key(1)) && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if r := get(c, "/"+key(1)); r.StatusCode != 200 {
		t.Fatalf("after the fetch: %d", r.StatusCode)
	}
	o.failing.Store(true)
	wantOrigin(t, o, get(c, "/"+key(2)), key(2))
}

func TestTheCopiesStayWithinTheirSize(t *testing.T) {
	o := newOrigin(t)
	for n := 1; n <= 4; n++ {
		o.put(key(n), strings.Repeat("x", 100))
	}
	c, _ := open(t, o, func(config *Config) { config.MaxBytes = 250 })
	get(c, "/"+key(1))
	get(c, "/"+key(2))
	get(c, "/"+key(1)) // read again: 2 is now the longest unread
	get(c, "/"+key(3))
	if !c.has(key(1)) || c.has(key(2)) || !c.has(key(3)) || c.Stats().Bytes != 200 {
		t.Fatalf("kept 1=%v 2=%v 3=%v, %d bytes", c.has(key(1)), c.has(key(2)), c.has(key(3)), c.Stats().Bytes)
	}
	if files, _ := os.ReadDir(c.config.Dir); len(files) != 2 {
		t.Fatalf("%d files on disk", len(files))
	}
}

func TestReadersBeyondTheLimitGoToTheOrigin(t *testing.T) {
	o := newOrigin(t)
	o.put(key(1), "a picture")
	c, _ := open(t, o, func(config *Config) { config.MaxTransfers = 2; config.MaxTransfersPerIP = 1 })
	request := httptest.NewRequest(http.MethodGet, "/"+key(1), nil)
	release, ok := c.reserve(request)
	if !ok {
		t.Fatal("the first reader was refused")
	}
	wantOrigin(t, o, get(c, "/"+key(1)), key(1)) // the same address again
	release()
	if r := get(c, "/"+key(1)); r.StatusCode != 200 {
		t.Fatalf("after the first left: %d", r.StatusCode)
	}
	if len(c.perIP) != 0 || len(c.transfers) != 0 {
		t.Fatal("a transfer was not given back")
	}
}

func TestAllReadersShareTheBandwidth(t *testing.T) {
	o := newOrigin(t)
	o.put(key(1), strings.Repeat("x", 100<<10))
	c, _ := open(t, o, func(config *Config) { config.BytesPerSecond = 200 << 10 })
	get(c, "/"+key(1)) // within the first second's worth
	begin := time.Now()
	get(c, "/"+key(1))
	get(c, "/"+key(1))
	if took := time.Since(begin); took < 300*time.Millisecond {
		t.Fatalf("300 KB at 200 KB/s took only %v more", took)
	}
}

func TestCopiesSurviveARestartOnceConfirmed(t *testing.T) {
	o := newOrigin(t)
	o.put(key(1), "a picture")
	o.put(key(2), "deleted meanwhile")
	c, _ := open(t, o, nil)
	get(c, "/"+key(1))
	get(c, "/"+key(2))
	_ = os.WriteFile(c.path(partPrefix+"x"), []byte("half"), 0o600)
	o.delete(key(2))
	again, _ := open(t, o, func(config *Config) { config.Dir = c.config.Dir })
	if again.Stats().Pictures != 2 {
		t.Fatalf("%d copies found", again.Stats().Pictures)
	}
	if r := get(again, "/"+key(2)); r.StatusCode != http.StatusNotFound {
		t.Fatalf("a picture deleted while the service was down answered %d", r.StatusCode)
	}
	if r := get(again, "/"+key(1)); r.StatusCode != 200 || o.gets.Load() != 2 {
		t.Fatalf("answer %d, %d reads of the origin", r.StatusCode, o.gets.Load())
	}
	if _, err := os.Stat(c.path(partPrefix + "x")); !os.IsNotExist(err) {
		t.Fatal("a half copy was left")
	}
}
