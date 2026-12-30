package feed

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"image/jpeg"
	"maps"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	"golang.org/x/net/html"
)

const (
	// picturesEach is how many pictures a card has at most, the page's own first.
	picturesEach = 4
	// shotsMost is how many of a page's pictures the check chooses from.
	shotsMost = 14
	// shotLeast is the least a picture inside a page is on its longer side: less
	// is a mark, a face or a thumbnail. shotBytes is the most one weighs.
	shotLeast = 400
	shotBytes = 8 << 20
	// shotEdge is the longest side one is kept at.
	shotEdge = 1000
	// afterRunes is how much of the words before a picture is given with it.
	afterRunes = 60
)

// YouTube's still in the film's own shape, which not every film has, and the one
// each has, with black above and below.
const (
	youtubeWide   = "/maxresdefault.jpg"
	youtubeBarred = "/hqdefault.jpg"
)

// Shot is a picture inside a page, or a video of it, as the page has it.
type Shot struct {
	URL string `json:"url"`
	// Words are its own (what it says it shows, its caption), After the last
	// words before it.
	Words string `json:"words,omitempty"`
	After string `json:"after,omitempty"`
	// Film is set on a video; URL is then its still, "" when the page gives none.
	Film *Film `json:"film,omitempty"`
}

// Film is a page's own video: a file the page plays, or a player's address.
type Film struct {
	// Kind is "file", "youtube" or "bilibili".
	Kind string `json:"kind"`
	URL  string `json:"url"`
	// Seconds is how long it is, 0 when the page does not say.
	Seconds int `json:"seconds,omitempty"`
	Width   int `json:"width,omitempty"`
	Height  int `json:"height,omitempty"`
}

var (
	pictureName = regexp.MustCompile(`(?i)\.(jpe?g|png|webp|gif|avif)$`)
	// avatar is in a picture's class, or all it says of itself: a film has the name too.
	avatar     = regexp.MustCompile(`(?i)avatar.*\n|\n(?:avatar|头像)$`)
	youtubeID  = regexp.MustCompile(`(?:youtube(?:-nocookie)?\.com/(?:embed/|watch\?(?:[^#]*&)?v=|shorts/|v/)|youtu\.be/)([\w-]{11})(?:[^\w-]|$)`)
	bilibiliID = regexp.MustCompile(`(?:bilibili\.com/video/|bvid=)(BV[0-9A-Za-z]{10})`)
	githubFile = regexp.MustCompile(`^https://private-user-images\.githubusercontent\.com/\d+/\d+-([0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12})\.mp4\?`)
	lengthISO  = regexp.MustCompile(`^P(?:0D)?T(?:(\d+)H)?(?:(\d+)M)?(?:(\d+)(?:\.\d+)?S)?$`)
)

// filmAt is the video an address plays, nil when it is none that can be shown.
func filmAt(address string) *Film {
	if m := youtubeID.FindStringSubmatch(address); m != nil {
		return &Film{Kind: "youtube", URL: "https://www.youtube.com/watch?v=" + m[1]}
	}
	if m := bilibiliID.FindStringSubmatch(address); m != nil {
		return &Film{Kind: "bilibili", URL: "https://www.bilibili.com/video/" + m[1]}
	}
	if m := githubFile.FindStringSubmatch(address); m != nil {
		// GitHub signs a page's video for five minutes; this address stays.
		return &Film{Kind: "file", URL: "https://github.com/user-attachments/assets/" + m[1]}
	}
	if u, err := url.Parse(address); err == nil && u.Scheme == "https" && strings.EqualFold(path.Ext(u.Path), ".mp4") {
		return &Film{Kind: "file", URL: address}
	}
	return nil
}

func secondsOf(length string) int {
	if n, err := strconv.ParseFloat(strings.TrimSpace(length), 64); err == nil && n > 0 {
		return int(n)
	}
	m := lengthISO.FindStringSubmatch(strings.ToUpper(strings.TrimSpace(length)))
	if m == nil {
		return 0
	}
	h, _ := strconv.Atoi(m[1])
	min, _ := strconv.Atoi(m[2])
	s, _ := strconv.Atoi(m[3])
	return h*3600 + min*60 + s
}

// readShots finds the pictures and videos a page shows in what it tells, in its
// order: not those of its frame, nor the ones that lead to other pages.
func readShots(raw []byte, base *url.URL) []Shot {
	root, err := html.Parse(bytes.NewReader(raw))
	if err != nil || base == nil {
		return nil
	}
	var pictures, films []Shot
	var before string
	meta := map[string]string{}
	seen := map[string]bool{}
	full := func(address string) string {
		if at, err := base.Parse(strings.TrimSpace(address)); err == nil && address != "" && at.Scheme == "https" {
			return at.String()
		}
		return ""
	}
	film := func(address, still, length, words string, width, height int) {
		of := filmAt(full(address))
		if of == nil || seen[of.URL] {
			return
		}
		seen[of.URL] = true
		of.Seconds, of.Width, of.Height = secondsOf(length), width, height
		if still = full(still); still == "" && of.Kind == "youtube" {
			still = "https://i.ytimg.com/vi/" + of.URL[len(of.URL)-11:] + youtubeWide
		}
		films = append(films, Shot{URL: still, Words: clip(tidy(words), 160), After: before, Film: of})
	}
	var walk func(*html.Node, bool, string)
	walk = func(n *html.Node, inside bool, caption string) {
		at := map[string]string{}
		if n.Type == html.ElementNode {
			for _, a := range n.Attr {
				at[strings.ToLower(a.Key)] = strings.TrimSpace(a.Val)
			}
			switch n.Data {
			case "script":
				if strings.EqualFold(at["type"], "application/ld+json") && n.FirstChild != nil {
					for _, v := range videoObjects([]byte(n.FirstChild.Data)) {
						film(firstOf(v.Content, v.Embed), v.Still, v.Duration, v.Name, 0, 0)
						film(v.Embed, v.Still, v.Duration, v.Name, 0, 0)
					}
				}
				return
			case "style", "svg", "template", "nav", "footer", "aside", "form", "button":
				return
			case "header":
				if !inside {
					return
				}
			case "article", "main":
				inside = true
			case "a":
				// A picture that leads elsewhere is another page's, but not one that
				// leads to itself, large, by its address or through a viewer's.
				if to, err := base.Parse(at["href"]); err == nil && at["href"] != "" && !pictureName.MatchString(to.Path) && !pictureName.MatchString(to.RawQuery) && sameAddress(to.String()) != sameAddress(base.String()) {
					for c := n.FirstChild; c != nil; c = c.NextSibling {
						if c.Type == html.TextNode && tidy(c.Data) != "" {
							before = lastRunes(tidy(before+" "+c.Data), afterRunes)
						}
					}
					if of := filmAt(to.String()); of == nil {
						return
					}
				}
			case "figure":
				caption = tidy(textIn(n, "figcaption"))
			case "meta":
				if name := strings.ToLower(firstOf(at["property"], at["name"], at["itemprop"])); meta[name] == "" {
					meta[name] = at["content"]
				}
			case "iframe":
				film(firstOf(at["src"], at["data-src"]), "", "", firstOf(at["title"], caption), 0, 0)
			case "video":
				from := at["src"]
				for c := n.FirstChild; from == "" && c != nil; c = c.NextSibling {
					if c.Type == html.ElementNode && c.Data == "source" {
						for _, a := range c.Attr {
							if a.Key == "src" && filmAt(full(a.Val)) != nil {
								from = a.Val
							}
						}
					}
				}
				width, _ := strconv.Atoi(at["width"])
				height, _ := strconv.Atoi(at["height"])
				film(from, at["poster"], "", firstOf(at["title"], at["aria-label"], caption), width, height)
				return
			case "img":
				from := full(largest(at))
				u, err := url.Parse(from)
				width, wide := strconv.Atoi(at["width"])
				if err != nil || from == "" || strings.EqualFold(path.Ext(u.Path), ".svg") || avatar.MatchString(tidy(at["class"])+"\n"+tidy(at["alt"])) || wide == nil && width < pictureWide || seen[u.Host+u.Path] {
					return
				}
				seen[u.Host+u.Path] = true
				words := tidy(at["alt"])
				if caption != "" && caption != words {
					words = tidy(words + " / " + caption)
				}
				pictures = append(pictures, Shot{URL: from, Words: clip(strings.TrimPrefix(words, "/ "), 160), After: before})
				return
			}
		}
		if n.Type == html.TextNode {
			if text := tidy(n.Data); text != "" {
				before = lastRunes(tidy(before+" "+text), afterRunes)
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c, inside, caption)
		}
	}
	walk(root, false, "")
	// The page itself is the video, as on YouTube, or names one as its own.
	length := firstOf(meta["og:video:duration"], meta["video:duration"], meta["duration"])
	still := firstOf(meta["og:image"], meta["twitter:image"])
	width, _ := strconv.Atoi(meta["og:video:width"])
	height, _ := strconv.Atoi(meta["og:video:height"])
	own := films
	films = nil
	film(base.String(), still, length, meta["og:title"], width, height)
	for _, name := range []string{"og:video:secure_url", "og:video:url", "og:video", "twitter:player:stream", "twitter:player"} {
		film(meta[name], still, length, meta["og:title"], width, height)
	}
	films = append(films, own...)
	return append(films[:min(len(films), 3)], pictures[:min(len(pictures), shotsMost)]...)
}

type videoObject struct{ Name, Content, Embed, Still, Duration string }

// videoObjects are the videos a page's JSON-LD tells of.
func videoObjects(raw []byte) (out []videoObject) {
	var value any
	if json.Unmarshal(raw, &value) != nil {
		return nil
	}
	var walk func(any, int)
	walk = func(value any, depth int) {
		if depth > 6 {
			return
		}
		switch v := value.(type) {
		case []any:
			for _, one := range v {
				walk(one, depth+1)
			}
		case map[string]any:
			if fmt.Sprint(v["@type"]) == "VideoObject" {
				word := func(key string) string {
					if many, ok := v[key].([]any); ok && len(many) > 0 {
						return fmt.Sprint(many[0])
					}
					s, _ := v[key].(string)
					return s
				}
				out = append(out, videoObject{word("name"), word("contentUrl"), word("embedUrl"), word("thumbnailUrl"), word("duration")})
				return
			}
			for _, key := range slices.Sorted(maps.Keys(v)) {
				walk(v[key], depth+1)
			}
		}
	}
	walk(value, 0)
	return out
}

// largest is the address of the largest an <img> offers, up to what a phone uses.
func largest(at map[string]string) string {
	from := firstOf(at["data-src"], at["data-original"], at["data-lazy-src"], at["src"])
	if strings.HasPrefix(from, "data:") {
		from = ""
	}
	best := 0
	for _, one := range strings.Split(firstOf(at["srcset"], at["data-srcset"]), ", ") {
		if parts := strings.Fields(strings.TrimSuffix(tidy(one), ",")); len(parts) == 2 && strings.HasSuffix(parts[1], "w") {
			if width, _ := strconv.Atoi(strings.TrimSuffix(parts[1], "w")); width > best && (width <= 2000 || best == 0) {
				best, from = width, parts[0]
			}
		}
	}
	return from
}

func textIn(n *html.Node, tag string) string {
	if n.Type == html.ElementNode && n.Data == tag {
		var b strings.Builder
		for one := range n.Descendants() {
			if one.Type == html.TextNode {
				b.WriteString(one.Data + " ")
			}
		}
		return b.String()
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if text := textIn(c, tag); text != "" {
			return text
		}
	}
	return ""
}

func clip(text string, most int) string {
	if runes := []rune(text); len(runes) > most {
		return string(runes[:most])
	}
	return text
}

func lastRunes(text string, most int) string {
	if n := utf8.RuneCountInString(text); n > most {
		return string([]rune(text)[n-most:])
	}
	return text
}

// shotLines are a page's pictures and videos for the check, by their numbers.
func shotLines(shots []Shot) []string {
	var out []string
	for i, shot := range shots {
		kind := "picture"
		if shot.Film != nil {
			kind = "video"
			if s := shot.Film.Seconds; s > 0 {
				kind += fmt.Sprintf(" of %d:%02d", s/60, s%60)
			}
		}
		line := fmt.Sprintf("%d. %s: %s", i+1, kind, firstOf(shot.Words, "(no words of its own)"))
		if shot.After != "" {
			line += " — after the words: …" + shot.After
		}
		out = append(out, line)
	}
	return out
}

// fetched is a picture that was fetched and holds, ready to be written.
type fetched struct {
	raw           []byte
	kind          string
	width, height int
	print         uint64
	look          *Look
}

// fetchShots gets the pictures at these addresses, of this page, those that show
// something; one that is none comes back empty.
func fetchShots(ctx context.Context, of string, addresses []string) []fetched {
	page, err := url.Parse(of)
	if err != nil || page.Host == "" {
		page = nil
	}
	out := make([]fetched, len(addresses))
	var wait sync.WaitGroup
	for i, address := range addresses {
		u, err := url.Parse(address)
		if err != nil || address == "" {
			continue
		}
		wait.Add(1)
		go func() {
			defer wait.Done()
			raw, err := getPicture(ctx, u, page, shotBytes)
			if err != nil && !errors.Is(err, errRefused) && ctx.Err() == nil {
				// A picture's host that did not answer once is asked again: the card stands without for good.
				raw, err = getPicture(ctx, u, page, shotBytes)
			}
			if err != nil && strings.HasSuffix(u.Path, youtubeWide) {
				barred := *u
				barred.Path = strings.TrimSuffix(u.Path, youtubeWide) + youtubeBarred
				if raw, err = getPicture(ctx, &barred, page, shotBytes); err == nil {
					raw = unbarred(raw)
				}
			}
			if err == nil {
				out[i], _ = fitPicture(raw, shotLeast, shotEdge)
			}
		}()
	}
	wait.Wait()
	return out
}

// unbarred is the middle of a 4:3 still of a wide film.
func unbarred(raw []byte) []byte {
	picture, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil
	}
	bounds := picture.Bounds()
	high := bounds.Dx() * 9 / 16
	out := image.NewRGBA(image.Rect(0, 0, bounds.Dx(), high))
	draw.Draw(out, out.Bounds(), picture, image.Pt(bounds.Min.X, bounds.Min.Y+(bounds.Dy()-high)/2), draw.Src)
	var b bytes.Buffer
	if jpeg.Encode(&b, out, &jpeg.Options{Quality: 88}) != nil {
		return nil
	}
	return b.Bytes()
}

// scanned says whether a picture is a code to scan: black and white alone, in
// small squares all over.
func scanned(picture image.Image) bool {
	const steps = 96
	bounds := picture.Bounds()
	plain, turns := 0, 0
	for y := range steps {
		was := false
		for x := range steps {
			r, g, b, _ := picture.At(bounds.Min.X+(2*x+1)*bounds.Dx()/(2*steps), bounds.Min.Y+(2*y+1)*bounds.Dy()/(2*steps)).RGBA()
			light := (r + g + b) / 3 >> 8
			if light < 60 || light > 195 {
				plain++
			}
			if dark := light < 128; x > 0 && dark != was {
				turns++
			}
			was = light < 128
		}
	}
	return plain*100 > steps*steps*90 && turns > steps*10
}

// printOf is a picture's rough look: two that differ in few bits are one.
func printOf(picture image.Image) uint64 {
	bounds := picture.Bounds()
	light := func(col, row int) uint32 {
		var sum uint32
		for dy := range 4 {
			for dx := range 4 {
				r, g, b, _ := picture.At(bounds.Min.X+(col*4+dx)*bounds.Dx()/36, bounds.Min.Y+(row*4+dy)*bounds.Dy()/32).RGBA()
				sum += (r*3 + g*6 + b) / 10 >> 8
			}
		}
		return sum
	}
	var out uint64
	for row := range 8 {
		for col := range 8 {
			if light(col, row) > light(col+1, row) {
				out |= 1 << (row*8 + col)
			}
		}
	}
	return out
}
