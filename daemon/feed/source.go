package feed

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"
)

// sourceTries is how many addresses of a first source are opened.
const sourceTries = 3

// toldRunes is how much of a retelling helps to find the place in its source.
const toldRunes = 1500

// sourced takes the finds that a page tells at second hand to the page they come
// from: the one it links, else one looked for on the web by what was found
// there, which says nothing of the person. That page is opened and held against
// the find like any other. A find whose first source cannot be read stays as it
// is; one whose first source the feed showed before goes.
func (m *Maker) sourced(ctx context.Context, u *unfinished, finds []Find, kept state, today time.Time) ([]Find, []Drop, error) {
	var tries []Find
	try := func(i int, address string) {
		if to := siteOf(address); to != "" && to != siteOf(finds[i].URL) {
			first := finds[i]
			first.URL, first.Via, first.First, first.of, first.page = strings.TrimSpace(address), finds[i].URL, "", i, Page{}
			first.told = passages(finds[i].page.Text, finds[i].Headline+" "+finds[i].Facts, toldRunes)
			tries = append(tries, first)
		}
	}
	for i, find := range finds {
		if find.Retold && find.First != "" {
			try(i, find.First)
		}
	}
	shown := map[int]bool{}
	// gone says of a first source why it is not the card's page.
	var gone []Drop
	not := func(drop Drop) {
		if drop.Why != shownBefore {
			drop.Why = "as a first source: " + drop.Why
			gone = append(gone, drop)
		}
	}
	at := map[int]Find{}
	open := func() {
		if len(tries) == 0 {
			return
		}
		u.done(func() { u.Cost.Pages += len(tries) })
		held, dropped := m.open(ctx, slices.Clone(tries), kept)
		for _, first := range held {
			if _, ok := at[first.of]; !ok {
				at[first.of] = first
			}
		}
		for _, drop := range dropped {
			for _, first := range tries {
				if first.URL == drop.URL && drop.Why == shownBefore {
					shown[first.of] = true
				}
			}
			not(drop)
		}
		tries = nil
	}
	open()
	var b strings.Builder
	fmt.Fprintf(&b, "Today is %s.\n", today.Format("Monday, 2 January 2006"))
	looking := false
	for i, find := range finds {
		if _, ok := at[i]; find.Retold && !ok && !shown[i] {
			looking = true
			fmt.Fprintf(&b, "\n# Find %d\n%s\n%s\nTold at second hand by %s (%s)\n", i+1, find.Headline, find.Facts, find.URL, find.Published)
		}
	}
	var failed error
	if looking {
		answer, err := ask[struct {
			Finds []struct {
				Find int      `json:"find"`
				URLs []string `json:"urls"`
			} `json:"finds"`
		}](ctx, u, "sourcing", m.Find, sourceSystem, b.String(), sourceSchema)
		if err != nil {
			failed = fmt.Errorf("looking for first sources: %w", err)
		}
		for _, found := range answer.Finds {
			i := found.Find - 1
			if i < 0 || i >= len(finds) || !finds[i].Retold {
				continue
			}
			if _, ok := at[i]; ok {
				continue
			}
			for _, address := range found.URLs[:min(len(found.URLs), sourceTries)] {
				try(i, address)
			}
		}
		open()
	}
	var firsts []Find
	for i := range finds {
		if first, ok := at[i]; ok && !shown[i] {
			firsts = append(firsts, first)
		}
	}
	held, dropped, err := m.check(ctx, u, firsts, kept, today)
	if err != nil {
		return finds, nil, fmt.Errorf("checking first sources: %w", err)
	}
	for _, first := range held {
		if !first.Retold {
			finds[first.of] = first
		} else {
			not(Drop{Headline: first.Headline, URL: first.URL, Why: "it retells too"})
		}
	}
	for _, drop := range dropped {
		for _, first := range firsts {
			if first.URL == drop.URL && drop.Why == shownBefore {
				shown[first.of] = true
			}
		}
		not(drop)
	}
	var out []Find
	for i, find := range finds {
		if shown[i] {
			gone = append(gone, Drop{Headline: find.Headline, URL: find.URL, Why: shownBefore})
			continue
		}
		find.First = ""
		out = append(out, find)
	}
	return out, gone, failed
}
