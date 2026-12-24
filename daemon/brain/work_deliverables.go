package brain

import (
	"bufio"
	"context"
	"encoding/json"
	"html"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/daoleno/mewla/daemon/platform"
	"gopkg.in/yaml.v3"
)

// A Work's deliverables are what it produced, pinned above its thread: the
// files its Workers and Brain named that exist on this computer (pictures,
// documents, pages, folders of pictures), the pull requests (a bare "#489"
// completed from the Worker's repository) and the web pages it handed over: a
// page a Worker's report or a scheduled run's result names, or one Brain hands
// over (handedOver). A page Brain only cites, linking words in a sentence to
// it, is a source (owner 12-24), and so is one inside a quote or code; an
// address of the computer itself (localhost) is nothing to open. One card per
// path or URL, newest first; a file updated later shows as its newest version
// (its modification time).
const (
	DeliverableImage       = "image"
	DeliverableVideo       = "video"
	DeliverablePDF         = "pdf"
	DeliverableHTML        = "html"
	DeliverableDocument    = "document"
	DeliverableFolder      = "folder"
	DeliverablePullRequest = "pull_request"
	DeliverablePage        = "page"

	workDeliverableLimit = 40
	folderPreviewImages  = 4
	prStateTTL           = 10 * time.Minute
	prStateTimeout       = 4 * time.Second
	prStateBudget        = 3 * time.Second
)

// WorkDeliverable is one thing a Work produced.
type WorkDeliverable struct {
	// Key is its identity: the absolute path or the URL.
	Key  string `json:"key"`
	Kind string `json:"kind"`
	// Path is the absolute path on this computer; WorkspacePath the same
	// relative to Brain's workspace when it lies inside it.
	Path          string `json:"path,omitempty"`
	WorkspacePath string `json:"workspace_path,omitempty"`
	URL           string `json:"url,omitempty"`
	// Name is the file or folder name, or the page's address.
	Name string `json:"name"`
	// Title is a document's first heading, a page's <title> or a pull request's title.
	Title string `json:"title,omitempty"`
	// Repo, Number and State are a pull request's; State is the forge's
	// ("open", "merged", "closed"), absent until known.
	Repo   string `json:"repo,omitempty"`
	Number int    `json:"number,omitempty"`
	State  string `json:"state,omitempty"`
	// Images are a folder's first pictures (absolute paths), Count how many
	// it holds; Index says it opens as its index.html page.
	Images []string `json:"images,omitempty"`
	Count  int      `json:"count,omitempty"`
	Index  bool     `json:"index,omitempty"`
	// At is when the thread last named it; ModifiedAt a file's modification.
	At         time.Time  `json:"at"`
	ModifiedAt *time.Time `json:"modified_at,omitempty"`
	// From is the thread item that last named it.
	From string `json:"from,omitempty"`
	// Computer is the pinned id of the other computer a file is on (its
	// Worker ran there), ComputerName that computer's name, RemotePath the
	// file's path there: never looked up or read on this one. Such a file
	// has no Path, so an app from before (it opens a Path here and reads an
	// image's Path as a picture of this computer) leaves it out, and its
	// Key still names it for an outcome's proof. The app opens it by the id
	// (a "<computer>:<path>" read, which that computer allows or refuses);
	// with no id known it says it cannot.
	Computer     string `json:"computer,omitempty"`
	ComputerName string `json:"computer_name,omitempty"`
	RemotePath   string `json:"remote_path,omitempty"`
}

// deliverableMention is one text of the thread that may name deliverables.
type deliverableMention struct {
	itemID    string
	at        time.Time
	texts     []string
	cwd       string
	fromBrain bool
	// computer and computerName name the other computer the Worker ran on
	// (WorkWorkerRecord's ComputerID and Computer); cwd is then its cwd there.
	computer     string
	computerName string
}

func (m deliverableMention) remote() bool { return m.computer != "" || m.computerName != "" }

var (
	anyURL      = regexp.MustCompile(`https?://[^\s<>()\[\]{}"'` + "`" + `，。、；：！？（）「」]+`)
	barePRRef   = regexp.MustCompile(`(?:^|[^\w/#&])(?:([A-Za-z0-9_.-]+)#|PR #|#)(\d{1,6})\b`)
	pathLike    = regexp.MustCompile(`(?:~|/)[^\s` + "`" + `'"<>()\[\]{}，。、；：！？（）「」*]+`)
	htmlTitle   = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)
	githubRepo  = regexp.MustCompile(`github[^:/]*[:/]+([\w.-]+)/([\w.-]+?)(?:\.git)?/?$`)
	pullRequest = regexp.MustCompile(`^https://github\.com/([\w.-]+)/([\w.-]+)/pull/(\d+)`)
)

var deliverableExtensions = map[string]string{
	".png": DeliverableImage, ".jpg": DeliverableImage, ".jpeg": DeliverableImage, ".gif": DeliverableImage, ".webp": DeliverableImage,
	".mp4": DeliverableVideo, ".mov": DeliverableVideo, ".webm": DeliverableVideo,
	".pdf":  DeliverablePDF,
	".html": DeliverableHTML, ".htm": DeliverableHTML,
	".md": DeliverableDocument, ".txt": DeliverableDocument, ".csv": DeliverableDocument, ".json": DeliverableDocument, ".log": DeliverableDocument,
}

// deliverableResolver turns mentions into deliverables: it reads the
// filesystem, the Workers' repositories and the forge, never under the Store
// lock.
type deliverableResolver struct {
	home      string
	workspace string
	// repoOf is the "owner/repo" of a folder's git origin on GitHub.
	repoOf func(cwd string) string
	// prState is a pull request's state and title, empty when unknown.
	prState func(urls []string) map[string]pullRequestView
}

func (r deliverableResolver) resolve(mentions []deliverableMention, repos []string) []WorkDeliverable {
	found := map[string]*WorkDeliverable{}
	put := func(d WorkDeliverable) {
		if old, ok := found[d.Key]; ok {
			if d.At.After(old.At) {
				old.At, old.From = d.At, d.From
			}
			return
		}
		copy := d
		found[d.Key] = &copy
	}
	soleRepo := ""
	if len(repos) == 1 {
		soleRepo = repos[0]
	}
	for _, m := range mentions {
		repo := soleRepo
		if m.remote() {
			// Another computer's repository is not this one's: no bare #12.
			repo = ""
		} else if m.cwd != "" && r.repoOf != nil {
			if own := r.repoOf(m.cwd); own != "" {
				repo = own
			}
		}
		for _, text := range m.texts {
			var given map[string]bool
			if m.fromBrain {
				given = handedOver(text)
			}
			for _, raw := range anyURL.FindAllString(text, -1) {
				link := strings.TrimRight(raw, ".,;:!?*_")
				if parsed, err := url.Parse(link); err != nil || parsed.Host == "" {
					continue
				}
				if match := pullRequest.FindStringSubmatch(link); match != nil {
					number, _ := strconv.Atoi(match[3])
					canonical := "https://github.com/" + match[1] + "/" + match[2] + "/pull/" + match[3]
					put(WorkDeliverable{Key: canonical, Kind: DeliverablePullRequest, URL: canonical, Name: "#" + match[3],
						Repo: match[1] + "/" + match[2], Number: number, At: m.at, From: m.itemID})
					continue
				}
				if strings.Contains(link, "/merge_requests/") || strings.Contains(link, "slack.com/archives") {
					continue
				}
				if parsed, _ := url.Parse(link); onThisComputer(parsed.Hostname()) || (m.fromBrain && !given[link]) {
					continue
				}
				put(WorkDeliverable{Key: link, Kind: DeliverablePage, URL: link, Name: strings.TrimPrefix(strings.TrimPrefix(link, "https://"), "http://"), At: m.at, From: m.itemID})
			}
			if repo != "" {
				stripped := anyURL.ReplaceAllString(text, " ")
				for _, match := range barePRRef.FindAllStringSubmatch(stripped, -1) {
					name := strings.ToLower(match[1])
					if name != "" && name != strings.ToLower(filepath.Base(repo)) {
						continue
					}
					number, _ := strconv.Atoi(match[2])
					if number == 0 {
						continue
					}
					canonical := "https://github.com/" + repo + "/pull/" + match[2]
					put(WorkDeliverable{Key: canonical, Kind: DeliverablePullRequest, URL: canonical, Name: "#" + match[2],
						Repo: repo, Number: number, At: m.at, From: m.itemID})
				}
			}
			if m.remote() {
				for _, d := range remoteFileDeliverables(text, m) {
					put(d)
				}
				continue
			}
			for _, candidate := range r.pathCandidates(text, m) {
				if d, ok := r.fileDeliverable(candidate); ok {
					d.At, d.From = m.at, m.itemID
					put(d)
				}
			}
		}
	}
	out := make([]WorkDeliverable, 0, len(found))
	for _, d := range found {
		out = append(out, *d)
	}
	newest := func(d WorkDeliverable) time.Time {
		if d.ModifiedAt != nil && d.ModifiedAt.After(d.At) {
			return *d.ModifiedAt
		}
		return d.At
	}
	sort.SliceStable(out, func(i, j int) bool {
		if !newest(out[i]).Equal(newest(out[j])) {
			return newest(out[i]).After(newest(out[j]))
		}
		return out[i].Key < out[j].Key
	})
	if len(out) > workDeliverableLimit {
		out = out[:workDeliverableLimit]
	}
	var prs []string
	for _, d := range out {
		if d.Kind == DeliverablePullRequest {
			prs = append(prs, d.URL)
		}
	}
	if len(prs) > 0 && r.prState != nil {
		views := r.prState(prs)
		for index := range out {
			view := views[out[index].URL]
			if view.State != "" {
				out[index].State = view.State
			}
			if view.Title != "" {
				out[index].Title = clipTitle(view.Title)
			}
		}
	}
	return out
}

// handedOver are the addresses Brain's words give as such: written out, linked
// from words that are the address, or linked from words that open a paragraph
// ("[Release 1.2](…) is out": its subject). One linked from words inside a
// sentence or a list is a source, and one in a quote or a code block is part of
// what is quoted.
func handedOver(text string) map[string]bool {
	given := map[string]bool{}
	fence, above := "", ""
	for _, line := range strings.Split(text, "\n") {
		opening := strings.TrimSpace(above) == ""
		above = line
		if marks := replyFence.FindStringSubmatch(strings.TrimRight(line, "\r")); marks != nil {
			switch {
			case fence == "":
				fence = marks[1]
			case strings.TrimSpace(marks[2]) == "" && marks[1][0] == fence[0] && len(marks[1]) >= len(fence):
				fence = ""
			}
			continue
		}
		if fence != "" || strings.HasPrefix(strings.TrimSpace(line), ">") {
			continue
		}
		for _, at := range anyURL.FindAllStringIndex(line, -1) {
			link := strings.TrimRight(line[at[0]:at[1]], ".,;:!?*_")
			words, before, linked := linkWords(line[:at[0]])
			if !linked || sameAddress(words, link) || (opening && strings.TrimLeft(before, " #*_") == "") {
				given[link] = true
			}
		}
	}
	return given
}

// linkWords are the words of the Markdown link whose address starts after
// line, when one does, and what stands before the link.
func linkWords(line string) (words, before string, linked bool) {
	before, linked = strings.CutSuffix(strings.TrimSuffix(line, "<"), "](")
	if !linked {
		return "", "", false
	}
	depth := 0
	for i := len(before) - 1; i >= 0; i-- {
		switch before[i] {
		case ']':
			depth++
		case '[':
			if depth == 0 {
				return before[i+1:], before[:i], true
			}
			depth--
		}
	}
	return "", before, true
}

// sameAddress says a link's words are its address, scheme and last slash aside.
func sameAddress(words, link string) bool {
	bare := func(address string) string {
		address = strings.Trim(address, "`*_ <>")
		address = strings.TrimPrefix(strings.TrimPrefix(address, "https://"), "http://")
		return strings.TrimSuffix(strings.TrimPrefix(address, "www."), "/")
	}
	return bare(words) == bare(link)
}

// onThisComputer is a host only this computer reaches.
func onThisComputer(host string) bool {
	ip := net.ParseIP(host)
	return host == "localhost" || (ip != nil && (ip.IsLoopback() || ip.IsUnspecified()))
}

// pathCandidates are the absolute paths a text names, and its relative ones
// that exist under the Worker's folder or Brain's workspace.
func (r deliverableResolver) pathCandidates(text string, m deliverableMention) []string {
	var out []string
	seen := map[string]bool{}
	addPath := func(path string) {
		path = strings.TrimRight(path, ".,;:!?*_")
		if path == "" || seen[path] {
			return
		}
		seen[path] = true
		out = append(out, path)
	}
	stripped := anyURL.ReplaceAllString(text, " ")
	for _, raw := range pathLike.FindAllString(stripped, -1) {
		if strings.HasPrefix(raw, "~/") && r.home != "" {
			raw = filepath.Join(r.home, raw[2:])
		}
		if filepath.IsAbs(raw) {
			addPath(filepath.Clean(raw))
		}
	}
	for _, word := range resultPathCandidates([]string{stripped}) {
		if filepath.IsAbs(word) || strings.HasPrefix(word, "~") {
			continue
		}
		bases := []string{}
		if m.cwd != "" {
			bases = append(bases, m.cwd)
		}
		if r.workspace != "" {
			bases = append(bases, r.workspace)
		}
		for _, path := range resolveResultPath(word, bases...) {
			if _, err := os.Stat(path); err == nil {
				addPath(path)
				break
			}
		}
	}
	return out
}

// remoteFileDeliverables are the files a Worker on another computer names:
// absolute paths there ("~/" kept, its home is not this one's) and relative
// ones joined to its cwd there, each a kind a person opens by its extension.
// Nothing is looked up, here or there: the list is drawn without reading
// another computer, and opening one reads it from that computer by its id.
func remoteFileDeliverables(text string, m deliverableMention) []WorkDeliverable {
	var out []WorkDeliverable
	seen := map[string]bool{}
	add := func(remote string) {
		remote = strings.TrimRight(remote, ".,;:!?*_")
		if remote == "" || seen[remote] || strings.HasSuffix(remote, "/") {
			return
		}
		kind, ok := deliverableExtensions[strings.ToLower(path.Ext(remote))]
		if !ok {
			return
		}
		seen[remote] = true
		owner := m.computer
		if owner == "" {
			owner = "name:" + m.computerName
		}
		out = append(out, WorkDeliverable{Key: "computer:" + owner + ":" + remote, Kind: kind, RemotePath: remote, Name: path.Base(remote),
			At: m.at, From: m.itemID, Computer: m.computer, ComputerName: m.computerName})
	}
	stripped := anyURL.ReplaceAllString(text, " ")
	for _, at := range pathLike.FindAllStringIndex(stripped, -1) {
		raw := stripped[at[0]:at[1]]
		if at[0] > 0 && stripped[at[0]-1] < 0x80 && !strings.ContainsRune(" \t\n\r:=(\"'`", rune(stripped[at[0]-1])) {
			// The tail of a relative path ("docs/RESULT.md" holds
			// "/RESULT.md"): taken whole as a relative one below.
			continue
		}
		if strings.HasPrefix(raw, "/") && !strings.HasPrefix(raw, "//") {
			add(path.Clean(raw))
		} else if strings.HasPrefix(raw, "~/") {
			add("~/" + strings.TrimPrefix(path.Clean(raw[2:]), "/"))
		}
	}
	if strings.HasPrefix(m.cwd, "/") {
		for _, word := range resultPathCandidates([]string{stripped}) {
			if strings.HasPrefix(word, "/") || strings.HasPrefix(word, "~") || strings.Contains(word, "..") {
				continue
			}
			add(path.Join(m.cwd, word))
		}
	}
	return out
}

// fileDeliverable is the deliverable a path names, if it is one: a file of a
// kind a person opens, or a folder holding pictures or an index.html (never a
// repository or a home).
func (r deliverableResolver) fileDeliverable(path string) (WorkDeliverable, bool) {
	info, err := os.Stat(path)
	if err != nil {
		return WorkDeliverable{}, false
	}
	d := WorkDeliverable{Key: path, Path: path, Name: filepath.Base(path)}
	if rel, ok := within(r.workspace, path); ok {
		d.WorkspacePath = rel
	}
	modified := info.ModTime().UTC()
	d.ModifiedAt = &modified
	if info.Mode().IsRegular() {
		kind, ok := deliverableExtensions[strings.ToLower(filepath.Ext(path))]
		if !ok {
			return WorkDeliverable{}, false
		}
		d.Kind = kind
		switch kind {
		case DeliverableDocument:
			if strings.EqualFold(filepath.Ext(path), ".md") {
				d.Title = markdownTitle(path)
			}
		case DeliverableHTML:
			d.Title = pageTitle(path)
		}
		return d, true
	}
	if !info.IsDir() || path == r.home || path == r.workspace || filepath.Dir(path) == "/" {
		return WorkDeliverable{}, false
	}
	if _, err := os.Stat(filepath.Join(path, ".git")); err == nil {
		return WorkDeliverable{}, false
	}
	entries, err := os.ReadDir(path)
	if err != nil {
		return WorkDeliverable{}, false
	}
	d.Kind = DeliverableFolder
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || strings.HasPrefix(name, ".") {
			continue
		}
		if strings.EqualFold(name, "index.html") {
			d.Index = true
			d.Title = pageTitle(filepath.Join(path, name))
		}
		if deliverableExtensions[strings.ToLower(filepath.Ext(name))] == DeliverableImage {
			d.Count++
			if len(d.Images) < folderPreviewImages {
				d.Images = append(d.Images, filepath.Join(path, name))
			}
		}
	}
	if d.Count == 0 && !d.Index {
		return WorkDeliverable{}, false
	}
	return d, true
}

func readHead(path string, limit int) string {
	file, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer file.Close()
	buffer := make([]byte, limit)
	n, _ := file.Read(buffer)
	return string(buffer[:n])
}

// markdownTitle is a Markdown file's first heading, else its first line.
func markdownTitle(path string) string {
	scanner := bufio.NewScanner(strings.NewReader(readHead(path, 4096)))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		return clipTitle(strings.TrimSpace(strings.TrimLeft(line, "#")))
	}
	return ""
}

func pageTitle(path string) string {
	if match := htmlTitle.FindStringSubmatch(readHead(path, 16384)); match != nil {
		return clipTitle(html.UnescapeString(strings.Join(strings.Fields(match[1]), " ")))
	}
	return ""
}

func clipTitle(title string) string {
	runes := []rune(title)
	if len(runes) > 140 {
		return string(runes[:139]) + "…"
	}
	return title
}

// gitHubRepoOf is the "owner/repo" of a folder's origin on GitHub (an ssh
// host alias such as github-work counts), cached per folder.
type gitHubRepos struct {
	mu    sync.Mutex
	byCwd map[string]string
}

func (g *gitHubRepos) of(cwd string) string {
	if cwd == "" || !filepath.IsAbs(cwd) {
		return ""
	}
	g.mu.Lock()
	if repo, ok := g.byCwd[cwd]; ok {
		g.mu.Unlock()
		return repo
	}
	g.mu.Unlock()
	repo := ""
	if out, err := runResultGit(cwd, "remote", "get-url", "origin"); err == nil {
		if match := githubRepo.FindStringSubmatch(strings.TrimSpace(out)); match != nil {
			repo = match[1] + "/" + match[2]
		}
	}
	g.mu.Lock()
	if g.byCwd == nil {
		g.byCwd = map[string]string{}
	}
	g.byCwd[cwd] = repo
	g.mu.Unlock()
	return repo
}

// pullRequestView is what the forge says of a pull request: its state
// ("open", "merged", "closed") and its title.
type pullRequestView struct {
	State string
	Title string
}

// prStates caches pull request states and titles read with the gh CLI: the account gh
// uses first, then each other github.com account it has signed in (a
// private repository answers only to its owner's). An unknown state is
// cached too, so a page read never waits on gh twice.
type prStates struct {
	mu    sync.Mutex
	byURL map[string]prStateEntry
	// view runs gh for one pull request; a test seam.
	view func(ctx context.Context, url, token string) (pullRequestView, error)
}

type prStateEntry struct {
	view pullRequestView
	at   time.Time
}

func (p *prStates) states(urls []string) map[string]pullRequestView {
	out := map[string]pullRequestView{}
	var missing []string
	now := time.Now()
	p.mu.Lock()
	for _, link := range urls {
		if entry, ok := p.byURL[link]; ok && now.Sub(entry.at) < prStateTTL {
			out[link] = entry.view
		} else {
			missing = append(missing, link)
		}
	}
	p.mu.Unlock()
	if len(missing) == 0 {
		return out
	}
	ctx, cancel := context.WithTimeout(context.Background(), prStateBudget)
	defer cancel()
	tokens := append([]string{""}, ghAccountTokens(ctx)...)
	var wait sync.WaitGroup
	var lock sync.Mutex
	for _, link := range missing {
		wait.Add(1)
		go func(link string) {
			defer wait.Done()
			var view pullRequestView
			for _, token := range tokens {
				if got, err := p.viewOne(ctx, link, token); err == nil && got.State != "" {
					view = got
					break
				}
				if ctx.Err() != nil {
					break
				}
			}
			lock.Lock()
			out[link] = view
			lock.Unlock()
			p.mu.Lock()
			if p.byURL == nil {
				p.byURL = map[string]prStateEntry{}
			}
			p.byURL[link] = prStateEntry{view: view, at: time.Now()}
			p.mu.Unlock()
		}(link)
	}
	wait.Wait()
	return out
}

func (p *prStates) viewOne(ctx context.Context, link, token string) (pullRequestView, error) {
	if p.view != nil {
		return p.view(ctx, link, token)
	}
	ctx, cancel := context.WithTimeout(ctx, prStateTimeout)
	defer cancel()
	cmd := platform.WithoutConsoleWindow(exec.CommandContext(ctx, "gh", "pr", "view", link, "--json", "state,title"))
	cmd.Env = append(os.Environ(), "GH_PROMPT_DISABLED=1", "GH_NO_UPDATE_NOTIFIER=1")
	if token != "" {
		cmd.Env = append(cmd.Env, "GH_TOKEN="+token)
	}
	out, err := cmd.Output()
	if err != nil {
		return pullRequestView{}, err
	}
	var view struct {
		State string `json:"state"`
		Title string `json:"title"`
	}
	if err := json.Unmarshal(out, &view); err != nil {
		return pullRequestView{}, err
	}
	return pullRequestView{State: strings.ToLower(view.State), Title: strings.TrimSpace(view.Title)}, nil
}

// ghAccountTokens are the tokens of the github.com accounts gh has signed in,
// read from its hosts file (a structured file), each by `gh auth token -u`.
func ghAccountTokens(ctx context.Context) []string {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil
	}
	dir := os.Getenv("GH_CONFIG_DIR")
	if dir == "" {
		dir = filepath.Join(home, ".config", "gh")
	}
	raw, err := os.ReadFile(filepath.Join(dir, "hosts.yml"))
	if err != nil {
		return nil
	}
	var hosts map[string]struct {
		Users map[string]any `yaml:"users"`
	}
	if yaml.Unmarshal(raw, &hosts) != nil {
		return nil
	}
	var users []string
	for user := range hosts["github.com"].Users {
		users = append(users, user)
	}
	sort.Strings(users)
	var tokens []string
	for _, user := range users {
		cmd := platform.WithoutConsoleWindow(exec.CommandContext(ctx, "gh", "auth", "token", "-h", "github.com", "-u", user))
		if out, err := cmd.Output(); err == nil && strings.TrimSpace(string(out)) != "" {
			tokens = append(tokens, strings.TrimSpace(string(out)))
		}
	}
	return tokens
}
