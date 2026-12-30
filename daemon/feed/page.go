package feed

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/png"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	_ "golang.org/x/image/webp"
	"golang.org/x/net/html"

	"github.com/daoleno/mewla/daemon/atomicfile"
	"github.com/daoleno/mewla/daemon/attachment"
	"github.com/daoleno/mewla/daemon/publicweb"
)

// Page is what this computer read of a card's page: the day it says it came
// out, the picture it gives for itself, and its words.
type Page struct {
	Published string
	// Modified is the last day its head says it was written anew, "" when it does not.
	Modified string
	Picture  []byte
	Text     string
	// Links is Text with the address behind each link: what a page that lists
	// others says.
	Links string
	// Shots are the pictures and videos in what it tells.
	Shots []Shot
	// At is the address of a paper's own page, when it was read by its DOI.
	At string
}

const (
	pageBytes    = 4 << 20
	pictureBytes = 12 << 20
	// pictureEdge is the longest side a card's picture is kept at.
	pictureEdge = 1200
	// A picture smaller than this on its longer side is a logo or an avatar: the
	// card goes without.
	pictureLeast = 320
	// pictureWide is the least any is wide: a high one narrower is a preview.
	pictureWide = 240
	pageTime    = 25 * time.Second
	// pageReader says who asks, and nothing of whose computer it is.
	pageReader = "Mozilla/5.0 (compatible; Mewla feed)"
)

var pageClient = publicweb.Client(20 * time.Second)

// openPage reads a page of the public web, with the picture it gives for itself.
func openPage(ctx context.Context, address string, withPicture bool) (Page, error) {
	ctx, cancel := context.WithTimeout(ctx, pageTime)
	defer cancel()
	u, err := url.Parse(address)
	if err != nil || u.Host == "" {
		return Page{}, errors.New("not an address")
	}
	if u.Scheme == "http" {
		u.Scheme = "https"
	}
	raw, at, err := get(ctx, u, "text/html,application/xhtml+xml", pageBytes)
	if err != nil {
		if doi := doiOf(address); doi != "" && ctx.Err() == nil {
			if paper, paperErr := readPaper(ctx, doi); paperErr == nil {
				return paper, nil
			}
		}
		return Page{}, err
	}
	published, modified, picture := readPage(raw)
	page := Page{Published: published, Modified: modified, Text: pageText(raw, nil), Links: pageText(raw, at)}
	if withPicture {
		page.Shots = readShots(raw, at)
		if from, err := at.Parse(picture); picture != "" && err == nil && from.Scheme == "https" && !drawnForSharing(from) {
			page.Picture, _ = getPicture(ctx, from, at, pictureBytes)
		}
	}
	return page, nil
}

func get(ctx context.Context, u *url.URL, accept string, most int64) ([]byte, *url.URL, error) {
	return getFrom(ctx, u, nil, accept, most)
}

// getPicture gets a picture of a page. Refused, it is asked for once more as a
// browser does that shows the page, with the page's site named: some sites give
// none without, others none with another's.
func getPicture(ctx context.Context, u, page *url.URL, most int64) ([]byte, error) {
	raw, _, err := getFrom(ctx, u, nil, "image/*", most)
	if errors.Is(err, errRefused) && page != nil {
		raw, _, err = getFrom(ctx, u, page, "image/*", most)
	}
	return raw, err
}

var errRefused = fmt.Errorf("HTTP %d", http.StatusForbidden)

func getFrom(ctx context.Context, u, page *url.URL, accept string, most int64) ([]byte, *url.URL, error) {
	if u.Scheme != "https" {
		return nil, nil, errors.New("not a secure address")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("Accept", accept)
	req.Header.Set("User-Agent", pageReader)
	if page != nil {
		req.Header.Set("Referer", "https://"+page.Host+"/")
	}
	resp, err := pageClient.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusForbidden {
		return nil, nil, errRefused
	}
	if resp.StatusCode != http.StatusOK {
		return nil, nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, most))
	return raw, resp.Request.URL, err
}

// readPage finds, in a page's own account of itself, the day it came out, the
// day it was last written anew, and its picture.
func readPage(raw []byte) (published, modified, picture string) {
	var days, others, anew []string
	first := func(days []string) string {
		for _, day := range days {
			if day = dayOf(day); day != "" {
				return day
			}
		}
		return ""
	}
	tokens := html.NewTokenizer(bytes.NewReader(raw))
	structured := false
	for {
		switch tokens.Next() {
		case html.ErrorToken:
			return first(append(days, others...)), first(anew), picture
		case html.TextToken:
			if structured {
				own, other, changed := structuredDays(tokens.Text())
				days, others, anew = append(days, own...), append(others, other...), append(anew, changed...)
			}
		case html.EndTagToken:
			structured = false
		case html.StartTagToken, html.SelfClosingTagToken:
			token := tokens.Token()
			at := map[string]string{}
			for _, a := range token.Attr {
				at[strings.ToLower(a.Key)] = strings.TrimSpace(a.Val)
			}
			structured = token.Data == "script" && strings.EqualFold(at["type"], "application/ld+json")
			if token.Data != "meta" || at["content"] == "" {
				continue
			}
			switch strings.ToLower(firstOf(at["property"], at["name"], at["itemprop"])) {
			case "article:published_time", "og:published_time", "datepublished", "citation_publication_date", "parsely-pub-date", "date", "dc.date", "dc.date.issued", "publish-date", "pubdate":
				// The page's head comes before what is inside it.
				days = append(days, at["content"])
			case "article:modified_time", "og:updated_time", "datemodified":
				anew = append(anew, at["content"])
			case "og:image", "og:image:url", "og:image:secure_url", "twitter:image", "twitter:image:src":
				if picture == "" {
					picture = at["content"]
				}
			}
		}
	}
}

// pageText is what a page says, without its scripts and styles, a line for
// each piece; with the address of the page, each link's own stands after its words.
func pageText(raw []byte, base *url.URL) string {
	var b strings.Builder
	tokens := html.NewTokenizer(bytes.NewReader(raw))
	skip := ""
	link, said := "", false
	for {
		switch tokens.Next() {
		case html.ErrorToken:
			return b.String()
		case html.StartTagToken:
			name, more := tokens.TagName()
			if string(name) == "a" && base != nil {
				link, said = "", false
				for more {
					var key, value []byte
					if key, value, more = tokens.TagAttr(); string(key) == "href" {
						if to, err := base.Parse(string(value)); err == nil && to.Scheme == "https" || err == nil && to.Scheme == "http" {
							link = to.String()
						}
					}
				}
			}
			if tag := string(name); skip == "" && (tag == "script" || tag == "style" || tag == "noscript" || tag == "svg" || tag == "template") {
				skip = tag
			}
		case html.EndTagToken:
			name, _ := tokens.TagName()
			switch tag := string(name); tag {
			case skip:
				skip = ""
			case "a":
				if link != "" && said {
					b.WriteString("<" + link + "> ")
				}
				link = ""
			case "p", "div", "li", "h1", "h2", "h3", "h4", "tr", "section", "article", "td", "dd", "dt", "blockquote", "pre":
				b.WriteString("\n")
			}
		case html.TextToken:
			if skip == "" {
				// The tokenizer's own buffer: read before the next token.
				if text := tidy(html.UnescapeString(string(tokens.Raw()))); text != "" {
					b.WriteString(text + " ")
					said = true
				}
			}
		}
	}
}

// linksMost is how many of a page's links the check is given.
const linksMost = 15

var linkOut = regexp.MustCompile(`([^<>\n]*)<(https?://[^<>\s]+)>`)

// linksOut are a page's links to other sites, each with the words before it,
// those nearest to what is said of the page first. A link that carries the
// site's own name is there to share the page.
func linksOut(links, address, said string) []string {
	want := map[string]bool{}
	for _, word := range wordsOf(said) {
		want[word] = true
	}
	own := siteOf(address)
	type link struct {
		line  string
		score int
	}
	var out []link
	seen := map[string]bool{}
	for _, m := range linkOut.FindAllStringSubmatch(links, -1) {
		at := sameAddress(m[2])
		if at == "" || seen[at] || own == "" || strings.Contains(strings.ToLower(m[2]), own) || len(m[2]) > 300 {
			continue
		}
		seen[at] = true
		words := []rune(tidy(m[1]))
		words = words[max(0, len(words)-120):]
		score := map[string]bool{}
		for _, word := range wordsOf(string(words) + " " + m[2]) {
			if want[word] {
				score[word] = true
			}
		}
		out = append(out, link{"- " + string(words) + " <" + m[2] + ">", len(score)})
	}
	slices.SortStableFunc(out, func(a, b link) int { return b.score - a.score })
	lines := []string{}
	for _, l := range out[:min(len(out), linksMost)] {
		lines = append(lines, l.line)
	}
	return lines
}

// passages are the parts of a page's words nearest to what is said of it, in
// the page's order: a changelog is a hundred times longer than its news.
func passages(page, said string, most int) string {
	const each = 500
	var parts []string
	var part strings.Builder
	for _, line := range strings.Split(page, "\n") {
		if line = tidy(line); line == "" {
			continue
		}
		for runes := []rune(line); len(runes) > 0; {
			cut := min(len(runes), each)
			part.WriteString(string(runes[:cut]) + "\n")
			runes = runes[cut:]
			if utf8.RuneCountInString(part.String()) >= each {
				parts = append(parts, part.String())
				part.Reset()
			}
		}
	}
	if part.Len() > 0 {
		parts = append(parts, part.String())
	}
	// A word that stands everywhere on the page says little of where to look.
	in := map[string]int{}
	for _, word := range wordsOf(said) {
		in[word] = 0
	}
	has := make([][]string, len(parts))
	for i, part := range parts {
		words := wordsOf(part)
		slices.Sort(words)
		for _, word := range slices.Compact(words) {
			if _, ok := in[word]; ok {
				in[word]++
				has[i] = append(has[i], word)
			}
		}
	}
	type scored struct {
		at    int
		score float64
	}
	order := make([]scored, len(parts))
	for i := range parts {
		order[i].at = i
		for _, word := range has[i] {
			order[i].score += math.Log(1 + float64(len(parts))/float64(in[word]))
		}
	}
	slices.SortStableFunc(order, func(a, b scored) int { return cmp.Compare(b.score, a.score) })
	keep := map[int]bool{}
	// The page's beginning names it and often dates it.
	left := most
	take := func(at int) bool {
		if at < 0 || at >= len(parts) || keep[at] {
			return true
		}
		if left -= utf8.RuneCountInString(parts[at]); left < 0 {
			return false
		}
		keep[at] = true
		return true
	}
	take(0)
	for _, s := range order {
		// With the part before it, where a changelog has the day.
		if !take(s.at) || !take(s.at-1) {
			break
		}
	}
	var out strings.Builder
	for i, part := range parts {
		if !keep[i] {
			continue
		}
		if i > 0 && !keep[i-1] {
			out.WriteString("[…]\n")
		}
		out.WriteString(part)
	}
	return out.String()
}

// wordsOf are a text's words and numbers of some length, lower case.
func wordsOf(text string) []string {
	return slices.DeleteFunc(strings.FieldsFunc(strings.ToLower(text), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }), func(word string) bool {
		return len(word) < 4 && strings.IndexFunc(word, unicode.IsDigit) < 0
	})
}

// structuredDays are the datePublished of a page's JSON-LD, the outermost first:
// own the article's, others those of what it is about. anew is when the article
// was last written anew.
func structuredDays(raw []byte) (own, others, anew []string) {
	var value any
	if json.Unmarshal(raw, &value) != nil {
		return nil, nil, nil
	}
	level := []any{value}
	for depth := 0; depth < 4 && len(level) > 0; depth++ {
		var next []any
		for _, value := range level {
			switch v := value.(type) {
			case []any:
				next = append(next, v...)
			case map[string]any:
				if day, ok := v["datePublished"].(string); ok {
					if kind := strings.ToLower(fmt.Sprint(v["@type"])); strings.Contains(kind, "article") || strings.Contains(kind, "posting") || strings.Contains(kind, "report") {
						own = append(own, day)
						if day, ok := v["dateModified"].(string); ok {
							anew = append(anew, day)
						}
					} else {
						others = append(others, day)
					}
				}
				if graph, ok := v["@graph"].([]any); ok {
					next = append(next, graph...)
				}
			}
		}
		level = next
	}
	return own, others, anew
}

func dayOf(text string) string {
	text = strings.TrimSpace(text)
	for _, layout := range []string{time.RFC3339, "2006-01-02T15:04:05Z0700", "2006-01-02T15:04:05", "2006-01-02 15:04:05", time.DateOnly, "2006/01/02", "January 2, 2006", "Jan 2, 2006", time.RFC1123, time.RFC1123Z} {
		if at, err := time.Parse(layout, text); err == nil {
			return at.Format(time.DateOnly)
		}
	}
	if len(text) > len(time.DateOnly) {
		if at, err := time.Parse(time.DateOnly, text[:len(time.DateOnly)]); err == nil {
			return at.Format(time.DateOnly)
		}
	}
	return ""
}

// flat says whether a picture is nearly all of one colour: a site's logo on a
// plain ground, which every page of it gives, tells nothing of the page.
func flat(picture image.Image) bool {
	const steps = 48
	bounds := picture.Bounds()
	seen := map[[3]uint32]int{}
	most := 0
	for y := range steps {
		for x := range steps {
			r, g, b, _ := picture.At(bounds.Min.X+(2*x+1)*bounds.Dx()/(2*steps), bounds.Min.Y+(2*y+1)*bounds.Dy()/(2*steps)).RGBA()
			colour := [3]uint32{r >> 12, g >> 12, b >> 12}
			seen[colour]++
			most = max(most, seen[colour])
		}
	}
	return most*100 > steps*steps*90
}

// drawnForSharing says whether a page's picture is one its site draws of the
// page's words for links to it: it shows nothing the card does not say.
func drawnForSharing(at *url.URL) bool {
	host, path := strings.ToLower(at.Host), strings.ToLower(at.Path)
	return host == "opengraph.githubassets.com" || strings.HasSuffix(host, "arxiv.org") && strings.Contains(path, "logo") || strings.Contains(path, "/og-image") && strings.Contains(host, "vercel.app")
}

// fitPicture has a picture ready for a card, sized for a phone; false when it is
// too small, a strip, a logo or a code to scan.
func fitPicture(raw []byte, least, edge int) (fetched, bool) {
	if len(raw) == 0 {
		return fetched{}, false
	}
	size, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || size.Width < pictureWide || max(size.Width, size.Height) < least || min(size.Width, size.Height) < least/2 || size.Width*10 > 27*size.Height || size.Height > 3*size.Width || int64(size.Width)*int64(size.Height) > attachment.FitImageMaxPixels {
		return fetched{}, false
	}
	picture, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil || flat(picture) || scanned(picture) {
		return fetched{}, false
	}
	fit, kind := attachment.FitImage(raw, edge)
	if size, _, err = image.DecodeConfig(bytes.NewReader(fit)); err != nil {
		return fetched{}, false
	}
	look := lookAt(picture)
	return fetched{raw: fit, kind: kind, width: size.Width, height: size.Height, print: printOf(picture), look: &look}, true
}

// keepPicture writes a card's picture beside the feed.
func (s *Store) keepPicture(name string, picture fetched) (Picture, bool) {
	extension := map[string]string{"image/jpeg": ".jpg", "image/png": ".png", "image/webp": ".webp", "image/gif": ".gif"}[picture.kind]
	if extension == "" || os.MkdirAll(s.Dir, 0o700) != nil || atomicfile.Write(filepath.Join(s.Dir, name+extension), picture.raw, 0o600) != nil {
		return Picture{}, false
	}
	return Picture{File: name + extension, Width: picture.width, Height: picture.height, Look: picture.look}, true
}
