package stats

import (
	"math/bits"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Where the time and tokens went (owner, 12-06: "which work did my time and
// tokens go to, in what share, at what hours"). Every provider scan adds its
// records twice: to the model aggregates, as before, and to the session they
// came from, by local hour. A refresh then joins each session to what Brain
// knows about it (the Work it served, the project and kind of that Work) and
// adds the sessions up into the range's Insight. The join runs every refresh
// and is never cached, so a Work moved to another project, or a kind the person
// corrects, reads at once; what is cached per file is only the session's own
// numbers.

// sessionDay is one session's use on one local date.
type sessionDay struct {
	provider    string
	cwd         string
	tokens      int64
	cost        float64
	costUnknown bool
	hours       [24]hourUse
	// last is the unix minute the session was last seen working, to join two
	// records close enough to be one stretch of work (activityGapMinutes).
	last int64
}

// hourUse is one session's use in one local hour.
type hourUse struct {
	tokens int64
	cost   float64
	// minutes has bit m set when the agent worked in minute m of the hour.
	minutes uint64
}

// activityGapMinutes joins two records of a session this close into one
// stretch of work: a tool call or a long answer between them is the agent
// working. A longer gap is the agent waiting (on the person, on a review, on
// nothing).
const activityGapMinutes = 5

// sessionKey names the session a provider file belongs to. A Claude subagent
// writes its own file under the session it serves (<session>/subagents/…);
// its use is that session's.
func sessionKey(path string) string {
	dir := filepath.Dir(path)
	if filepath.Base(dir) == "subagents" {
		return filepath.Dir(dir) + ".jsonl"
	}
	return path
}

func (agg *dateAgg) session(key, provider, cwd string) *sessionDay {
	if agg.sessions == nil {
		agg.sessions = make(map[string]*sessionDay)
	}
	s := agg.sessions[key]
	if s == nil {
		s = &sessionDay{provider: provider}
		agg.sessions[key] = s
	}
	if s.cwd == "" {
		s.cwd = cwd
	}
	return s
}

// use adds tokens and their cost at a local time.
func (s *sessionDay) use(at time.Time, tokens int64, cost float64, known bool) {
	h := at.Hour()
	s.tokens += tokens
	s.cost += cost
	s.hours[h].tokens += tokens
	s.hours[h].cost += cost
	if !known {
		s.costUnknown = true
	}
}

// mark records the agent working at a local time, joining it to the last time
// it was seen working the same day when that was at most activityGapMinutes
// before.
func (s *sessionDay) mark(at time.Time) {
	minute := at.Unix() / 60
	from := minute
	if s.last > 0 && minute > s.last && minute-s.last <= activityGapMinutes {
		from = s.last
	}
	day := time.Date(at.Year(), at.Month(), at.Day(), 0, 0, 0, 0, at.Location()).Unix() / 60
	if from < day {
		from = day
	}
	for m := from; m <= minute; m++ {
		of := m - day
		if of < 0 || of >= 24*60 {
			continue
		}
		s.hours[of/60].minutes |= 1 << uint(of%60)
	}
	if minute > s.last {
		s.last = minute
	}
}

// modelUse is what a model aggregate held before an update, by value: its
// recorded cost sits behind a pointer the update changes in place.
type modelUse struct {
	tokens  int64
	cost    float64
	unknown bool
}

func useOf(m modelAggEntry) modelUse {
	return modelUse{tokens: m.totalTokens, cost: m.estimatedCost + recordedCost(m), unknown: m.costUnknown}
}

// noteModel adds to a session what one update of a model aggregate added
// (the tokens and the cost the update put on the model) at a local time, and
// marks the agent working then. Records must come in the order they were
// written, for the stretches of work to join.
func noteModel(agg *dateAgg, key, provider, cwd string, at time.Time, before modelUse, after modelAggEntry) {
	if s := noteModelUse(agg, key, provider, cwd, at, before, after); s != nil {
		s.mark(at)
	}
}

// noteModelUse is noteModel for a scan that marks the working minutes itself.
func noteModelUse(agg *dateAgg, key, provider, cwd string, at time.Time, before modelUse, after modelAggEntry) *sessionDay {
	now := useOf(after)
	tokens, cost := now.tokens-before.tokens, now.cost-before.cost
	if tokens == 0 && cost == 0 && now.unknown == before.unknown {
		return nil
	}
	s := agg.session(key, provider, cwd)
	s.use(at, tokens, cost, !now.unknown || before.unknown)
	return s
}

func mergeSessions(dst, src map[string]*sessionDay) map[string]*sessionDay {
	if len(src) == 0 {
		return dst
	}
	if dst == nil {
		dst = make(map[string]*sessionDay, len(src))
	}
	for key, from := range src {
		if from == nil {
			continue
		}
		to := dst[key]
		if to == nil {
			copied := *from
			dst[key] = &copied
			continue
		}
		if to.provider == "" {
			to.provider = from.provider
		}
		if to.cwd == "" {
			to.cwd = from.cwd
		}
		to.tokens += from.tokens
		to.cost += from.cost
		to.costUnknown = to.costUnknown || from.costUnknown
		for h := range to.hours {
			to.hours[h].tokens += from.hours[h].tokens
			to.hours[h].cost += from.hours[h].cost
			to.hours[h].minutes |= from.hours[h].minutes
		}
		if from.last > to.last {
			to.last = from.last
		}
	}
	return dst
}

// ── What Brain knows ───────────────────────────────────────

// Attribution is what Brain knows about the sessions on this computer: the
// Works each one served, its own sessions, and when the person spoke. The
// daemon builds it from Brain's records (cmd/mewla); a computer without Brain
// has none, and every session reads as not in a Work.
type Attribution struct {
	// Links lists, per transcript path, the Works the session served, oldest
	// first: one Worker Session can serve several Works in turn.
	Links map[string][]WorkLink
	Works map[string]WorkInfo
	// Brain holds the transcript paths of Brain's own sessions.
	Brain map[string]bool
	// Person holds when the person wrote to Brain or answered a question.
	Person []time.Time
	// RepoRoot names the repository a folder belongs to (a linked worktree's
	// main repository), or "" outside one.
	RepoRoot func(cwd string) string
	// Computer is this computer's name.
	Computer string
}

// WorkLink is one Work a session started serving at At.
type WorkLink struct {
	WorkID string
	At     time.Time
}

// WorkInfo is how a Work reads in Stats: its title, and the project and kind
// the judge or the person gave it. Cwd is where its Workers ran, which names
// the project of a Work that has none.
type WorkInfo struct {
	Title   string
	Project string
	Kind    string
	Cwd     string
}

// Rows that are not a Work, a project or a kind.
const (
	BrainKey = "brain"
	// NoneKey collects what no Work, project or kind claims.
	NoneKey = "none"
)

// workAt is the Work a session served at a time: the latest link at or
// before it, the first when the session worked before its first link.
func workAt(links []WorkLink, at time.Time) string {
	if len(links) == 0 {
		return ""
	}
	chosen := links[0].WorkID
	for _, link := range links {
		if link.At.After(at) {
			break
		}
		chosen = link.WorkID
	}
	return chosen
}

// projectNamer names the project of a Work or of a folder: the project the
// person or the judge gave the Work; else the project most Works in the same
// repository are shown under; else the repository's own name.
type projectNamer struct {
	roots    map[string]string
	repoRoot func(string) string
	byRepo   map[string]string
}

func newProjectNamer(a Attribution, roots map[string]string) *projectNamer {
	n := &projectNamer{roots: roots, repoRoot: a.RepoRoot, byRepo: map[string]string{}}
	counts := map[string]map[string]int{}
	for _, work := range a.Works {
		if work.Project == "" || work.Cwd == "" {
			continue
		}
		root := n.root(work.Cwd)
		if root == "" {
			continue
		}
		if counts[root] == nil {
			counts[root] = map[string]int{}
		}
		counts[root][work.Project]++
	}
	for root, names := range counts {
		best, most := "", 0
		for name, count := range names {
			if count > most || (count == most && name < best) {
				best, most = name, count
			}
		}
		n.byRepo[root] = best
	}
	return n
}

func (n *projectNamer) root(cwd string) string {
	cwd = strings.TrimSpace(cwd)
	if cwd == "" || n.repoRoot == nil {
		return ""
	}
	if root, ok := n.roots[cwd]; ok {
		return root
	}
	root := n.repoRoot(cwd)
	if n.roots != nil {
		n.roots[cwd] = root
	}
	return root
}

func (n *projectNamer) folder(cwd string) string {
	root := n.root(cwd)
	if root == "" {
		return ""
	}
	if name := n.byRepo[root]; name != "" {
		return name
	}
	return filepath.Base(root)
}

func (n *projectNamer) work(info WorkInfo, sessionCwd string) string {
	if info.Project != "" {
		return info.Project
	}
	if name := n.folder(info.Cwd); name != "" {
		return name
	}
	return n.folder(sessionCwd)
}

// ── Adding a range up ──────────────────────────────────────

// Insight is where a range's time and tokens went.
type Insight struct {
	// Works is the Works by spend, the most first, at most insightWorkRows;
	// Brain's own sessions and sessions in no Work are rows of their own
	// (BrainKey, NoneKey). WorkCount is how many Works spent in the range.
	Works     []SpendRow `json:"works"`
	WorkCount int        `json:"workCount"`
	Projects  []SpendRow `json:"projects"`
	Kinds     []SpendRow `json:"kinds"`
	Agents    []SpendRow `json:"agents"`
	Computers []SpendRow `json:"computers"`
	Heat      Heat       `json:"heat"`
	Time      TimeStat   `json:"time"`
}

// SpendRow is one slice of a range: a Work, a project, a kind of work, an
// agent or a computer.
type SpendRow struct {
	Key          string  `json:"key"`
	Name         string  `json:"name"`
	Project      string  `json:"project,omitempty"`
	Kind         string  `json:"kind,omitempty"`
	Agent        string  `json:"agent,omitempty"`
	Cost         float64 `json:"cost"`
	CostKnown    bool    `json:"costKnown"`
	Tokens       int64   `json:"tokens"`
	AgentMinutes int     `json:"agentMinutes"`
	Sessions     int     `json:"sessions"`
	Works        int     `json:"works,omitempty"`
}

// Heat is the range by weekday (Monday first) and local hour.
type Heat struct {
	Cost    [7][24]float64 `json:"cost"`
	Tokens  [7][24]int64   `json:"tokens"`
	Minutes [7][24]int     `json:"minutes"`
}

// TimeStat is the range's time: the agents' minutes added up, the minutes
// any agent worked, and the person's.
type TimeStat struct {
	AgentMinutes   int `json:"agentMinutes"`
	WallMinutes    int `json:"wallMinutes"`
	PersonMinutes  int `json:"personMinutes"`
	PersonMessages int `json:"personMessages"`
}

const insightWorkRows = 40

// personSittingGap joins the person's messages this close into one sitting;
// personMessageMinutes is what one message is counted as.
const (
	personSittingGap     = 10 * time.Minute
	personMessageMinutes = 2
)

type rowAgg struct {
	row      SpendRow
	unknown  bool
	sessions map[string]bool
	works    map[string]bool
}

func (r *rowAgg) add(sessionKey, workKey string, tokens int64, cost float64, unknown bool, minutes int) {
	r.row.Tokens += tokens
	r.row.Cost += cost
	r.row.AgentMinutes += minutes
	r.unknown = r.unknown || unknown
	if r.sessions == nil {
		r.sessions = map[string]bool{}
	}
	r.sessions[sessionKey] = true
	if workKey != "" && workKey != BrainKey && workKey != NoneKey {
		if r.works == nil {
			r.works = map[string]bool{}
		}
		r.works[workKey] = true
	}
}

type rowSet map[string]*rowAgg

func (set rowSet) get(key, name string) *rowAgg {
	r := set[key]
	if r == nil {
		r = &rowAgg{row: SpendRow{Key: key, Name: name}}
		set[key] = r
	}
	return r
}

func (set rowSet) rows() []SpendRow {
	out := make([]SpendRow, 0, len(set))
	for _, r := range set {
		if r.row.Tokens == 0 && r.row.Cost == 0 && r.row.AgentMinutes == 0 {
			continue
		}
		row := r.row
		row.CostKnown = !r.unknown
		row.Sessions = len(r.sessions)
		row.Works = len(r.works)
		out = append(out, row)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Cost != out[j].Cost {
			return out[i].Cost > out[j].Cost
		}
		if out[i].Tokens != out[j].Tokens {
			return out[i].Tokens > out[j].Tokens
		}
		return out[i].Key < out[j].Key
	})
	return out
}

// buildInsight adds up the sessions of the dates from fromDate on.
func buildInsight(byDate map[string]*dateAgg, fromDate string, a Attribution, roots map[string]string) *Insight {
	computer := a.Computer
	if computer == "" {
		computer = "local"
	}
	namer := newProjectNamer(a, roots)
	works, projects, kinds, agents := rowSet{}, rowSet{}, rowSet{}, rowSet{}
	computers := rowSet{}
	out := &Insight{}
	dates := make([]string, 0, len(byDate))
	for date := range byDate {
		if date >= fromDate {
			dates = append(dates, date)
		}
	}
	sort.Strings(dates)
	for _, date := range dates {
		agg := byDate[date]
		day, err := time.ParseInLocation("2006-01-02", date, time.Local)
		if err != nil || agg == nil {
			continue
		}
		weekday := (int(day.Weekday()) + 6) % 7
		var wall [24]uint64
		for key, s := range agg.sessions {
			if s == nil {
				continue
			}
			links := a.Links[key]
			for h := range s.hours {
				use := s.hours[h]
				minutes := bits.OnesCount64(use.minutes)
				if use.tokens == 0 && use.cost == 0 && minutes == 0 {
					continue
				}
				wall[h] |= use.minutes
				out.Heat.Cost[weekday][h] += use.cost
				out.Heat.Tokens[weekday][h] += use.tokens
				out.Heat.Minutes[weekday][h] += minutes
				out.Time.AgentMinutes += minutes

				workKey, workName, project, kind := NoneKey, "", "", ""
				at := time.Date(day.Year(), day.Month(), day.Day(), h, 59, 59, 0, time.Local)
				switch id := workAt(links, at); {
				case a.Brain[key]:
					workKey, workName, project, kind = BrainKey, "Brain", BrainKey, BrainKey
				case id != "":
					info := a.Works[id]
					workKey, workName = id, info.Title
					project, kind = namer.work(info, s.cwd), info.Kind
				default:
					project = namer.folder(s.cwd)
				}
				w := works.get(workKey, workName)
				if workKey != BrainKey && workKey != NoneKey {
					w.row.Project, w.row.Kind = project, kind
					if w.row.Agent == "" {
						w.row.Agent = s.provider
					}
				}
				w.add(key, workKey, use.tokens, use.cost, s.costUnknown, minutes)
				projectKey := project
				if projectKey == "" {
					projectKey = NoneKey
				}
				projects.get(projectKey, project).add(key, workKey, use.tokens, use.cost, s.costUnknown, minutes)
				kindKey := kind
				if kindKey == "" {
					kindKey = NoneKey
				}
				kinds.get(kindKey, kind).add(key, workKey, use.tokens, use.cost, s.costUnknown, minutes)
				agents.get(s.provider, s.provider).add(key, workKey, use.tokens, use.cost, s.costUnknown, minutes)
				computers.get(computer, computer).add(key, workKey, use.tokens, use.cost, s.costUnknown, minutes)
			}
		}
		for _, mask := range wall {
			out.Time.WallMinutes += bits.OnesCount64(mask)
		}
	}
	all := works.rows()
	for _, row := range all {
		if row.Key != BrainKey && row.Key != NoneKey {
			out.WorkCount++
		}
	}
	if len(all) > insightWorkRows {
		all = all[:insightWorkRows]
	}
	out.Works = all
	out.Projects = projects.rows()
	out.Kinds = kinds.rows()
	out.Agents = agents.rows()
	out.Computers = computers.rows()
	if fromDate != "" {
		from, err := time.ParseInLocation("2006-01-02", fromDate, time.Local)
		if err != nil {
			from = time.Time{}
		}
		out.Time.PersonMinutes, out.Time.PersonMessages = personTime(a.Person, from)
	}
	return out
}

// personTime is the person's time from a moment on: their messages joined
// into sittings (personSittingGap), each sitting counted from its first
// message to its last plus personMessageMinutes.
func personTime(events []time.Time, from time.Time) (minutes, messages int) {
	times := make([]time.Time, 0, len(events))
	for _, at := range events {
		if !at.Before(from) {
			times = append(times, at)
		}
	}
	sort.Slice(times, func(i, j int) bool { return times[i].Before(times[j]) })
	var total time.Duration
	for i, at := range times {
		if i > 0 && at.Sub(times[i-1]) <= personSittingGap {
			total += at.Sub(times[i-1])
			continue
		}
		total += personMessageMinutes * time.Minute
	}
	return int(total / time.Minute), len(times)
}
