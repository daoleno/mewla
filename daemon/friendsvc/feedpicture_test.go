package friendsvc

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/friends"
	"github.com/daoleno/mewla/daemon/reqsign"
)

// photoBytes is a JPEG with a photo's kind of detail, which a flat test image has not.
func photoBytes(t *testing.T, w, h int) []byte {
	t.Helper()
	random := rand.New(rand.NewSource(1))
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			n := uint8(random.Intn(24))
			img.Set(x, y, color.RGBA{uint8(x*200/w) + n, uint8(y*200/h) + n, 90 + n, 255})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 92}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

type feedMedia struct {
	Kind     string `json:"kind"`
	URL      string `json:"url"`
	Fallback string `json:"fallback"`
	Width    int    `json:"width"`
	Height   int    `json:"height"`
	Bytes    int64  `json:"bytes"`
	Preview  string `json:"preview"`
	Poster   *struct {
		URL      string `json:"url"`
		Fallback string `json:"fallback"`
		Preview  string `json:"preview"`
	} `json:"poster"`
}

func (u *user) feedMedia() []feedMedia {
	u.h.t.Helper()
	var feed struct {
		Posts []struct{ Media []feedMedia }
	}
	u.ok("GET", "/feed", nil, &feed)
	var out []feedMedia
	for _, post := range feed.Posts {
		out = append(out, post.Media...)
	}
	return out
}

func decodePreview(t *testing.T, uri string) image.Config {
	t.Helper()
	raw, ok := strings.CutPrefix(uri, "data:image/webp;base64,")
	if !ok || len(uri) > maxPreview {
		t.Fatalf("preview = %.40s… (%d bytes)", uri, len(uri))
	}
	data, err := base64.StdEncoding.DecodeString(raw)
	if err != nil {
		t.Fatal(err)
	}
	config, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	return config
}

func TestAFeedPictureIsPhoneWideWebPWithAPreviewInTheAnswer(t *testing.T) {
	h := newHarness(t)
	alice := h.enabled("alice")
	original := photoBytes(t, 2048, 1024)
	alice.postWith("a photo", alice.uploadOK("image", "image/jpeg", original, 0, 0, "").ID)
	media := alice.feedMedia()
	if len(media) != 1 {
		t.Fatalf("media = %+v", media)
	}
	got := media[0]
	if got.Width != feedWidth || got.Height != 540 || got.Bytes >= int64(len(original))/2 {
		t.Fatalf("feed picture = %dx%d, %d of %d bytes", got.Width, got.Height, got.Bytes, len(original))
	}
	if preview := decodePreview(t, got.Preview); preview.Width != previewWidth || preview.Height != 16 {
		t.Fatalf("preview = %+v", preview)
	}
	// It is there as soon as the post is.
	status, body, header := h.get(got.URL)
	if status != 200 || header.Get("Content-Type") != "image/webp" || int64(len(body)) != got.Bytes {
		t.Fatalf("GET = %d %s, %d bytes", status, header.Get("Content-Type"), len(body))
	}
	if config, format, err := image.DecodeConfig(bytes.NewReader(body)); err != nil || format != "webp" || config.Width != feedWidth {
		t.Fatalf("decoded = %+v %s %v", config, format, err)
	}
	// A poster is a picture of the timeline too.
	poster := alice.uploadOK("poster", "image/jpeg", photoBytes(t, 720, 720), 0, 0, "")
	alice.postWith("a clip", alice.uploadOK("video", "video/mp4", mp4Bytes(5), 720, 720, poster.ID).ID)
	for _, item := range alice.feedMedia() {
		if item.Kind == "video" && (item.Poster == nil || !strings.HasSuffix(item.Poster.URL, ".webp") || !strings.HasSuffix(item.URL, ".mp4")) {
			t.Fatalf("video = %+v", item)
		} else if item.Kind == "video" {
			decodePreview(t, item.Poster.Preview)
		}
	}
}

// oldDatabase puts the store's media back to what the version before feed
// pictures left: no feed columns, its trigger, and only the uploads stored.
func (h *harness) oldDatabase() {
	h.t.Helper()
	db := h.store.DB()
	statements := []string{`DROP TRIGGER media_to_trash`}
	for _, column := range mediaColumnsSince {
		statements = append(statements, `ALTER TABLE media DROP COLUMN `+column[0])
	}
	statements = append(statements, `CREATE TRIGGER media_to_trash AFTER DELETE ON media BEGIN
		INSERT OR IGNORE INTO media_trash (key, created_at) VALUES (old.key, 1); END`)
	for _, statement := range statements {
		if _, err := db.Exec(statement); err != nil {
			h.t.Fatalf("%s: %v", statement, err)
		}
	}
	for _, name := range h.objects() {
		if strings.HasSuffix(name, ".webp") {
			_ = os.Remove(filepath.Join(h.media.Dir, name))
		}
	}
}

// reopen starts the service again on the same files, as a deploy does.
func (h *harness) reopen() {
	h.t.Helper()
	var path string
	if err := h.store.DB().QueryRow(`SELECT file FROM pragma_database_list WHERE name = 'main'`).Scan(&path); err != nil {
		h.t.Fatal(err)
	}
	_ = h.store.Close()
	store, err := OpenStore(path)
	if err != nil {
		h.t.Fatal(err)
	}
	h.t.Cleanup(func() { _ = store.Close() })
	h.store, h.service.config.Store = store, store
}

func TestPicturesFromBeforeGetTheirFeedPictureAndLoseBothWithTheirPost(t *testing.T) {
	h := newHarness(t)
	alice := h.enabled("alice")
	original := photoBytes(t, 1600, 1600)
	post := alice.postWith("an old photo", alice.uploadOK("image", "image/jpeg", original, 0, 0, "").ID)
	h.oldDatabase()
	h.reopen()
	// Until the sweep the upload itself is shown.
	if got := alice.feedMedia()[0]; !strings.HasSuffix(got.URL, ".jpg") || got.Width != 1600 || got.Preview != "" {
		t.Fatalf("before the sweep = %+v", got)
	}
	h.service.Sweep(context.Background())
	got := alice.feedMedia()[0]
	if !strings.HasSuffix(got.URL, ".webp") || got.Width != feedWidth || got.Bytes >= int64(len(original)) || got.Preview == "" {
		t.Fatalf("after the sweep = %+v", got)
	}
	before := strings.Join(h.objects(), " ")
	h.service.Sweep(context.Background())
	if after := strings.Join(h.objects(), " "); after != before {
		t.Fatalf("a second sweep made more objects: %s, then %s", before, after)
	}
	alice.ok("DELETE", "/posts/"+post.ID, nil, nil)
	if left := h.objects(); len(left) != 0 {
		t.Fatalf("objects after the post was deleted = %v", left)
	}
	if status, _, _ := h.get(got.URL); status != 404 {
		t.Fatalf("a deleted post's feed picture answers %d", status)
	}
}

// signed is a read of path signed by u's computer, not sent.
func (u *user) signed(method, path string) *http.Request {
	timestamp := strconv.FormatInt(u.h.clock.Now().UnixMilli(), 10)
	nonce, _ := randomHex(16)
	request, _ := http.NewRequest(method, u.h.server.URL+apiPrefix+path, http.NoBody)
	request.Header.Set("Authorization", reqsign.AccountScheme.Header(u.manager.PublicKeyHex(), timestamp, nonce,
		u.manager.CreateLinkSignature(reqsign.AccountScheme.Payload(method, apiPrefix+path, timestamp, nonce, nil))))
	return request
}

// slowBody hands out its data in pieces, pausing between them.
type slowBody struct {
	data  []byte
	pause time.Duration
}

func (s *slowBody) Read(p []byte) (int, error) {
	if len(s.data) == 0 {
		return 0, io.EOF
	}
	time.Sleep(s.pause)
	n := copy(p, s.data[:min(len(s.data), 4<<10)])
	s.data = s.data[n:]
	return n, nil
}

// The public listener speaks HTTP/2, whose streams have deadlines of their own:
// an upload slower than the server's read timeout still arrives.
func TestASlowUploadArrivesOverHTTP2(t *testing.T) {
	h := newHarness(t)
	alice := h.enabled("alice")
	server := httptest.NewUnstartedServer(h.service.Handler())
	server.EnableHTTP2 = true
	server.Config.ReadTimeout, server.Config.WriteTimeout = 200*time.Millisecond, 200*time.Millisecond
	server.StartTLS()
	defer server.Close()
	data := photoBytes(t, 400, 300)
	path := apiPrefix + "/media"
	timestamp := strconv.FormatInt(h.clock.Now().UnixMilli(), 10)
	nonce, _ := randomHex(16)
	claim := friends.UploadSignedBody(digest(data), "image", "image/jpeg", 0, 0, "")
	pieces := len(data)/(4<<10) + 1
	request, _ := http.NewRequest("PUT", server.URL+path, &slowBody{data: data, pause: 600 * time.Millisecond / time.Duration(pieces)})
	request.ContentLength = int64(len(data))
	request.Header.Set("Authorization", reqsign.AccountScheme.Header(alice.manager.PublicKeyHex(), timestamp, nonce,
		alice.manager.CreateLinkSignature(reqsign.AccountScheme.Payload("PUT", path, timestamp, nonce, claim))))
	request.Header.Set("Content-Type", "image/jpeg")
	request.Header.Set("X-Mewla-Sha256", digest(data))
	request.Header.Set("X-Mewla-Kind", "image")
	request.Header.Set("X-Mewla-Dims", "0x0")
	response, err := server.Client().Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if body, _ := io.ReadAll(response.Body); response.StatusCode != 201 || response.ProtoMajor != 2 {
		t.Fatalf("%s %d %s", response.Proto, response.StatusCode, body)
	}
}

// feedlessStore refuses feed pictures while down: an object store that failed in the middle of an upload.
type feedlessStore struct {
	*DirMediaStore
	down bool
}

func (f *feedlessStore) Put(ctx context.Context, key, mime, path string, size int64, sum string) error {
	if f.down && mime == feedMime {
		return errors.New("object store is down")
	}
	return f.DirMediaStore.Put(ctx, key, mime, path, size, sum)
}

func TestAFeedPictureTheStoreRefusedIsMadeByTheNextSweep(t *testing.T) {
	h := newHarness(t)
	store := &feedlessStore{DirMediaStore: h.media, down: true}
	h.service.config.Media = store
	alice := h.enabled("alice")
	alice.postWith("a photo", alice.uploadOK("image", "image/jpeg", photoBytes(t, 1200, 1200), 0, 0, "").ID)
	h.service.Sweep(context.Background())
	if got := alice.feedMedia()[0]; !strings.HasSuffix(got.URL, ".jpg") {
		t.Fatalf("while the store is down = %+v", got)
	}
	store.down = false
	h.service.Sweep(context.Background())
	if got := alice.feedMedia()[0]; !strings.HasSuffix(got.URL, ".webp") || got.Preview == "" {
		t.Fatalf("after the store recovered = %+v", got)
	}
}

func TestReadsAreGzippedForClientsThatTakeIt(t *testing.T) {
	h := newHarness(t)
	alice := h.enabled("alice")
	for range 9 {
		alice.postWith(strings.Repeat("the same words again ", 20))
	}
	answer := func(accept string) *httptest.ResponseRecorder {
		request := alice.signed("GET", "/feed")
		if accept != "" {
			request.Header.Set("Accept-Encoding", accept)
		}
		out := httptest.NewRecorder()
		h.service.Handler().ServeHTTP(out, request)
		return out
	}
	plain, packed := answer(""), answer("gzip")
	if plain.Header().Get("Content-Encoding") != "" || packed.Header().Get("Content-Encoding") != "gzip" || packed.Body.Len() > plain.Body.Len()/2 {
		t.Fatalf("plain %q %d bytes, gzip %q %d bytes", plain.Header().Get("Content-Encoding"), plain.Body.Len(), packed.Header().Get("Content-Encoding"), packed.Body.Len())
	}
	reader, err := gzip.NewReader(packed.Body)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := io.ReadAll(reader)
	if err != nil || !json.Valid(raw) || !bytes.Equal(raw, plain.Body.Bytes()) {
		t.Fatalf("gzip carries something else: %v", err)
	}
	// A refusal keeps its status.
	request, _ := http.NewRequest("GET", apiPrefix+"/feed", http.NoBody)
	request.Header.Set("Accept-Encoding", "gzip")
	refused := httptest.NewRecorder()
	h.service.Handler().ServeHTTP(refused, request)
	if refused.Code != 401 {
		t.Fatalf("unsigned = %d", refused.Code)
	}
}
