package feed

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"net/url"
	"strings"
	"testing"
)

func TestReadPage(t *testing.T) {
	for name, c := range map[string]struct{ page, day, picture string }{
		"meta":              {`<meta property="article:published_time" content="2030-03-05T23:30:00+08:00"><meta property="og:image" content="/a.png"><meta name="twitter:image" content="/b.png">`, "2030-03-05", "/a.png"},
		"json-ld":           {`<script type="application/ld+json">{"@graph":[{"@type":"WebSite"},{"datePublished":"2030-03-04","author":{"datePublished":"1999-01-01"}}]}</script>`, "2030-03-04", ""},
		"other scripts":     {`<script>{"datePublished":"2030-03-04"}</script>`, "", ""},
		"a day in no shape": {`<meta name="date" content="last week">`, "", ""},
	} {
		if day, _, picture := readPage([]byte(c.page)); day != c.day || picture != c.picture {
			t.Errorf("%s: %q %q", name, day, picture)
		}
	}
}

func TestPageTextAndPassages(t *testing.T) {
	text := pageText([]byte(`<style>p{}</style><h1>Notes &amp; news</h1><script>var secret=1</script><p>One <b>two</b></p>`), nil)
	if strings.Contains(text, "secret") || strings.Contains(text, "p{}") || !strings.Contains(text, "Notes & news") || !strings.Contains(text, "One two") {
		t.Errorf("%q", text)
	}
	long := "The changelog\n" + strings.Repeat("Nothing of note happened here at all.\n", 400) + "Version 7.3.1 doubles the kettle's speed.\n" + strings.Repeat("And more of the same as before.\n", 400)
	got := passages(long, "Version 7.3.1 doubles kettle speed", 3000)
	if len([]rune(got)) > 3200 || !strings.Contains(got, "7.3.1") || !strings.HasPrefix(got, "The changelog") {
		t.Errorf("%d runes: %.200s", len([]rune(got)), got)
	}
}

func TestOnlyAPictureThatShowsSomethingIsKept(t *testing.T) {
	draw := func(width, height int, busy bool) []byte {
		img := image.NewRGBA(image.Rect(0, 0, width, height))
		for y := range height {
			for x := range width {
				img.Set(x, y, color.RGBA{250, 250, 250, 255})
				if busy {
					img.Set(x, y, color.RGBA{uint8(x), uint8(y), uint8(x ^ y), 255})
				}
			}
		}
		var out bytes.Buffer
		if err := png.Encode(&out, img); err != nil {
			t.Fatal(err)
		}
		return out.Bytes()
	}
	store := &Store{Dir: t.TempDir()}
	if file, width, height, ok := store.keepPicture("fc-1", draw(1600, 800, true)); !ok || width != 2*height || !strings.HasPrefix(file, "fc-1.") {
		t.Errorf("%q %dx%d %v", file, width, height, ok)
	}
	for name, raw := range map[string][]byte{"an avatar": draw(200, 200, true), "a logo on a ground": draw(1200, 630, false), "no picture": []byte("<html>"), "none": nil} {
		if _, _, _, ok := store.keepPicture("fc-2", raw); ok {
			t.Errorf("%s was kept", name)
		}
	}
}

func TestSameAddress(t *testing.T) {
	if a, b := sameAddress("https://www.A.example/x/?utm_source=n&id=2"), sameAddress("http://a.example/x?id=2"); a != b || a == "" {
		t.Errorf("%q %q", a, b)
	}
	for _, not := range []string{"", "file:///etc/passwd", "javascript:1", "https://user:pw@a.example/"} {
		if sameAddress(not) != "" {
			t.Errorf("%q is an address", not)
		}
	}
}

func TestADayAPageWasWrittenAnewIsItsOwn(t *testing.T) {
	const want = "2030-03-06"
	for page, day := range map[string]string{
		`<meta content="2030-03-06T00:00:00Z" property="article:modified_time">`:                                                                                                                                                     want,
		`<meta property='article:modified_time' content='2030-03-06T00:00:00Z'>`:                                                                                                                                                     want,
		`<script type="application/ld+json">{"@type":"Article","datePublished":"2028-01-02", "dateModified": "2030-03-06"}</script>`:                                                                                                 want,
		`<script type="application/ld+json">{"@type":"NewsArticle","datePublished":"2028-01-02","dateModified":"2028-01-03","mentions":[{"@type":"NewsArticle","datePublished":"2030-03-05","dateModified":"2030-03-06"}]}</script>`: "2028-01-03",
		`<p>"dateModified": "2030-03-06"</p>`: "",
	} {
		if _, anew, _ := readPage([]byte(page)); anew != day {
			t.Errorf("%s: %q", page, anew)
		}
	}
}

func TestPageLinks(t *testing.T) {
	base, _ := url.Parse("https://news.example/best")
	got := tidy(pageText([]byte(`<a href="vote?id=7"><div></div></a><a href="https://a.example/x?b=1&amp;c=2">A thing</a> 90 points <a href="item?id=7">12&nbsp;comments</a> <a href="javascript:1">hide</a>`), base))
	if want := "A thing <https://a.example/x?b=1&c=2> 90 points 12 comments <https://news.example/item?id=7> hide"; got != want {
		t.Errorf("%q", got)
	}
}

func TestAnArticlesDayComesBeforeThatOfWhatItIsAbout(t *testing.T) {
	product := `<script type="application/ld+json">{"@type":"SoftwareApplication","datePublished":"2030-01-02"}</script>`
	article := `<script type="application/ld+json">{"@graph":[{"@type":["BlogPosting"],"datePublished":"2030-03-05T00:00:00.000Z"}]}</script>`
	for page, want := range map[string]string{product + article: "2030-03-05", article + product: "2030-03-05", product: "2030-01-02"} {
		if day, _, _ := readPage([]byte(page)); day != want {
			t.Errorf("%s: %s", page, day)
		}
	}
}
