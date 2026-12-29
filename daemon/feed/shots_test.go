package feed

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestThePicturesAndVideosOfAPage(t *testing.T) {
	base, _ := url.Parse("https://maker.example/news/kettle")
	shots := readShots([]byte(`<html><head><meta property="og:image" content="/share.jpg">
<script type="application/ld+json">{"@graph":[{"@type":"VideoObject","name":"The kettle pours","contentUrl":"https://maker.example/pour.mp4","thumbnailUrl":["/pour.jpg"],"duration":"PT2M5S"}]}</script></head>
<body><header><img src="/logo.png" alt="Maker"></header><nav><img src="/nav.png"></nav>
<main><header><img src="/tiny.jpg" srcset="/kettle-600.jpg 600w, /kettle-1600.jpg 1600w, /kettle-4000.jpg 4000w" alt="The kettle"></header>
<p>It rests at any degree.</p><figure><img data-src="/dial.jpg" src="data:image/gif;base64,x"><figcaption>The dial</figcaption></figure>
<a href="/news/teapot"><img src="/teapot.jpg" alt="Another article"></a>
<a href="/big/lid.jpg"><img src="/lid.jpg" alt="The lid"></a>
<img src="/avatar.jpg" width="64"><img src="/icon.svg"><img src="http://plain.example/x.jpg">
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
		"https://maker.example/kettle-1600.jpg|The kettle", "https://maker.example/dial.jpg|The dial", "https://maker.example/lid.jpg|The lid",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s", strings.Join(got, "\n"))
	}
	lines := shotLines(shots)
	if !strings.HasPrefix(lines[0], "1. video of 2:05: The kettle pours") || !strings.HasSuffix(lines[3], "after the words: …It rests at any degree.") {
		t.Errorf("%q", lines)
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
	store.forget([]Card{card})
	if left, _ := filepath.Glob(filepath.Join(store.Dir, "*")); len(left) != 0 {
		t.Errorf("%v stayed", left)
	}
	bare := Card{ID: "fc-2"}
	store.picture(&bare, Find{Film: find.Film})
	if bare.Film != nil {
		t.Error("a video with nothing to see is on a card")
	}
}
