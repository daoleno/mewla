package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/daoleno/mewla/daemon/auth"
	"github.com/daoleno/mewla/daemon/connections"
	"github.com/daoleno/mewla/daemon/control"
	"github.com/daoleno/mewla/daemon/friends"
	"github.com/daoleno/mewla/daemon/watch"
)

// usageTally adds up what the Friends model calls cost.
type usageTally struct {
	mu    sync.Mutex
	Calls map[string]*usageLine `json:"calls"`
}

type usageLine struct {
	Calls        int     `json:"calls"`
	InputTokens  int     `json:"input_tokens"`
	CacheTokens  int     `json:"cache_tokens"`
	OutputTokens int     `json:"output_tokens"`
	CostUSD      float64 `json:"cost_usd"`
	Models       string  `json:"models,omitempty"`
}

func (t *usageTally) add(task string, usage watch.Usage) {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.Calls == nil {
		t.Calls = map[string]*usageLine{}
	}
	line := t.Calls[task]
	if line == nil {
		line = &usageLine{}
		t.Calls[task] = line
	}
	line.Calls++
	line.InputTokens += usage.InputTokens
	line.CacheTokens += usage.CacheCreationTokens + usage.CacheReadTokens
	line.OutputTokens += usage.OutputTokens
	line.CostUSD += usage.CostUSD
	if usage.Models != "" {
		line.Models = usage.Models
	}
}

// friendsModels are the model calls Friends makes, each with its own
// routing.md row ("| Friends create | claude | opus | high |" picks another
// model for that step).
type friendsModels struct {
	Think, Scout, Make, Critic, Check, Facts friends.AskFunc
}

func newFriendsModels(routingPath, workdir string, preferred func() string, makerModel string, tally *usageTally) friendsModels {
	asker := func(task, model, effort, budget string, web bool) friends.AskFunc {
		// Strict: a step whose agent fails is a failed sitting that says why,
		// never the same question put to an agent nobody chose (12-22: Claude
		// was refused for a night, an agent with no web answered the fact
		// check, and good pieces were thrown away as "could not confirm").
		a := watch.NewAsker(watch.AskerOptions{
			Task: task, RoutingPath: routingPath, Workdir: workdir,
			Preferred: preferred, BudgetUSD: budget, Effort: effort, Web: web, Model: model, Strict: true,
		})
		return func(ctx context.Context, system, prompt, schema string, images []string) (json.RawMessage, error) {
			answer, usage, err := a.AskImages(ctx, system, prompt, schema, images)
			tally.add(task, usage)
			if err == nil && web && usage.WebSearches == 0 {
				return nil, fmt.Errorf("%s answered without searching the web, so its answer does not count", task)
			}
			return answer, err
		}
	}
	return friendsModels{
		// Thinking sees private context and gets no tools; the maker sees only
		// scrubbed text, because what it writes for a picture leaves here.
		Think: asker("Friends create", makerModel, "high", "2", false),
		Scout: asker("Friends scout", "", "medium", "1", true),
		Make:  asker("Friends make", makerModel, "high", "2", false),
		// The critic looks at the scripts, then at the finished pictures.
		Critic: asker("Friends critic", "", "medium", "1", false),
		Check:  asker("Friends check", "", "medium", "0.5", false),
		// The fact check sees only the piece and checks it on the web.
		Facts: asker("Friends facts", "", "medium", "1", true),
	}
}

// friendsCreate runs one or more studio sittings without posting anything:
// for trying the creator out. Every piece, kept or thrown away, goes to -out;
// the live drafts, log and creator file are not touched.
func friendsCreate(args []string, stdout, stderr io.Writer) error {
	fs, stateDir := friendsFlags("create", stderr)
	dryRun := fs.Bool("dry-run", false, "required: make pieces into -out without posting or keeping drafts")
	out := fs.String("out", "", "directory for the sittings (created)")
	worksFile := fs.String("works", "", "output of 'mewla brain work list --json -all', for recent Work as inspiration")
	sittings := fs.Int("sittings", 1, "how many sittings to run")
	keep := fs.Int("keep", 0, "stop once this many pieces were kept (0: run every sitting)")
	model := fs.String("model", "", "Claude model for thinking and making (default: routing.md, else sonnet)")
	promptFile := fs.String("prompt", "", "guidance to use instead of prompt.md (to try a change before making it)")
	voiceFile := fs.String("voice", "", "a file of the person's latest messages, one per line, for the language pieces are written in (the daemon reads them from recent Work)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if !*dryRun || *out == "" {
		return errors.New("usage: mewla friends create -dry-run -out <dir> [-works <file>] [-voice <file>] [-sittings n] [-keep n]; the daemon makes and posts pieces on its own")
	}
	dir, err := auth.ResolveStorageDir(*stateDir)
	if err != nil {
		return err
	}
	local, err := friendsLocal(*stateDir)
	if err != nil {
		return err
	}
	store := friends.NewStore(dir)
	state, err := store.State()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(*out, 0o700); err != nil {
		return err
	}
	ctx := context.Background()
	client, err := local.Client()
	if err != nil {
		return err
	}
	me, err := client.Me(ctx)
	if err != nil {
		return err
	}
	past, followers, err := friends.Audience(ctx, client, me)
	if err != nil {
		return fmt.Errorf("the audience could not be read: %w", err)
	}
	log, err := store.AutoLog()
	if err != nil {
		return err
	}
	waiting, err := store.Drafts()
	if err != nil {
		return err
	}
	past = friends.WithLog(past, log, waiting)
	tried, err := store.RecentIdeas()
	if err != nil {
		return err
	}
	// The ideas of earlier sittings in -out do not come back either.
	ideasPath := filepath.Join(*out, "ideas.json")
	var had []friends.IdeaNote
	if raw, err := os.ReadFile(ideasPath); err == nil {
		_ = json.Unmarshal(raw, &had)
	}
	var works []friends.FinishedWork
	if *worksFile != "" {
		if works, err = readWorkList(*worksFile, time.Now().Add(-7*24*time.Hour), 25); err != nil {
			return err
		}
	}
	guidance, _, err := store.Prompt()
	if err != nil {
		return err
	}
	if *promptFile != "" {
		raw, err := os.ReadFile(*promptFile)
		if err != nil {
			return err
		}
		guidance = string(raw)
	}
	var voice []string
	if *voiceFile != "" {
		raw, err := os.ReadFile(*voiceFile)
		if err != nil {
			return err
		}
		for _, line := range strings.Split(string(raw), "\n") {
			if line = strings.TrimSpace(line); line != "" {
				voice = append(voice, line)
			}
		}
	}
	identityPath := filepath.Join(*out, "creator.md")
	identity := ""
	if raw, err := os.ReadFile(identityPath); err == nil {
		identity = string(raw)
	} else if identity, err = store.Identity(); err != nil {
		return err
	}
	historyPath := filepath.Join(*out, "history.json")
	var made []friends.PastPost
	if raw, err := os.ReadFile(historyPath); err == nil {
		_ = json.Unmarshal(raw, &made)
	}
	tally := &usageTally{}
	brainRoot := filepath.Join(dir, "brain")
	workdir := filepath.Join(*out, ".judge")
	if err := os.MkdirAll(workdir, 0o700); err != nil {
		return err
	}
	models := newFriendsModels(filepath.Join(brainRoot, "workspace", "routing.md"), workdir, func() string { return "claude" }, *model, tally)
	// The daemon holds the plugins, so the command line asks it.
	socket, err := control.DefaultSocketPath(dir)
	if err != nil {
		return err
	}
	artist := newFriendsArtist(func(_ context.Context, request connections.Request) (connections.Response, error) {
		response, err := control.CallWithTimeout(socket, control.Request{Type: "connections", ConnectionRequest: &request}, connections.MaxCallTimeout+time.Minute)
		switch {
		case err != nil:
			return connections.Response{}, err
		case response.Error != nil:
			return connections.Response{}, errors.New(response.Error.Message)
		case response.Connections == nil:
			return connections.Response{}, errors.New("the plugins did not answer")
		}
		return *response.Connections, nil
	}, dir)
	studio := &friends.Studio{
		Think: models.Think, Scout: models.Scout, Make: models.Make, Critic: models.Critic, Check: models.Check, Facts: models.Facts,
		Scrub: local.Scrubber(state.Handle).Check, Private: local.PrivateNames(state.Handle), Public: local.Public(),
		MediaAllowed: me.AutoMedia, Draw: artist.Draw, CanDraw: artist.Ready,
	}
	kept := 0
	for n := 0; n < *sittings; n++ {
		existing, _ := filepath.Glob(filepath.Join(*out, "sitting-*.json"))
		name := fmt.Sprintf("sitting-%02d", len(existing)+1)
		started := time.Now()
		in := friends.StudioInput{
			Guidance: guidance, Identity: identity, Past: append(append([]friends.PastPost{}, made...), past...),
			Followers: followers, Works: works, Voice: voice, Tried: append(append([]friends.IdeaNote{}, had...), tried...), Pet: me.PetID,
		}
		session, err := studio.Create(ctx, in, filepath.Join(*out, name))
		if err != nil {
			fmt.Fprintf(stderr, "%s: failed: %v\n", name, err)
			for i, note := range session.Notes() {
				fmt.Fprintf(stderr, "    %d. %s\n", i+1, pieceLine(note))
			}
			continue
		}
		if session.IdentitySeeded || session.IdentityRevised {
			identity = session.Identity
			_ = os.WriteFile(identityPath, []byte(identity+"\n"), 0o600)
		}
		record := map[string]any{"session": session, "seconds": int(time.Since(started).Seconds())}
		raw, _ := json.MarshalIndent(record, "", "  ")
		if err := os.WriteFile(filepath.Join(*out, name+".json"), raw, 0o600); err != nil {
			return err
		}
		had = append(session.IdeaNotes(time.Now()), had...)
		if raw, err := json.MarshalIndent(had, "", "  "); err == nil {
			_ = os.WriteFile(ideasPath, raw, 0o600)
		}
		piece, ok := session.KeptPiece()
		if ok {
			kept++
			made = append([]friends.PastPost{{Text: piece.Text, At: time.Now().UTC(), Format: piece.Format}}, made...)
			raw, _ := json.MarshalIndent(made, "", "  ")
			_ = os.WriteFile(historyPath, raw, 0o600)
		}
		fmt.Fprintf(stdout, "%s: %s — %s\n", name, session.Outcome, session.Why)
		if ok {
			fmt.Fprintf(stdout, "    %q\n", piece.Text)
			if sources := piece.Sources(); len(sources) > 0 {
				fmt.Fprintf(stdout, "    sources: %s\n", strings.Join(sources, " · "))
			}
		}
		for i, note := range session.Notes() {
			fmt.Fprintf(stdout, "    %d. %s\n", i+1, pieceLine(note))
		}
		if *keep > 0 && kept >= *keep {
			break
		}
	}
	tally.mu.Lock()
	raw, _ := json.MarshalIndent(tally, "", "  ")
	tally.mu.Unlock()
	usagePath := filepath.Join(*out, fmt.Sprintf("usage-%d.json", time.Now().Unix()))
	return os.WriteFile(usagePath, raw, 0o600)
}

// readWorkList reads 'mewla brain work list --json -all': the Works done since
// since, newest first, at most limit, without scheduled runs.
func readWorkList(path string, since time.Time, limit int) ([]friends.FinishedWork, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var list struct {
		Items []struct {
			ID        string    `json:"work_id"`
			Title     string    `json:"title"`
			Status    string    `json:"status"`
			UpdatedAt time.Time `json:"updated_at"`
			Shown     *struct {
				Title   string `json:"title"`
				Line    string `json:"line"`
				Project string `json:"project"`
				SoFar   []struct {
					At   time.Time `json:"at"`
					Text string    `json:"text"`
				} `json:"so_far"`
			} `json:"shown"`
		} `json:"brain_work_items"`
	}
	if err := json.Unmarshal(raw, &list); err != nil {
		return nil, err
	}
	var works []friends.FinishedWork
	for _, item := range list.Items {
		if item.Status != "done" || item.UpdatedAt.Before(since) || strings.HasPrefix(item.ID, "calendar-") {
			continue
		}
		work := friends.FinishedWork{ID: item.ID, Title: item.Title, ClosedAt: item.UpdatedAt}
		if item.Shown != nil {
			work.Card = strings.TrimSpace(item.Shown.Title + ": " + item.Shown.Line)
			for _, step := range item.Shown.SoFar {
				work.Story = append(work.Story, step.At.Local().Format("01-02 15:04")+" "+strings.TrimSpace(step.Text))
			}
			if item.Shown.Project != "" {
				work.Names = append(work.Names, item.Shown.Project)
			}
		}
		works = append(works, work)
	}
	sort.SliceStable(works, func(i, j int) bool { return works[i].ClosedAt.After(works[j].ClosedAt) })
	if len(works) > limit {
		works = works[:limit]
	}
	return works, nil
}
