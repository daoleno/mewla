package feed

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
)

func TestThePicturesAndVideosOfAPage(t *testing.T) {
	base, _ := url.Parse("https://maker.example/news/kettle")
	shots := readShots([]byte(`<html><head><meta property="og:image" content="/share.jpg">
<script type="application/ld+json">{"@graph":[{"@type":"VideoObject","name":"The kettle pours","contentUrl":"https://maker.example/pour.mp4","thumbnailUrl":["/pour.jpg"],"duration":"PT2M5S"}]}</script></head>
<body><header><img src="/logo.png" alt="Maker"></header><nav><img src="/nav.png"></nav>
<main><header><img src="/tiny.jpg" srcset="/kettle-600.jpg 600w, /kettle-1600.jpg 1600w, /kettle-4000.jpg 4000w" alt="The kettle"></header>
<p>It rests at any degree.</p><figure><img data-src="/dial.jpg" src="data:image/gif;base64,x" alt="Avatar, the film"><figcaption>The dial</figcaption></figure>
<a href="/news/teapot"><img src="/teapot.jpg" alt="Another article"></a>
<a href="/big/lid.jpg"><img src="/lid.jpg" alt="The lid"></a>
<a href="//view.example/?url=/big/spout.jpg"><img src="/spout.jpg" alt="The spout"></a>
<img src="/avatar.jpg" width="64"><img src="/who.jpg" class="post__avatar"><img src="/who2.jpg" alt="头像"><img src="/icon.svg"><img src="http://plain.example/x.jpg">
<iframe src="https://www.youtube.com/embed/abcdefghijk?rel=0" title="Boiling"></iframe>
<img src="/dial.jpg?again"></main><footer><img src="/foot.jpg"></footer></body></html>`), base)
	var got []string
	for _, shot := range shots {
		line := shot.URL + "|" + shot.Words
		if shot.Film != nil {
			line = shot.Film.Kind + " " + shot.Film.URL + "|" + line
		}
		got = append(got, line)
	}
	want := []string{
		"file https://maker.example/pour.mp4|https://maker.example/pour.jpg|The kettle pours",
		"youtube https://www.youtube.com/watch?v=abcdefghijk|https://i.ytimg.com/vi/abcdefghijk/maxresdefault.jpg|Boiling",
		"https://maker.example/kettle-1600.jpg|The kettle", "https://maker.example/dial.jpg|Avatar, the film / The dial", "https://maker.example/lid.jpg|The lid", "https://maker.example/spout.jpg|The spout",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s", strings.Join(got, "\n"))
	}
	lines := shotLines(shots)
	if !strings.HasPrefix(lines[0], "1. video of 2:05: The kettle pours") || !strings.HasSuffix(lines[3], "after the words: …It rests at any degree.") {
		t.Errorf("%q", lines)
	}
	signed := "https://private-user-images.githubusercontent.com/1/2-01234567-89ab-cdef-0123-456789abcdef.mp4?jwt=x"
	if film := filmAt(signed); film == nil || *film != (Film{Kind: "file", URL: "https://github.com/user-attachments/assets/01234567-89ab-cdef-0123-456789abcdef"}) {
		t.Errorf("a signed address does not last: %+v", film)
	}
	watch, _ := url.Parse("https://www.bilibili.com/video/BV1xx411c7mD/")
	own := readShots([]byte(`<meta property="og:image" content="//i0.example/still.jpg"><meta itemprop="duration" content="PT1H1S"><p>words`), watch)
	if len(own) != 1 || *own[0].Film != (Film{Kind: "bilibili", URL: "https://www.bilibili.com/video/BV1xx411c7mD", Seconds: 3601}) || own[0].URL != "https://i0.example/still.jpg" {
		t.Errorf("%+v", own)
	}
}

func drawn(t *testing.T, width, height int, at func(x, y int) color.Color) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	for y := range height {
		for x := range width {
			img.Set(x, y, at(x, y))
		}
	}
	var out bytes.Buffer
	if err := png.Encode(&out, img); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

// Some sites give their pictures only to who shows their page, others not to who
// shows another's, and a page's own
// can be small, wide or high.
func TestAPictureIsGotForItsPage(t *testing.T) {
	asked := map[string]int{}
	var lock sync.Mutex
	sizes := map[string][2]int{"/late.png": {440, 248}, "/wide.png": {440, 248}, "/high.png": {252, 448}, "/face.png": {300, 300}, "/preview.png": {202, 460}}
	site := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/news" {
			if r.Referer() != "" {
				t.Errorf("a page is told where from: %q", r.Referer())
			}
			_, _ = w.Write([]byte(`<meta property="og:image" content="/wide.png"><p>words`))
			return
		}
		if (r.Referer() != "https://"+r.Host+"/") != (r.URL.Path == "/high.png") {
			http.Error(w, "", http.StatusForbidden)
			return
		}
		lock.Lock()
		asked[r.URL.Path]++
		first := asked[r.URL.Path] == 1
		lock.Unlock()
		if first && r.URL.Path == "/late.png" {
			http.Error(w, "", http.StatusBadGateway)
			return
		}
		size := sizes[r.URL.Path]
		_, _ = w.Write(drawn(t, size[0], size[1], func(x, y int) color.Color { return color.RGBA{uint8(x), uint8(y), uint8(x + y), 255} }))
	}))
	defer site.Close()
	was := pageClient
	pageClient = site.Client()
	defer func() { pageClient = was }()
	page, err := openPage(t.Context(), site.URL+"/news", true)
	if _, ok := fitPicture(page.Picture, pictureLeast, pictureEdge); err != nil || !ok {
		t.Errorf("the page's own picture: %v", err)
	}
	got := fetchShots(t.Context(), site.URL+"/news", []string{site.URL + "/wide.png", site.URL + "/high.png", site.URL + "/face.png", site.URL + "/preview.png", site.URL + "/late.png"})
	if got[4].width != 440 {
		t.Errorf("one that did not come at first is asked for again: %d after %d", got[4].width, asked["/late.png"])
	}
	if got[0].width != 440 || got[1].height != 448 || got[2].raw != nil || got[3].raw != nil {
		t.Errorf("%d %d %d", got[0].width, got[1].height, got[2].width)
	}
}

func same(t *testing.T, store *Store, name string, raw []byte) bool {
	t.Helper()
	kept, err := os.ReadFile(filepath.Join(store.Dir, name))
	if err != nil {
		t.Fatal(err)
	}
	return bytes.Equal(kept, raw)
}

func TestACardHasWhatItsPageShowsOnce(t *testing.T) {
	scene := func(by int) []byte {
		return drawn(t, 800, 450, func(x, y int) color.Color {
			return color.RGBA{uint8((x/by*67 + y/by*31) % 256), uint8(x / 4), uint8(y / 2), 255}
		})
	}
	code := drawn(t, 600, 600, func(x, y int) color.Color {
		if (x/20*7+y/20*13+x/20*(y/20))%5 < 2 {
			return color.Black
		}
		return color.White
	})
	if _, ok := fitPicture(code, shotLeast, shotEdge); ok {
		t.Error("a code to scan is a picture")
	}
	if _, ok := fitPicture(drawn(t, 1200, 300, func(x, y int) color.Color { return color.RGBA{uint8(x), uint8(y), 9, 255} }), shotLeast, shotEdge); ok {
		t.Error("a strip is a picture")
	}
	fit := func(raw []byte) fetched {
		one, ok := fitPicture(raw, shotLeast, shotEdge)
		if !ok {
			t.Fatal("not kept")
		}
		return one
	}
	store := &Store{Dir: t.TempDir()}
	a, b, c := scene(90), scene(130), scene(210)
	find := Find{page: Page{Picture: a}, Film: &Film{Kind: "file", URL: "https://maker.example/pour.mp4"}, looks: func() []fetched { return []fetched{fit(a), {}, fit(b), fit(c)} }}
	card := Card{ID: "fc-1"}
	store.picture(&card, find)
	if card.Film == nil || !strings.HasPrefix(card.Film.Still.File, "fc-1-film.") || !strings.HasPrefix(card.Picture, "fc-1.") || len(card.More) != 1 || !strings.HasPrefix(card.More[0].File, "fc-1-2.") {
		t.Fatalf("%+v", card)
	}
	if files, _ := os.ReadDir(store.Dir); len(files) != 3 {
		t.Errorf("%d files", len(files))
	}
	// A roundup's own picture may be of another of its things.
	among := Card{ID: "fc-3"}
	store.picture(&among, Find{Among: true, page: Page{Picture: a}, looks: func() []fetched { return []fetched{fit(b), {}} }})
	if want := fit(b); among.Picture == "" || len(among.More) != 0 || among.Width != want.width || !same(t, store, among.Picture, want.raw) {
		t.Errorf("%+v", among)
	}
	bareAmong := Card{ID: "fc-4"}
	if store.picture(&bareAmong, Find{Among: true, page: Page{Picture: a}}); bareAmong.Picture != "" {
		t.Errorf("%+v", bareAmong)
	}
	store.forget([]Card{card, among})
	if left, _ := filepath.Glob(filepath.Join(store.Dir, "*")); len(left) != 0 {
		t.Errorf("%v stayed", left)
	}
	bare := Card{ID: "fc-2"}
	store.picture(&bare, Find{Film: find.Film})
	if bare.Film != nil {
		t.Error("a video with nothing to see is on a card")
	}
}
