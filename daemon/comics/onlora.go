package comics

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	neturl "net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/daoleno/mewla/daemon/applog"
	"github.com/daoleno/mewla/daemon/atomicfile"
)

// Comics are drawn through the person's own Onlora plugin (Extensions), with
// its general image tools: the cat's sheet is added to a project of theirs, a
// page is one generate_image of it, a changed line one edit_image. Every order
// carries an id this computer picked and wrote down first (ref), with what it
// asked for, so an answer that got lost is asked for again as it was: Onlora
// answers with the same job, and the picture is neither drawn nor paid for
// twice.

const (
	toolDraw    = "generate_image"
	toolLine    = "edit_image"
	toolSheet   = "add_asset"
	toolProject = "create_project"
	toolList    = "list_projects"
	toolJob     = "get_job"
	// jobWait is how many seconds Onlora holds back the answer about a job.
	jobWait = 45
	// asks is how often one question is put again when no answer came.
	asks = 6
	// maxPictureBytes bounds a drawn picture.
	maxPictureBytes = 24 << 20
	// projectTitle is where the comics of an account are kept.
	projectTitle = "Mewla comics"
)

// Tools are what the Labs switch lets Mewla itself call on the person's Onlora
// account to draw a comic; agents are allowed nothing by it. Looking at a job
// and listing projects only read, and are the person's to allow as always.
var Tools = []string{toolDraw, toolLine, toolSheet, toolProject}

// Account is a connected Onlora account and its tools.
type Account struct {
	ID string
	// Paused: turned off in Extensions.
	Paused bool
	// Tools are the tools it has, and which of them may be asked for. Changed
	// are those Onlora changed since the person allowed them.
	Tools   map[string]bool
	Changed map[string]bool
}

func (a Account) ready() bool {
	// Of Tools an account only has to have them; get_job it has to allow.
	return !a.Paused && a.Tools[toolJob] && !slices.ContainsFunc(Tools, func(tool string) bool { return !a.Tools[tool] })
}

// Missing is what keeps these accounts from drawing a comic, and what the
// person can do about it; "" when one of them can.
func Missing(accounts []Account) string {
	best, say := 0, "Connect Onlora in Extensions"
	for _, account := range accounts {
		near, what := 1, "Turn on Onlora in Extensions"
		lacks := slices.ContainsFunc(Tools, func(tool string) bool { _, has := account.Tools[tool]; return !has })
		changed := account.Changed[toolJob]
		switch {
		case account.ready():
			return ""
		case account.Paused:
		case lacks:
			near, what = 2, "This Onlora account can’t draw comics"
		case changed:
			near, what = 4, "Onlora changed a tool comics use. Review it in Extensions"
		default:
			near, what = 3, "Allow Onlora’s "+toolJob+" tool in Extensions"
		}
		if near > best {
			best, say = near, what
		}
	}
	return say
}

// Artist is the drawing service, reached through the daemon's plugins.
type Artist struct {
	// Accounts lists the connected Onlora accounts, Call runs one tool on one.
	Accounts func(ctx context.Context) ([]Account, error)
	Call     func(ctx context.Context, account, tool string, args map[string]any) (json.RawMessage, error)
	HTTP     *http.Client
	// Pause is the wait before asking again; zero means two seconds.
	Pause time.Duration
	// StatePath keeps where each account's comics go, so no project is made
	// and no sheet uploaded twice; "" remembers until the daemon stops.
	StatePath string

	mu    sync.Mutex
	homes map[string]*home
}

// home is an account's comics project and the cats' sheets it has.
type home struct {
	Project string            `json:"project,omitempty"`
	Sheets  map[string]string `json:"sheets,omitempty"`
}

// noAccount: nothing here can draw, and why.
type noAccount struct{ say string }

func (e noAccount) Error() string { return "no Onlora account may draw comics: " + e.say }

// failedJob: Onlora tried and could not, and took nothing for it. Another try
// is another order, with an id of its own.
type failedJob struct{ code, reason string }

func (e failedJob) Error() string { return "Onlora could not draw it: " + e.reason }

// refusedOrder: Onlora will not take this order however often it is sent.
type refusedOrder struct{ code, reason string }

// Onlora's codes that mean something here (its lib/errors.ts).
const (
	invalidInput    = "INVALID_INPUT"
	invalidWork     = "INVALID_WORK"
	quotaExceeded   = "QUOTA_EXCEEDED"
	conflict        = "CONFLICT"
	notFound        = "NOT_FOUND"
	assetNotFound   = "ASSET_NOT_FOUND"
	accessRequired  = "ACCESS_REQUIRED"
	upstreamRefused = "UPSTREAM_REFUSED"
)

// forGood says whether it is the order itself that is not taken: by Onlora at
// once, or by its picture engine when the job runs. Every other error is about
// the account or the service, and the same order may be taken later.
func forGood(err error) bool {
	var refused refusedOrder
	var failed failedJob
	return errors.As(err, &refused) && (refused.code == invalidInput || refused.code == invalidWork) ||
		errors.As(err, &failed) && failed.code == upstreamRefused
}

func (e refusedOrder) Error() string { return "Onlora refused it: " + e.reason }

// Pick is the account an order goes to: want, and no other, when it already
// went there, and else the first that may draw.
func (a *Artist) Pick(ctx context.Context, want string) (string, error) {
	accounts, err := a.Accounts(ctx)
	if err != nil {
		return "", err
	}
	if want != "" {
		at := slices.IndexFunc(accounts, func(account Account) bool { return account.ID == want })
		if at < 0 {
			return "", noAccount{"The Onlora account that has this comic isn’t connected."}
		}
		accounts = accounts[at : at+1]
	}
	for _, account := range accounts {
		if account.ready() {
			return account.ID, nil
		}
	}
	missing := Missing(accounts)
	if strings.HasSuffix(missing, "Extensions") {
		missing += ", then try again"
	}
	return "", noAccount{missing + "."}
}

type drawn struct {
	asset string
	data  []byte
}

type jobAnswer struct {
	Jobs   []jobState `json:"jobs"`
	Assets []struct {
		ID  string `json:"id"`
		URL string `json:"url"`
	} `json:"assets"`
}

type jobState struct {
	ID     string      `json:"id"`
	Status string      `json:"status"`
	Error  *orderError `json:"error"`
}

type orderError struct {
	Code      string `json:"code"`
	Message   string `json:"message"`
	Retryable bool   `json:"retryable"`
}

// pageOrder is what a whole page is asked for with.
func (a *Artist) pageOrder(ctx context.Context, account, pet string, script Script) (map[string]any, error) {
	project, sheet, err := a.studio(ctx, account, pet)
	if err != nil {
		return nil, err
	}
	return map[string]any{"project_id": project, "wait_s": 0, "items": []any{map[string]any{
		"prompt": comicPrompt(pet, script), "references": []any{sheet}, "size": "1024x1536", "quality": "high", "title": "Comic",
	}}}, nil
}

// lineOrder redraws the one panel of comic whose caption changes.
func (a *Artist) lineOrder(ctx context.Context, account, comic string, panel int, caption string) (map[string]any, error) {
	project, _, err := a.studio(ctx, account, "")
	if err != nil {
		return nil, err
	}
	return map[string]any{"project_id": project, "wait_s": 0, "asset_id": comic, "prompt": captionPrompt(caption),
		"region": panelRegion(panel), "quality": "high", "title": "Comic"}, nil
}

// studio is the project of account's comics and, for a pet, its uploaded sheet,
// made the first time and again when they were forgotten.
func (a *Artist) studio(ctx context.Context, account, pet string) (project, sheetID string, err error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.load()
	kept := a.homes[account]
	if kept == nil {
		kept = &home{}
		a.homes[account] = kept
	}
	defer a.keep()
	for again := false; ; again = true {
		if kept.Project == "" {
			if kept.Project, err = a.project(ctx, account); err != nil {
				return "", "", err
			}
			kept.Sheets = nil
		}
		if pet == "" || kept.Sheets[pet] != "" {
			return kept.Project, kept.Sheets[pet], nil
		}
		data, err := sheet(pet)
		if err != nil {
			return "", "", err
		}
		var added struct {
			Asset struct {
				ID string `json:"id"`
			} `json:"asset"`
		}
		// Safe to ask again: a file the account has is not added twice.
		err = a.ask(ctx, account, toolSheet, map[string]any{"project_id": kept.Project, "title": "Comic cat " + Pet(pet),
			"mime": "image/webp", "base64": base64.StdEncoding.EncodeToString(data)}, asks, &added)
		var refused refusedOrder
		if errors.As(err, &refused) && refused.code == notFound && !again {
			// The person deleted the project.
			kept.Project = ""
			continue
		}
		if err != nil {
			return "", "", err
		}
		if added.Asset.ID == "" {
			return "", "", errors.New("Onlora did not keep the cat's sheet")
		}
		if kept.Sheets == nil {
			kept.Sheets = map[string]string{}
		}
		kept.Sheets[pet] = added.Asset.ID
		return kept.Project, added.Asset.ID, nil
	}
}

// project is the account's comics project: the one it has, or a new one.
func (a *Artist) project(ctx context.Context, account string) (string, error) {
	var listed struct {
		Projects []struct {
			ID    string `json:"id"`
			Title string `json:"title"`
		} `json:"projects"`
	}
	// Listing may be turned off in Extensions; a new project is made then.
	if err := a.ask(ctx, account, toolList, map[string]any{}, 1, &listed); err == nil {
		for _, project := range listed.Projects {
			if project.Title == projectTitle && project.ID != "" {
				return project.ID, nil
			}
		}
	}
	var made struct {
		ID string `json:"id"`
	}
	// Once: a second create_project would be a second project.
	if err := a.ask(ctx, account, toolProject, map[string]any{"title": projectTitle}, 1, &made); err != nil {
		return "", err
	}
	if made.ID == "" {
		return "", errors.New("Onlora did not make a project")
	}
	return made.ID, nil
}

// forget drops what is remembered of an account, when Onlora no longer knows it.
func (a *Artist) forget(account string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.load()
	delete(a.homes, account)
	a.keep()
}

func (a *Artist) load() {
	if a.homes != nil {
		return
	}
	a.homes = map[string]*home{}
	if raw, err := os.ReadFile(a.StatePath); err == nil {
		if json.Unmarshal(raw, &a.homes) != nil || a.homes == nil {
			a.homes = map[string]*home{}
		}
	}
}

// keep writes them down. When that fails they are looked for again after
// a restart.
func (a *Artist) keep() {
	if a.StatePath == "" {
		return
	}
	raw, err := json.Marshal(a.homes)
	if err == nil {
		err = os.MkdirAll(filepath.Dir(a.StatePath), 0o700)
	}
	if err == nil {
		err = atomicfile.Write(a.StatePath, raw, 0o600)
	}
	if err != nil {
		logger.Info("where comics go could not be kept", applog.Err(err))
	}
}

// Order draws one picture under ref on account and brings it here. Any error but
// failedJob and refusedOrder means the outcome is not known: the same ref and
// args may and should be asked for again.
func (a *Artist) Order(ctx context.Context, account, tool, ref string, args map[string]any) (drawn, error) {
	order := map[string]any{"ref": ref}
	for name, value := range args {
		order[name] = value
	}
	var first jobAnswer
	if err := a.ask(ctx, account, tool, order, asks, &first); err != nil {
		return drawn{}, err
	}
	if len(first.Jobs) == 0 || first.Jobs[0].ID == "" {
		return drawn{}, errors.New("Onlora gave no job")
	}
	id := first.Jobs[0].ID
	for {
		asked := time.Now()
		// A finished job has no link in the order's answer: get_job gives it.
		var seen jobAnswer
		if err := a.ask(ctx, account, toolJob, map[string]any{"job_ids": []string{id}, "wait_s": jobWait}, asks, &seen); err != nil {
			// The order was taken: whatever this is, it is no refusal of it.
			return drawn{}, fmt.Errorf("Onlora took the order, then: %v", err)
		}
		if len(seen.Jobs) == 0 {
			return drawn{}, errors.New("Onlora does not say how the job stands")
		}
		job := seen.Jobs[0]
		switch job.Status {
		case "failed", "canceled", "cancelled":
			failed := failedJob{reason: job.Status}
			if job.Error != nil {
				failed = failedJob{job.Error.Code, job.Error.Message}
			}
			return drawn{}, failed
		case "succeeded":
			for _, asset := range seen.Assets {
				if asset.URL == "" {
					continue
				}
				data, err := a.fetch(ctx, asset.URL)
				return drawn{asset.ID, data}, err
			}
			return drawn{}, errors.New("Onlora gave no link to the picture")
		}
		if time.Since(asked) < time.Second {
			// It holds its answer back while a job runs; should it ever not,
			// it is not asked in a tight loop.
			_ = a.pause(ctx, 1)
		}
		if ctx.Err() != nil {
			return drawn{}, ctx.Err()
		}
	}
}

func (a *Artist) pause(ctx context.Context, try int) error {
	pause := a.Pause
	if pause == 0 {
		pause = 2 * time.Second
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(time.Duration(try) * pause):
		return nil
	}
}

// ask puts one question until it is answered, at most tries times, and reads
// the answer into out. An order is safe to repeat (the ref) and looking at a job
// costs nothing.
func (a *Artist) ask(ctx context.Context, account, tool string, args map[string]any, tries int, out any) error {
	var last error
	for try := range tries {
		if try > 0 && a.pause(ctx, try) != nil || ctx.Err() != nil {
			break
		}
		raw, err := a.Call(ctx, account, tool, args)
		if err != nil {
			last = err
			continue
		}
		refused, err := readAnswer(raw, out)
		if err != nil {
			last = err
			continue
		}
		if refused != nil {
			if !refused.Retryable {
				return refusedOrder{refused.Code, refused.Message}
			}
			last = errors.New(refused.Message)
			continue
		}
		return nil
	}
	if last == nil {
		last = ctx.Err()
	}
	return last
}

// readAnswer reads an MCP result, its structuredContent or the JSON in its text,
// into out; a result that is an error is returned as one.
func readAnswer(raw json.RawMessage, out any) (*orderError, error) {
	var result struct {
		IsError    bool            `json:"isError"`
		Structured json.RawMessage `json:"structuredContent"`
		Content    []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		return nil, errors.New("Onlora's answer cannot be read")
	}
	body := []byte(result.Structured)
	for _, part := range result.Content {
		if len(body) > 0 && !bytes.Equal(body, []byte("null")) {
			break
		}
		if part.Type == "text" {
			body = []byte(part.Text)
		}
	}
	if result.IsError {
		var failed struct {
			Error *orderError `json:"error"`
		}
		if json.Unmarshal(body, &failed) != nil || failed.Error == nil {
			return plainRefusal(string(body)), nil
		}
		return failed.Error, nil
	}
	if json.Unmarshal(body, out) != nil {
		return nil, errors.New("Onlora's answer cannot be read")
	}
	return nil, nil
}

// plainRefusal is an error without a code. MCP's own check of the arguments
// (-32602) is about the order; anything else says nothing about whether it was
// taken, so the same id is asked for again.
func plainRefusal(text string) *orderError {
	if strings.Contains(text, "-32602") || strings.Contains(strings.ToLower(text), "invalid arguments") {
		return &orderError{Code: invalidInput, Message: clip(text, 200)}
	}
	return &orderError{Code: "INTERNAL", Message: clip(text, 200), Retryable: true}
}

func clip(text string, max int) string {
	if runes := []rune(strings.TrimSpace(text)); len(runes) > max {
		return string(runes[:max-1]) + "…"
	} else {
		return string(runes)
	}
}

// fetch brings a finished picture here. It is drawn already, so a download
// that breaks is tried again.
func (a *Artist) fetch(ctx context.Context, url string) ([]byte, error) {
	var last error
	for try := range asks {
		if try > 0 && a.pause(ctx, try) != nil {
			break
		}
		data, err := a.fetchOnce(ctx, url)
		if err == nil {
			return data, nil
		}
		last = err
	}
	return nil, last
}

func (a *Artist) fetchOnce(ctx context.Context, url string) ([]byte, error) {
	client := a.HTTP
	if client == nil {
		client = &http.Client{Timeout: 2 * time.Minute}
		if !strings.HasPrefix(url, "https://") {
			return nil, errors.New("the picture's link is not https")
		}
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, errors.New("the picture's link cannot be read")
	}
	response, err := client.Do(request)
	if err != nil {
		// The whole error would carry the signed link; its cause does not.
		var failed *neturl.Error
		if errors.As(err, &failed) {
			err = failed.Err
		}
		return nil, fmt.Errorf("the picture could not be downloaded: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("the picture could not be downloaded: HTTP %d", response.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, maxPictureBytes+1))
	if err != nil || len(data) == 0 || len(data) > maxPictureBytes {
		return nil, errors.New("the picture could not be downloaded whole")
	}
	return data, nil
}
