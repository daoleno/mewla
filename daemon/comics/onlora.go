package comics

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	neturl "net/url"
	"strings"
	"time"
)

// Comics are drawn through the person's own Onlora plugin (Extensions), with
// two tools that take a filled-in script and nothing else. Every order carries
// an id this computer picked and wrote down first (Ref), so an answer that got
// lost is asked for again under the same id: Onlora answers with the same job,
// and the picture is neither drawn nor paid for twice.

const (
	toolDraw = "draw_cat_comic"
	toolLine = "change_cat_comic_line"
	toolJob  = "get_job"
	// jobWait is how many seconds Onlora holds back the answer about a job.
	jobWait = 45
	// asks is how often one question is put again when no answer came.
	asks = 6
	// maxPictureBytes bounds a drawn picture.
	maxPictureBytes = 24 << 20
)

// Tools are what the Labs switch allows on the person's Onlora account.
var Tools = []string{toolDraw, toolLine}

// Account is a connected Onlora account and the tools it may be asked for.
type Account struct {
	ID      string
	Allowed map[string]bool
}

// Artist is the drawing service, reached through the daemon's plugins.
type Artist struct {
	// Accounts lists the connected Onlora accounts, Call runs one tool on one.
	Accounts func(ctx context.Context) ([]Account, error)
	Call     func(ctx context.Context, account, tool string, args map[string]any) (json.RawMessage, error)
	HTTP     *http.Client
	// Pause is the wait before asking again; zero means two seconds.
	Pause time.Duration
}

// errNoAccount: nothing here can draw.
var errNoAccount = errors.New("no Onlora account may draw comics")

// failedJob: Onlora tried and could not, and took nothing for it. Another try
// is another order, with an id of its own.
type failedJob struct{ reason string }

func (e failedJob) Error() string { return "Onlora could not draw it: " + e.reason }

// refusedOrder: Onlora will not take this order however often it is sent.
type refusedOrder struct{ code, reason string }

func (e refusedOrder) Error() string { return "Onlora refused it: " + e.reason }

func (a *Artist) account(ctx context.Context) (string, error) {
	accounts, err := a.Accounts(ctx)
	if err != nil {
		return "", err
	}
	for _, account := range accounts {
		if account.Allowed[toolDraw] && account.Allowed[toolLine] && account.Allowed[toolJob] {
			return account.ID, nil
		}
	}
	return "", errNoAccount
}

type drawn struct {
	asset string
	data  []byte
}

type jobAnswer struct {
	Job    *jobState  `json:"job"`
	Jobs   []jobState `json:"jobs"`
	Assets []struct {
		ID  string `json:"id"`
		URL string `json:"url"`
	} `json:"assets"`
	Error *orderError `json:"error"`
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

// Order draws one picture under ref and brings it here. Any error but
// failedJob and refusedOrder means the outcome is not known: the same ref may
// and should be asked for again.
func (a *Artist) Order(ctx context.Context, tool, ref string, args map[string]any) (drawn, error) {
	account, err := a.account(ctx)
	if err != nil {
		return drawn{}, err
	}
	order := map[string]any{"ref": ref}
	for name, value := range args {
		order[name] = value
	}
	first, err := a.ask(ctx, account, tool, order)
	if err != nil {
		return drawn{}, err
	}
	if first.Job == nil || first.Job.ID == "" {
		return drawn{}, errors.New("Onlora gave no job")
	}
	id := first.Job.ID
	for {
		// A finished job has no link in the order's answer: get_job gives it.
		seen, err := a.ask(ctx, account, toolJob, map[string]any{"job_ids": []string{id}, "wait_s": jobWait})
		if err != nil {
			return drawn{}, err
		}
		if len(seen.Jobs) == 0 {
			return drawn{}, errors.New("Onlora does not say how the job stands")
		}
		job := seen.Jobs[0]
		switch job.Status {
		case "failed", "canceled", "cancelled":
			reason := job.Status
			if job.Error != nil && job.Error.Message != "" {
				reason = job.Error.Message
			}
			return drawn{}, failedJob{reason}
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

// ask puts one question until it is answered. Both orders are safe to repeat
// (the ref) and looking at a job costs nothing.
func (a *Artist) ask(ctx context.Context, account, tool string, args map[string]any) (jobAnswer, error) {
	var last error
	for try := range asks {
		if try > 0 && a.pause(ctx, try) != nil {
			break
		}
		raw, err := a.Call(ctx, account, tool, args)
		if err != nil {
			last = err
			continue
		}
		answer, err := readAnswer(raw)
		if err != nil {
			last = err
			continue
		}
		if answer.Error != nil {
			if !answer.Error.Retryable {
				return jobAnswer{}, refusedOrder{answer.Error.Code, answer.Error.Message}
			}
			last = errors.New(answer.Error.Message)
			continue
		}
		return answer, nil
	}
	if last == nil {
		last = ctx.Err()
	}
	return jobAnswer{}, last
}

// readAnswer reads an MCP result: its structuredContent, or the JSON in its text.
func readAnswer(raw json.RawMessage) (jobAnswer, error) {
	var result struct {
		IsError    bool            `json:"isError"`
		Structured json.RawMessage `json:"structuredContent"`
		Content    []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		return jobAnswer{}, errors.New("Onlora's answer cannot be read")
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
	var out jobAnswer
	if err := json.Unmarshal(body, &out); err != nil {
		if result.IsError {
			// A refusal in plain words (a script the tool does not take).
			return jobAnswer{Error: &orderError{Code: "INVALID_INPUT", Message: clip(string(body), 200)}}, nil
		}
		return jobAnswer{}, errors.New("Onlora's answer cannot be read")
	}
	if result.IsError && out.Error == nil {
		out.Error = &orderError{Code: "INVALID_INPUT", Message: clip(string(body), 200)}
	}
	if !result.IsError {
		out.Error = nil
	}
	return out, nil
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
