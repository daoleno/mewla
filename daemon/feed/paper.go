package feed

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"
)

var (
	doiShape        = regexp.MustCompile(`10\.\d{4,9}/[A-Za-z0-9._;()/:-]+`)
	preprintVersion = regexp.MustCompile(`v\d+$`)
	// An article of nature.com has its DOI's second half for a name.
	natureShape = regexp.MustCompile(`^/articles/([A-Za-z0-9-]+)/?$`)
)

// doiOf is the DOI an address of a paper carries, "" for any other address.
func doiOf(address string) string {
	u, err := url.Parse(address)
	if err != nil {
		return ""
	}
	if m := natureShape.FindStringSubmatch(u.Path); m != nil && siteOf(address) == "nature.com" {
		return "10.1038/" + m[1]
	}
	doi := strings.TrimRight(doiShape.FindString(u.Path), "/.")
	for _, view := range []string{".full.pdf", ".full", ".pdf", ".abstract", "/full", "/pdf", "/abstract"} {
		doi = strings.TrimSuffix(doi, view)
	}
	if site := siteOf(address); site == "biorxiv.org" || site == "medrxiv.org" {
		doi = preprintVersion.ReplaceAllString(doi, "")
	}
	return doi
}

// readPaper reads what a journal deposited of its paper: most journals show
// their own page to a browser only, and the register of DOIs has its title, its
// day and its abstract for everybody. at is the journal's page of it.
func readPaper(ctx context.Context, doi string) (Page, error) {
	u := &url.URL{Scheme: "https", Host: "api.crossref.org", Path: "/works/" + doi}
	raw, _, err := get(ctx, u, "application/json", pageBytes)
	if err != nil {
		return Page{}, err
	}
	return paperPage(raw)
}

func paperPage(raw []byte) (Page, error) {
	var answer struct {
		Message struct {
			Title     []string `json:"title"`
			Journal   []string `json:"container-title"`
			Publisher string   `json:"publisher"`
			Abstract  string   `json:"abstract"`
			Published struct {
				Parts [][]int `json:"date-parts"`
			} `json:"published"`
			Resource struct {
				Primary struct {
					URL string `json:"URL"`
				} `json:"primary"`
			} `json:"resource"`
		} `json:"message"`
	}
	if err := json.NewDecoder(bytes.NewReader(raw)).Decode(&answer); err != nil {
		return Page{}, errors.New("the register's answer cannot be read")
	}
	paper := answer.Message
	if len(paper.Title) == 0 || paper.Abstract == "" {
		return Page{}, errors.New("the register has no abstract of it")
	}
	page := Page{At: paper.Resource.Primary.URL}
	if parts := paper.Published.Parts; len(parts) > 0 && len(parts[0]) == 3 {
		page.Published = time.Date(parts[0][0], time.Month(parts[0][1]), parts[0][2], 0, 0, 0, 0, time.UTC).Format(time.DateOnly)
	}
	page.Text = fmt.Sprintf("%s\nA paper in %s\nPublished %s\n%s", tidy(strings.Join(paper.Title, " ")), firstOf(tidy(strings.Join(paper.Journal, ", ")), paper.Publisher), page.Published, pageText([]byte(paper.Abstract), nil))
	page.Links = page.Text
	return page, nil
}
