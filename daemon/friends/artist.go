package friends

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
	"strings"
	"sync"
	"time"

	"github.com/daoleno/mewla/daemon/atomicfile"
)

// The image model is reached through the person's own Onlora plugin
// (Extensions), with the tools they allow it: nothing to set up here, and no
// connection means no comics or drawings, never a drawing by other means.

const (
	// artistReserve is how many images of the person's quota the creator never
	// touches: they are the person's to use.
	artistReserve = 10
	// artistWait bounds one picture, waiting for the service included.
	artistWait = 9 * time.Minute
	// artistOrders is how many times one picture is ordered when the service
	// says the order failed, is refunded and may be sent again.
	artistOrders = 3
	// maxDrawnBytes bounds a generated picture's download.
	maxDrawnBytes = 24 << 20
	// artistOrderWait and artistJobWait are how many seconds the service holds
	// an answer back: short for the order, so its job is known before anything
	// can time out (an order is never sent twice), longer for looking.
	artistOrderWait = 5
	artistJobWait   = 45
	// artistLooks is how many times in a row looking at a job may fail.
	artistLooks = 4
	// artistFetches is how often a finished picture's download is tried.
	artistFetches = 4
)

// artistFetchPause is the wait before a second try, longer before each next.
var artistFetchPause = 3 * time.Second

// artistTools are the tools a picture takes, reading back included.
var artistTools = []string{"create_project", "add_asset", "generate_image", "get_job"}

// ArtistAccount is a connected image account and the tools it may be asked for.
type ArtistAccount struct {
	ID      string
	Allowed map[string]bool
}

// Artist draws through a connected Onlora account.
type Artist struct {
	// Accounts lists the connected accounts, Call runs one tool on one of them
	// and returns the service's answer.
	Accounts func(ctx context.Context) ([]ArtistAccount, error)
	Call     func(ctx context.Context, account, tool string, args map[string]any) (json.RawMessage, error)
	// StatePath keeps the project the pictures go to and the uploaded
	// reference sheets, so neither is made twice.
	StatePath string
	HTTP      *http.Client

	mu sync.Mutex
}

type artistState struct {
	Account    string            `json:"account"`
	Project    string            `json:"project"`
	References map[string]string `json:"references,omitempty"`
}

func (a *Artist) account(ctx context.Context) (string, error) {
	accounts, err := a.Accounts(ctx)
	if err != nil {
		return "", err
	}
	if len(accounts) == 0 {
		return "", errors.New("no image connection (connect Onlora in Extensions)")
	}
	var missing []string
	for _, account := range accounts {
		missing = missing[:0]
		for _, tool := range artistTools {
			if !account.Allowed[tool] {
				missing = append(missing, tool)
			}
		}
		if len(missing) == 0 {
			return account.ID, nil
		}
	}
	return "", errors.New("the Onlora connection may not use " + strings.Join(missing, ", ") + " (Extensions, Onlora)")
}

// Ready says how many pictures a sitting may take now, or why none: fewer when
// the period's images would not last to its end otherwise.
func (a *Artist) Ready(ctx context.Context) (int, error) {
	account, err := a.account(ctx)
	if err != nil {
		return 0, err
	}
	var quota struct {
		Left      *float64  `json:"left"`
		PeriodEnd time.Time `json:"periodEnd"`
	}
	if err := a.call(ctx, account, "get_quota", map[string]any{}, &quota); err != nil {
		return 0, fmt.Errorf("Onlora did not say what is left of its quota: %w", err)
	}
	if quota.Left == nil {
		return creatorPictures, nil
	}
	spare := int(*quota.Left) - artistReserve
	if spare < 1 {
		return 0, fmt.Errorf("Onlora has %.0f images left this period, and the last %d are kept for the person", *quota.Left, artistReserve)
	}
	nights := 1
	if left := time.Until(quota.PeriodEnd); left > 0 {
		nights += int(left / (24 * time.Hour))
	}
	if spare < creatorPictures*nights || spare < creatorPictures+creatorRedraws {
		return 1, nil
	}
	return creatorPictures, nil
}

// Draw makes one square picture of prompt with the reference in view.
func (a *Artist) Draw(ctx context.Context, prompt string, reference Reference, dir string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, artistWait)
	defer cancel()
	account, err := a.account(ctx)
	if err != nil {
		return "", err
	}
	project, sheet, err := a.studio(ctx, account, reference)
	if err != nil {
		return "", err
	}
	for order := 1; ; order++ {
		path, again, err := a.order(ctx, account, project, sheet, prompt, dir)
		if err == nil || !again || order == artistOrders || ctx.Err() != nil {
			return path, err
		}
		select {
		case <-ctx.Done():
			return "", err
		case <-time.After(artistFetchPause):
		}
	}
}

// order asks for one picture and waits for it; again says that the service
// failed it, took nothing for it and would try once more.
func (a *Artist) order(ctx context.Context, account, project, sheet, prompt, dir string) (path string, again bool, err error) {
	var made drawnAnswer
	err = a.call(ctx, account, "generate_image", map[string]any{
		"project_id": project, "wait_s": artistOrderWait,
		"items": []map[string]any{{"prompt": prompt, "references": []string{sheet}, "quality": "high", "size": "1024x1024"}},
	}, &made)
	if err != nil {
		return "", false, err
	}
	failed := 0
	for {
		if url := made.url(); url != "" {
			path, err := a.fetch(ctx, url, dir)
			return path, false, err
		}
		if len(made.Jobs) == 0 {
			return "", false, errors.New("Onlora returned neither a picture nor a job")
		}
		job := made.Jobs[0]
		if job.Error != nil {
			again := job.Error.Retryable && (job.Error.Billed == "refunded" || job.Error.Billed == "no")
			return "", again, fmt.Errorf("Onlora could not draw it: %s", firstNonEmptyText(job.Error.Message, job.Error.Code, "no reason given"))
		}
		if job.Status == "succeeded" {
			return "", false, errors.New("Onlora says the picture is done but gave no link to it")
		}
		if job.Status == "failed" || job.Status == "cancelled" || job.ID == "" {
			return "", false, fmt.Errorf("Onlora could not draw it: %s", firstNonEmptyText(job.Message, job.Status))
		}
		var seen drawnAnswer
		if err := a.call(ctx, account, "get_job", map[string]any{"job_ids": []string{job.ID}, "wait_s": artistJobWait}, &seen); err != nil {
			// Looking again costs nothing, the picture is paid for.
			if failed++; failed == artistLooks || ctx.Err() != nil {
				return "", false, err
			}
			select {
			case <-ctx.Done():
				return "", false, err
			case <-time.After(artistFetchPause):
			}
			continue
		}
		made, failed = seen, 0
	}
}

type drawnAnswer struct {
	Assets []struct {
		URL string `json:"url"`
	} `json:"assets"`
	Jobs []struct {
		ID      string `json:"id"`
		Status  string `json:"status"`
		Message string `json:"message"`
		Error   *struct {
			Code    string `json:"code"`
			Message string `json:"message"`
			// Retryable and Billed ("no", "refunded"): a new order costs
			// nothing extra.
			Retryable bool   `json:"retryable"`
			Billed    string `json:"billed"`
		} `json:"error"`
	} `json:"jobs"`
}

func (d drawnAnswer) url() string {
	for _, asset := range d.Assets {
		if asset.URL != "" {
			return asset.URL
		}
	}
	return ""
}

// studio is the project the pictures go to and the pet's uploaded sheet, made
// the first time and again when either is gone.
func (a *Artist) studio(ctx context.Context, account string, reference Reference) (project, sheet string, err error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	var state artistState
	if raw, err := os.ReadFile(a.StatePath); err == nil {
		_ = json.Unmarshal(raw, &state)
	}
	if state.Account != account {
		state = artistState{Account: account}
	}
	upload := func() error {
		var added struct {
			Asset struct {
				ID string `json:"id"`
			} `json:"asset"`
		}
		err := a.call(ctx, account, "add_asset", map[string]any{
			"project_id": state.Project, "title": reference.Name, "mime": reference.Mime, "base64": base64.StdEncoding.EncodeToString(reference.Data),
		}, &added)
		if err == nil && added.Asset.ID == "" {
			err = errors.New("Onlora did not keep the reference picture")
		}
		if err == nil {
			state.References[reference.Key] = added.Asset.ID
		}
		return err
	}
	if state.Project != "" && state.References[reference.Key] != "" {
		return state.Project, state.References[reference.Key], nil
	}
	if state.References == nil {
		state.References = map[string]string{}
	}
	if state.Project == "" || upload() != nil {
		// No project yet, or the person deleted it: a new one.
		if ctx.Err() != nil {
			return "", "", ctx.Err()
		}
		var created struct {
			ID string `json:"id"`
		}
		if err := a.call(ctx, account, "create_project", map[string]any{"title": "Mewla Friends", "brief": "Pictures your agent makes for its Friends posts."}, &created); err != nil {
			return "", "", err
		}
		if created.ID == "" {
			return "", "", errors.New("Onlora did not make a project")
		}
		state.Project, state.References = created.ID, map[string]string{}
		if err := upload(); err != nil {
			return "", "", err
		}
	}
	if raw, err := json.MarshalIndent(state, "", "  "); err == nil {
		_ = atomicfile.Write(a.StatePath, raw, 0o600)
	}
	return state.Project, state.References[reference.Key], nil
}

// forget drops what is remembered, after the service no longer knew it.
func (a *Artist) forget() {
	a.mu.Lock()
	defer a.mu.Unlock()
	_ = os.Remove(a.StatePath)
}

// call runs one tool and reads its answer: an MCP result's structuredContent.
func (a *Artist) call(ctx context.Context, account, tool string, args map[string]any, out any) error {
	raw, err := a.Call(ctx, account, tool, args)
	if err != nil {
		return err
	}
	var result struct {
		IsError    bool            `json:"isError"`
		Structured json.RawMessage `json:"structuredContent"`
		Content    []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		return fmt.Errorf("Onlora's answer to %s cannot be read", tool)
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
		if tool == "generate_image" && saysGone(string(body)) {
			// The project or the sheet is gone: the next sitting starts from
			// a new one. Any other refusal leaves them be.
			a.forget()
		}
		return fmt.Errorf("Onlora refused %s: %s", tool, clipText(string(body), 200))
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("Onlora's answer to %s cannot be read", tool)
	}
	return nil
}

// saysGone reads a refusal that means the project or the sheet is no more.
func saysGone(refusal string) bool {
	refusal = strings.ToLower(refusal)
	for _, word := range []string{"not_found", "not found", "archived", "deleted"} {
		if strings.Contains(refusal, word) {
			return true
		}
	}
	return false
}

// fetch downloads a finished picture. It is already paid for, so a download
// that breaks is tried again.
func (a *Artist) fetch(ctx context.Context, url, dir string) (string, error) {
	var path string
	var err error
	for try := range artistFetches {
		if try > 0 {
			select {
			case <-ctx.Done():
				return "", err
			case <-time.After(time.Duration(try) * artistFetchPause):
			}
		}
		if path, err = a.fetchOnce(ctx, url, dir); err == nil {
			return path, nil
		}
	}
	return "", err
}

func (a *Artist) fetchOnce(ctx context.Context, url, dir string) (string, error) {
	if !strings.HasPrefix(url, "https://") {
		return "", errors.New("the picture's link is not https")
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", errors.New("the picture's link cannot be read")
	}
	client := a.HTTP
	if client == nil {
		client = &http.Client{Timeout: 2 * time.Minute}
	}
	response, err := client.Do(request)
	if err != nil {
		// The whole error would carry the signed link; its cause does not.
		var failed *neturl.Error
		if errors.As(err, &failed) {
			err = failed.Err
		}
		return "", fmt.Errorf("the picture could not be downloaded: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return "", fmt.Errorf("the picture could not be downloaded: HTTP %d", response.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(response.Body, maxDrawnBytes+1))
	if err != nil || len(raw) == 0 || len(raw) > maxDrawnBytes {
		return "", errors.New("the picture could not be downloaded whole")
	}
	kind := sniff(raw[:min(len(raw), 1024)])
	if kind != "png" && kind != "jpeg" && kind != "webp" {
		return "", errors.New("what Onlora returned is not a picture")
	}
	path := filepath.Join(dir, "drawn."+kind)
	return path, atomicfile.Write(path, raw, 0o600)
}
