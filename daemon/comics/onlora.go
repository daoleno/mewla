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
	"slices"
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
	return !a.Paused && a.Tools[toolDraw] && a.Tools[toolLine] && a.Tools[toolJob]
}

// Missing is what keeps these accounts from drawing a comic, and what the
// person can do about it; "" when one of them can.
func Missing(accounts []Account) string {
	best, say := 0, "Connect Onlora in Extensions"
	for _, account := range accounts {
		near, what := 1, "Turn on Onlora in Extensions"
		_, draws := account.Tools[toolDraw]
		_, changes := account.Tools[toolLine]
		switch {
		case account.ready():
			return ""
		case account.Paused:
		case !draws || !changes:
			near, what = 2, "This Onlora account can’t draw comics"
		case account.Changed[toolDraw] || account.Changed[toolLine] || account.Changed[toolJob]:
			near, what = 4, "Onlora changed its comic tools. Review them in Extensions"
		default:
			near, what = 3, "Allow Onlora’s comic tools in Extensions"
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

// Order draws one picture under ref on account and brings it here. Any error but
// failedJob and refusedOrder means the outcome is not known: the same ref may
// and should be asked for again.
func (a *Artist) Order(ctx context.Context, account, tool, ref string, args map[string]any) (drawn, error) {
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
		asked := time.Now()
		// A finished job has no link in the order's answer: get_job gives it.
		seen, err := a.ask(ctx, account, toolJob, map[string]any{"job_ids": []string{id}, "wait_s": jobWait})
		if err != nil {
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

// ask puts one question until it is answered. Both orders are safe to repeat
// (the ref) and looking at a job costs nothing.
func (a *Artist) ask(ctx context.Context, account, tool string, args map[string]any) (jobAnswer, error) {
	var last error
	for try := range asks {
		if try > 0 && a.pause(ctx, try) != nil || ctx.Err() != nil {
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
			return jobAnswer{Error: plainRefusal(string(body))}, nil
		}
		return jobAnswer{}, errors.New("Onlora's answer cannot be read")
	}
	if result.IsError && out.Error == nil {
		out.Error = plainRefusal(string(body))
	}
	if !result.IsError {
		out.Error = nil
	}
	return out, nil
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
