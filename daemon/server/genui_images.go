package server

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/daoleno/mewla/daemon/connections"
)

// A card's pictures (`<Image query="…">`, daemon/genui): the card cannot reach the network, so the computer finds a
// picture for the words through the person's Onlora account (its search_library read tool, openly licensed images),
// fetches it and hands it to the card as a data URI with its credit. Without Onlora connected, or with that read not
// allowed, the card shows the words instead.

// cardImage is one found picture: a data URI and who to credit; Src "none" when nothing could be found.
type cardImage struct {
	Src    string `json:"src"`
	Credit string `json:"credit,omitempty"`
}

// imageReader is what the finder needs of the plugins (connections.Manager).
type imageReader interface {
	ReadAccounts(integration string) []connections.ReadAccount
	ReadTool(ctx context.Context, accountID, tool string, args map[string]any) (connections.ReadResult, error)
}

const (
	imageSearchTool = "search_library"
	imageMaxBytes   = 1 << 20
	imageKept       = 48
)

type imageFinder struct {
	reader imageReader
	client *http.Client

	mu    sync.Mutex
	found map[string]*imageSearch
	order []string
}

type imageSearch struct {
	done  chan struct{}
	image cardImage
}

func newImageFinder(reader imageReader) *imageFinder {
	return &imageFinder{reader: reader, client: publicHTTPClient(10 * time.Second), found: map[string]*imageSearch{}}
}

func imageKey(query string) string { return strings.ToLower(strings.Join(strings.Fields(query), " ")) }

// start begins finding a picture for the words, once per words: a card's build starts it as soon as its tag is
// whole, so the picture is often there by the time the card asks.
func (f *imageFinder) start(query string) *imageSearch {
	key := imageKey(query)
	if key == "" || len(key) > 200 {
		return nil
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if s, ok := f.found[key]; ok {
		return s
	}
	s := &imageSearch{done: make(chan struct{})}
	f.found[key] = s
	f.order = append(f.order, key)
	if len(f.order) > imageKept {
		delete(f.found, f.order[0])
		f.order = f.order[1:]
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		s.image = f.search(ctx, key)
		close(s.done)
	}()
	return s
}

// find waits up to wait for the picture of the words.
func (f *imageFinder) find(ctx context.Context, query string, wait time.Duration) (cardImage, bool) {
	s := f.start(query)
	if s == nil {
		return cardImage{Src: "none"}, true
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-s.done:
		return s.image, true
	case <-timer.C:
		return cardImage{}, false
	case <-ctx.Done():
		return cardImage{}, false
	}
}

func (f *imageFinder) account() string {
	if f.reader == nil {
		return ""
	}
	for _, a := range f.reader.ReadAccounts("onlora") {
		if a.Enabled && a.Reads[imageSearchTool] {
			return a.ID
		}
	}
	return ""
}

type libraryResult struct {
	Kind       string `json:"kind"`
	PreviewURL string `json:"previewUrl"`
	Author     string `json:"author"`
	License    string `json:"license"`
	Provider   string `json:"provider"`
}

func (f *imageFinder) search(ctx context.Context, query string) cardImage {
	account := f.account()
	if account == "" {
		return cardImage{Src: "none"}
	}
	result, err := f.reader.ReadTool(ctx, account, imageSearchTool, map[string]any{"query": query, "kind": "image", "limit": 4})
	if err != nil {
		return cardImage{Src: "none"}
	}
	for _, r := range libraryResults(result.Body) {
		if r.Kind != "" && r.Kind != "image" {
			continue
		}
		src, err := f.fetch(ctx, r.PreviewURL)
		if err != nil {
			continue
		}
		credit := strings.TrimSpace(strings.Join(creditParts(r.Author, r.License), " · "))
		return cardImage{Src: src, Credit: credit}
	}
	return cardImage{Src: "none"}
}

func creditParts(values ...string) []string {
	var out []string
	for _, v := range values {
		if v = strings.TrimSpace(v); v != "" {
			out = append(out, v)
		}
	}
	return out
}

// libraryResults reads search_library's results from an MCP tool result: its structuredContent, else the JSON text.
func libraryResults(body []byte) []libraryResult {
	var call struct {
		Structured struct {
			Results []libraryResult `json:"results"`
		} `json:"structuredContent"`
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
		Results []libraryResult `json:"results"`
	}
	if json.Unmarshal(body, &call) != nil {
		return nil
	}
	if len(call.Structured.Results) > 0 {
		return call.Structured.Results
	}
	if len(call.Results) > 0 {
		return call.Results
	}
	for _, c := range call.Content {
		var text struct {
			Results []libraryResult `json:"results"`
		}
		if c.Type == "text" && json.Unmarshal([]byte(c.Text), &text) == nil && len(text.Results) > 0 {
			return text.Results
		}
	}
	return nil
}

// fetch reads an image of the web (https, a public address, at most 1 MiB) as a data URI.
func (f *imageFinder) fetch(ctx context.Context, raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return "", errors.New("not an https image")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Accept", "image/*")
	resp, err := f.client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	kind, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if !imageType.MatchString(kind) {
		return "", errors.New("not an image")
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, imageMaxBytes+1))
	if err != nil || len(body) > imageMaxBytes || len(body) == 0 {
		return "", errors.New("image too large or empty")
	}
	return "data:" + kind + ";base64," + base64.StdEncoding.EncodeToString(body), nil
}

var imageType = regexp.MustCompile(`^image/(png|jpeg|gif|webp)$`)

// cardImageQueries are the words of a card's whole <Image query="…"> tags: their search starts at its build.
var cardImageQueries = regexp.MustCompile(`<Image\b[^>]*?\bquery=(?:"([^"]{1,200})"|'([^']{1,200})'|\{\s*"([^"]{1,200})"\s*\})[^>]*?/?>`)

func imageQueries(source string) []string {
	var out []string
	for _, m := range cardImageQueries.FindAllStringSubmatch(source, 16) {
		out = append(out, m[1]+m[2]+m[3])
	}
	return out
}

// publicHTTPClient dials only public addresses (and the fake-IP answers of a local proxy, which the TLS name check
// still holds to the real host): a search result cannot point the computer at its own network.
func publicHTTPClient(timeout time.Duration) *http.Client {
	dialer := &net.Dialer{Timeout: 5 * time.Second}
	transport := &http.Transport{
		Proxy: nil,
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(address)
			if err != nil {
				return nil, err
			}
			ips, err := net.DefaultResolver.LookupIP(ctx, "ip", host)
			if err != nil {
				return nil, err
			}
			for _, ip := range ips {
				if !publicAddress(ip) {
					return nil, errors.New("not a public address")
				}
			}
			if len(ips) == 0 {
				return nil, errors.New("no address")
			}
			return dialer.DialContext(ctx, network, net.JoinHostPort(ips[0].String(), port))
		},
		TLSHandshakeTimeout:   5 * time.Second,
		ResponseHeaderTimeout: 8 * time.Second,
		MaxIdleConns:          4,
	}
	return &http.Client{Timeout: timeout, Transport: transport, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 3 || req.URL.Scheme != "https" {
			return errors.New("redirect refused")
		}
		return nil
	}}
}

var fakeIPs = &net.IPNet{IP: net.IPv4(198, 18, 0, 0), Mask: net.CIDRMask(15, 32)}

func publicAddress(ip net.IP) bool {
	if fakeIPs.Contains(ip) {
		return true
	}
	if !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() {
		return false
	}
	if v4 := ip.To4(); v4 != nil && v4[0] == 100 && v4[1]&0xc0 == 64 {
		return false // carrier NAT, Tailscale
	}
	return true
}
