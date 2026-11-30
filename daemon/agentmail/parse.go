package agentmail

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/mail"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/net/html"
	"golang.org/x/text/encoding/htmlindex"
)

// Parsed is what an agent needs from one message.
type Parsed struct {
	From        string       `json:"from"`
	To          string       `json:"to,omitempty"`
	Subject     string       `json:"subject"`
	Date        time.Time    `json:"date,omitempty"`
	MessageID   string       `json:"message_id,omitempty"`
	Text        string       `json:"text"`
	HasHTML     bool         `json:"has_html"`
	Codes       []string     `json:"codes,omitempty"`
	Links       []string     `json:"links,omitempty"`
	Attachments []Attachment `json:"attachments,omitempty"`
	html        string
}

// Attachment describes one attached file; its bytes stay in the raw message.
type Attachment struct {
	Index       int    `json:"index"`
	Filename    string `json:"filename"`
	ContentType string `json:"content_type"`
	Size        int    `json:"size"`
	data        []byte
}

const (
	maxTextRunes = 20000
	maxParts     = 64
	maxLinks     = 30
	maxDepth     = 8
)

var headerDecoder = &mime.WordDecoder{CharsetReader: charsetReader}

// Parse reads an RFC 5322 message. A message it cannot fully read still
// gives what it could.
func Parse(raw []byte) Parsed {
	message, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		return Parsed{Text: clipText(string(raw))}
	}
	parsed := Parsed{
		From:      decodeHeader(message.Header.Get("From")),
		To:        decodeHeader(message.Header.Get("To")),
		Subject:   decodeHeader(message.Header.Get("Subject")),
		MessageID: strings.TrimSpace(message.Header.Get("Message-Id")),
	}
	if date, err := message.Header.Date(); err == nil {
		parsed.Date = date
	}
	walker := &partWalker{}
	walker.walk(textproto(message.Header), message.Body, 0)
	text := walker.text
	if walker.html != "" {
		parsed.HasHTML = true
		parsed.html = walker.html
		if strings.TrimSpace(text) == "" {
			text = htmlToText(walker.html)
		}
	}
	parsed.Text = clipText(strings.TrimSpace(normalizeNewlines(text)))
	parsed.Attachments = walker.attachments
	parsed.Links = findLinks(walker.html, text)
	parsed.Codes = findCodes(parsed.Subject, text)
	return parsed
}

// HTML returns the message's HTML part, if it has one.
func (p Parsed) HTML() string { return p.html }

// AttachmentData returns the bytes of attachment index (from Attachments).
func (p Parsed) AttachmentData(index int) ([]byte, bool) {
	for _, a := range p.Attachments {
		if a.Index == index {
			return a.data, true
		}
	}
	return nil, false
}

type header interface{ Get(string) string }

type textproto mail.Header

func (h textproto) Get(key string) string { return mail.Header(h).Get(key) }

type partWalker struct {
	text, html  string
	attachments []Attachment
	parts       int
}

func (w *partWalker) walk(h header, body io.Reader, depth int) {
	w.parts++
	if w.parts > maxParts || depth > maxDepth {
		return
	}
	mediaType, params, err := mime.ParseMediaType(h.Get("Content-Type"))
	if err != nil {
		mediaType, params = "text/plain", map[string]string{}
	}
	if strings.HasPrefix(mediaType, "multipart/") {
		reader := multipart.NewReader(body, params["boundary"])
		for {
			part, err := reader.NextRawPart()
			if err != nil {
				return
			}
			w.walk(part.Header, part, depth+1)
		}
	}
	data, err := io.ReadAll(io.LimitReader(decodeTransfer(h.Get("Content-Transfer-Encoding"), body), 25<<20))
	if err != nil && len(data) == 0 {
		return
	}
	disposition, dispositionParams, _ := mime.ParseMediaType(h.Get("Content-Disposition"))
	filename := decodeHeader(dispositionParams["filename"])
	if filename == "" {
		filename = decodeHeader(params["name"])
	}
	isAttachment := disposition == "attachment" || (filename != "" && !strings.HasPrefix(mediaType, "text/"))
	switch {
	case !isAttachment && mediaType == "text/plain" && w.text == "":
		w.text = toUTF8(data, params["charset"])
	case !isAttachment && mediaType == "text/html" && w.html == "":
		w.html = toUTF8(data, params["charset"])
	case mediaType == "message/rfc822" && !isAttachment:
		// A forwarded message: read it as part of this one.
		if inner, err := mail.ReadMessage(bytes.NewReader(data)); err == nil {
			w.walk(textproto(inner.Header), inner.Body, depth+1)
		}
	case isAttachment || !strings.HasPrefix(mediaType, "text/"):
		if filename == "" {
			filename = fmt.Sprintf("part-%d", len(w.attachments)+1)
		}
		w.attachments = append(w.attachments, Attachment{
			Index: len(w.attachments) + 1, Filename: filename, ContentType: mediaType, Size: len(data), data: data,
		})
	}
}

func decodeTransfer(encoding string, body io.Reader) io.Reader {
	switch strings.ToLower(strings.TrimSpace(encoding)) {
	case "base64":
		return base64.NewDecoder(base64.StdEncoding, &base64Cleaner{r: body})
	case "quoted-printable":
		return quotedprintable.NewReader(body)
	}
	return body
}

// base64Cleaner drops the line breaks and spaces base64 bodies carry.
type base64Cleaner struct{ r io.Reader }

func (c *base64Cleaner) Read(p []byte) (int, error) {
	for {
		n, err := c.r.Read(p)
		kept := 0
		for _, b := range p[:n] {
			if b != '\r' && b != '\n' && b != ' ' && b != '\t' {
				p[kept] = b
				kept++
			}
		}
		if kept > 0 || err != nil {
			return kept, err
		}
	}
}

func charsetReader(charset string, input io.Reader) (io.Reader, error) {
	encoding, err := htmlindex.Get(charset)
	if err != nil {
		return nil, err
	}
	return encoding.NewDecoder().Reader(input), nil
}

func toUTF8(data []byte, charset string) string {
	charset = strings.ToLower(strings.TrimSpace(charset))
	if charset == "" || charset == "utf-8" || charset == "us-ascii" {
		return strings.ToValidUTF8(string(data), "�")
	}
	if encoding, err := htmlindex.Get(charset); err == nil {
		if decoded, err := encoding.NewDecoder().Bytes(data); err == nil {
			return string(decoded)
		}
	}
	return strings.ToValidUTF8(string(data), "�")
}

func decodeHeader(value string) string {
	decoded, err := headerDecoder.DecodeHeader(value)
	if err != nil {
		decoded = value
	}
	return strings.TrimSpace(strings.ToValidUTF8(decoded, "�"))
}

func normalizeNewlines(text string) string {
	return strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
}

func clipText(text string) string {
	if utf8.RuneCountInString(text) <= maxTextRunes {
		return text
	}
	runes := []rune(text)
	return string(runes[:maxTextRunes]) + "\n[… cut: the full message is in the raw file]"
}

// htmlToText keeps the words of an HTML part, one block per line, and
// writes a link's address after its words.
func htmlToText(source string) string {
	tokenizer := html.NewTokenizer(strings.NewReader(source))
	var out strings.Builder
	skip := 0
	var href string
	for {
		switch tokenizer.Next() {
		case html.ErrorToken:
			return collapseBlankLines(out.String())
		case html.StartTagToken, html.SelfClosingTagToken:
			name, hasAttr := tokenizer.TagName()
			tag := string(name)
			switch tag {
			case "script", "style", "head", "title":
				skip++
			case "br", "p", "div", "tr", "li", "h1", "h2", "h3", "h4", "table":
				out.WriteString("\n")
			case "a":
				href = ""
				for hasAttr {
					var key, value []byte
					key, value, hasAttr = tokenizer.TagAttr()
					if string(key) == "href" {
						href = string(value)
					}
				}
			}
		case html.EndTagToken:
			name, _ := tokenizer.TagName()
			switch string(name) {
			case "script", "style", "head", "title":
				if skip > 0 {
					skip--
				}
			case "a":
				if strings.HasPrefix(href, "http") {
					out.WriteString(" (" + href + ")")
				}
				href = ""
			case "p", "div", "tr", "table":
				out.WriteString("\n")
			}
		case html.TextToken:
			if skip == 0 {
				out.WriteString(strings.Join(strings.Fields(html.UnescapeString(string(tokenizer.Text()))), " ") + " ")
			}
		}
	}
}

func collapseBlankLines(text string) string {
	lines := strings.Split(text, "\n")
	var kept []string
	blank := false
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			if !blank && len(kept) > 0 {
				kept = append(kept, "")
			}
			blank = true
			continue
		}
		blank = false
		kept = append(kept, line)
	}
	return strings.TrimSpace(strings.Join(kept, "\n"))
}

var urlPattern = regexp.MustCompile(`https?://[^\s<>"'()\[\]]+`)

// findLinks lists the message's web links, HTML anchors first, without
// tracking pixels' duplicates.
func findLinks(htmlSource, text string) []string {
	seen := map[string]bool{}
	var links []string
	add := func(link string) {
		link = strings.TrimRight(strings.TrimSpace(link), ".,;:!?")
		if link == "" || seen[link] || len(links) >= maxLinks || !strings.HasPrefix(link, "http") {
			return
		}
		seen[link] = true
		links = append(links, link)
	}
	if htmlSource != "" {
		tokenizer := html.NewTokenizer(strings.NewReader(htmlSource))
		for {
			kind := tokenizer.Next()
			if kind == html.ErrorToken {
				break
			}
			if kind != html.StartTagToken && kind != html.SelfClosingTagToken {
				continue
			}
			name, hasAttr := tokenizer.TagName()
			if string(name) != "a" {
				continue
			}
			for hasAttr {
				var key, value []byte
				key, value, hasAttr = tokenizer.TagAttr()
				if string(key) == "href" {
					add(html.UnescapeString(string(value)))
				}
			}
		}
	}
	for _, link := range urlPattern.FindAllString(text, -1) {
		add(link)
	}
	return links
}

var (
	codeWords   = regexp.MustCompile(`(?i)(code|otp|one[- ]time|verif|confirm|passcode|pin|token|security|login|sign[- ]?in|验证码|校验码|动态码|認証|코드)`)
	digitCode   = regexp.MustCompile(`(^|[^0-9A-Za-z])([0-9]{4,8})([^0-9A-Za-z]|$)`)
	spacedCode  = regexp.MustCompile(`(^|[^0-9])([0-9]{3}[ -][0-9]{3})([^0-9]|$)`)
	mixedCode   = regexp.MustCompile(`(^|[^0-9A-Za-z])([A-Z0-9]{6,8})([^0-9A-Za-z]|$)`)
	hasDigit    = regexp.MustCompile(`[0-9]`)
	hasLetter   = regexp.MustCompile(`[A-Z]`)
	yearPattern = regexp.MustCompile(`^(19|20)[0-9]{2}$`)
)

// findCodes picks likely one-time codes: digit runs of 4 to 8 (or "123 456"),
// and upper-case letter-and-digit runs, on lines that talk about a code, a
// sign-in or verification. Codes on such lines come first; a code found
// only elsewhere is still listed when there is no better one.
func findCodes(subject, text string) []string {
	type candidate struct {
		code  string
		score int
		order int
	}
	var found []candidate
	seen := map[string]bool{}
	lines := append([]string{subject}, strings.Split(text, "\n")...)
	order := 0
	for i, line := range lines {
		// A code sits on the line that names it, or on the line after
		// ("Your code is:" / "123456").
		score := 0
		if codeWords.MatchString(line) {
			score = 10
		} else if i > 0 && codeWords.MatchString(lines[i-1]) {
			score = 5
		}
		near := score > 0
		consider := func(code string, mixed bool) {
			normalized := strings.NewReplacer(" ", "", "-", "").Replace(code)
			if seen[normalized] {
				return
			}
			if !mixed && yearPattern.MatchString(normalized) && !near {
				return
			}
			score := score
			if i == 0 {
				score += 2
			}
			if len(normalized) == 6 {
				score++
			}
			if mixed && !near {
				return
			}
			seen[normalized] = true
			found = append(found, candidate{normalized, score, order})
			order++
		}
		if strings.Contains(line, "http") {
			// Digits inside an address are not codes.
			line = urlPattern.ReplaceAllString(line, " ")
		}
		for _, m := range spacedCode.FindAllStringSubmatch(line, -1) {
			consider(m[2], false)
		}
		for _, m := range digitCode.FindAllStringSubmatch(line, -1) {
			consider(m[2], false)
		}
		for _, m := range mixedCode.FindAllStringSubmatch(line, -1) {
			if hasDigit.MatchString(m[2]) && hasLetter.MatchString(m[2]) {
				consider(m[2], true)
			}
		}
	}
	sort.SliceStable(found, func(a, b int) bool {
		if found[a].score != found[b].score {
			return found[a].score > found[b].score
		}
		return found[a].order < found[b].order
	})
	// Only the best-placed codes: a number elsewhere in the mail is not one.
	var codes []string
	for _, c := range found {
		if c.score < found[0].score-1 {
			break
		}
		codes = append(codes, c.code)
		if len(codes) == 5 {
			break
		}
	}
	return codes
}
