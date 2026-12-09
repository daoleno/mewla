package memorysearch

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// IndexName is the index file in Brain's state directory.
const IndexName = "memory.sqlite"

// useMu serializes every open of an index in this process: one writer per file.
var useMu sync.Mutex

// Use opens the index in stateDir, catches it up with src and runs fn on it.
// Callers in one process (Brain's memory tool, the app's history search) take
// turns; a warm refresh reads only the rows appended since the last one.
func Use(ctx context.Context, stateDir string, src Source, fn func(*Index) error) error {
	useMu.Lock()
	defer useMu.Unlock()
	index, err := Open(filepath.Join(stateDir, IndexName))
	if err != nil {
		return err
	}
	defer index.Close()
	if _, err := index.Refresh(ctx, src); err != nil {
		return err
	}
	return fn(index)
}

const (
	// findLimit and maxFindLimit bound the hits one Find returns: every hit of a
	// chat up to the limit, so the person steps through them without asking again.
	findLimit    = 200
	maxFindLimit = 1000
	// What a hit's text keeps around its first match, in runes.
	segmentBefore = 40
	segmentAfter  = 140
)

// Segment is a run of a hit's text; Hit marks the runs that match the query.
// Runs rather than offsets: Go counts runes, the app counts UTF-16 units.
type Segment struct {
	Text string `json:"text"`
	Hit  bool   `json:"hit,omitempty"`
}

// FindHit is one message that matches, in the conversation it opens in.
type FindHit struct {
	ID       string    `json:"id"`
	Conv     string    `json:"conversation_id"`
	At       time.Time `json:"at"`
	Who      string    `json:"who"`
	WorkID   string    `json:"work_id,omitempty"`
	Segments []Segment `json:"segments"`
}

// FindOptions asks for the messages containing every whitespace-separated term
// of Query. Conv, when set, keeps one conversation; From is "user", "brain",
// "work" or ""/"all". Context rows (summaries, forwarded events) never match.
type FindOptions struct {
	Query string
	Conv  string
	From  string
	Limit int
}

// FindResult holds the newest Limit hits, newest first, and how many there are
// in all (up to the search's candidate bound).
type FindResult struct {
	Hits  []FindHit `json:"hits"`
	Total int       `json:"total"`
}

// Find is the person's search of their chat history: every matching message,
// not collapsed (each is a place in a chat), except a backfilled copy of what
// the person typed when the typed message itself is in the same chat.
func (ix *Index) Find(ctx context.Context, opts FindOptions) (FindResult, error) {
	terms := strings.Fields(opts.Query)
	if len(terms) == 0 {
		return FindResult{}, errors.New("search query required")
	}
	limit := opts.Limit
	if limit <= 0 {
		limit = findLimit
	}
	limit = min(limit, maxFindLimit)
	filters := []string{"m.who != ?",
		`NOT (m.backfilled AND EXISTS (SELECT 1 FROM msg r WHERE r.dedupe = m.dedupe AND r.conv = m.conv AND r.backfilled = 0))`}
	args := []any{WhoContext}
	switch from := strings.ToLower(strings.TrimSpace(opts.From)); from {
	case "", "all":
	case WhoUser, WhoBrain, WhoWork:
		filters = append(filters, "m.who = ?")
		args = append(args, from)
	default:
		return FindResult{}, fmt.Errorf("from must be user, brain, work or all, got %q", opts.From)
	}
	if conv := strings.TrimSpace(opts.Conv); conv != "" {
		filters = append(filters, "m.conv = ?")
		args = append(args, conv)
	}
	rows, err := ix.candidateRows(ctx, terms, filters, args)
	if err != nil {
		return FindResult{}, err
	}
	if ix.previous {
		rows = shownRows(rows, terms)
	}
	result := FindResult{Total: len(rows), Hits: make([]FindHit, 0, min(len(rows), limit))}
	for _, row := range rows[:min(len(rows), limit)] {
		result.Hits = append(result.Hits, FindHit{
			ID: row.id, Conv: row.conv, At: time.Unix(0, row.at).UTC(), Who: row.who, WorkID: row.workID,
			Segments: segments(row.shown, terms),
		})
	}
	return result, nil
}

// shownRows is what an index of the previous schema matched on the stored
// body, rendered as the app draws it and kept only where every term is still
// there: the same hits the migrated index gives.
func shownRows(rows []findRow, terms []string) []findRow {
	kept := rows[:0]
	for _, row := range rows {
		row.shown = strings.TrimSpace(Shown(row.who, row.shown))
		folded := strings.ToLower(strings.Join(strings.Fields(row.shown), " "))
		all := true
		for _, term := range terms {
			if !strings.Contains(folded, strings.ToLower(term)) {
				all = false
				break
			}
		}
		if all {
			kept = append(kept, row)
		}
	}
	return kept
}

type findRow struct {
	id, conv, who, workID, shown string
	at                           int64
}

// candidateRows returns the messages whose shown text (as the app draws it)
// contains every term, newest first, at most maxCandidates.
func (ix *Index) candidateRows(ctx context.Context, terms []string, filters []string, filterArgs []any) ([]findRow, error) {
	var conds []string
	var args []any
	var match []string
	// An index of the previous schema has no shown text: it matches the stored
	// body, and Find renders and checks each candidate (shownRows).
	column := "shown"
	if ix.previous {
		column = "body"
	}
	for _, term := range terms {
		if utf8.RuneCountInString(term) >= ftsMinRunes {
			match = append(match, column+` : "`+strings.ReplaceAll(term, `"`, `""`)+`"`)
		} else {
			conds = append(conds, `m.`+column+` LIKE ? ESCAPE '\'`)
			args = append(args, "%"+likeEscape(term)+"%")
		}
	}
	if len(match) > 0 {
		conds = append(conds, `m.seq IN (SELECT rowid FROM msg_fts WHERE msg_fts MATCH ?)`)
		args = append(args, strings.Join(match, " AND "))
	}
	conds = append(conds, filters...)
	args = append(args, filterArgs...)
	args = append(args, maxCandidates)
	rows, err := ix.db.QueryContext(ctx,
		`SELECT m.id, m.conv, m.at, m.who, m.work_id, m.`+column+` FROM msg m
		 WHERE `+strings.Join(conds, " AND ")+`
		 ORDER BY m.at DESC, m.seq DESC LIMIT ?`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []findRow
	for rows.Next() {
		var r findRow
		if err := rows.Scan(&r.id, &r.conv, &r.at, &r.who, &r.workID, &r.shown); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// Segments is a hit's runs for text the caller shows instead of the indexed
// body (Brain shows a message about a Work as the person wrote it), and
// whether any term matched it.
func Segments(text string, terms []string) ([]Segment, bool) {
	runs := segments(text, terms)
	for _, run := range runs {
		if run.Hit {
			return runs, true
		}
	}
	return runs, false
}

// segments cuts a window of body around its first match into runs, marking
// every occurrence of every term (case-insensitive). Whitespace runs fold to
// one space; a cut end carries "…".
func segments(body string, terms []string) []Segment {
	runes := []rune(strings.Join(strings.Fields(body), " "))
	lower := []rune(strings.ToLower(string(runes)))
	if len(lower) != len(runes) {
		// A rune whose lower case has another length: mark nothing rather than
		// mark the wrong text.
		lower = nil
	}
	marked := make([]bool, len(runes))
	first := -1
	for _, term := range terms {
		needle := []rune(strings.ToLower(term))
		if lower == nil || len(needle) == 0 {
			continue
		}
		for at := 0; at+len(needle) <= len(lower); {
			i := indexRunes(lower[at:], needle)
			if i < 0 {
				break
			}
			for j := at + i; j < at+i+len(needle); j++ {
				marked[j] = true
			}
			if first < 0 || at+i < first {
				first = at + i
			}
			at += i + len(needle)
		}
	}
	start, end := 0, min(len(runes), segmentBefore+segmentAfter)
	if first >= 0 {
		start = max(first-segmentBefore, 0)
		end = min(max(first+segmentAfter, start+segmentBefore+segmentAfter), len(runes))
	}
	var out []Segment
	add := func(text string, hit bool) {
		if text == "" {
			return
		}
		if n := len(out); n > 0 && out[n-1].Hit == hit {
			out[n-1].Text += text
			return
		}
		out = append(out, Segment{Text: text, Hit: hit})
	}
	if start > 0 {
		add("…", false)
	}
	for i := start; i < end; {
		j := i
		for j < end && marked[j] == marked[i] {
			j++
		}
		add(string(runes[i:j]), marked[i])
		i = j
	}
	if end < len(runes) {
		add("…", false)
	}
	return out
}

// Stale reports an index in stateDir written by another schema: the next Use
// rebuilds it from the whole chat (tens of seconds on a long one).
func Stale(stateDir string) bool {
	path := filepath.Join(stateDir, IndexName)
	if _, err := os.Stat(path); err != nil {
		return false
	}
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path)+"?mode=ro")
	if err != nil {
		return false
	}
	defer db.Close()
	var version int
	if err := db.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil {
		return false
	}
	return version != schemaVersion
}
