// Package agentmail is the daemon side of Mewla Mail: mailboxes on the hosted
// mail service that belong to this computer, the mail they receive (kept
// here, not on the service), and waiting for a message.
package agentmail

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/daoleno/mewla/daemon/auth"
	"github.com/daoleno/mewla/daemon/linkproto"
	"github.com/daoleno/mewla/daemon/mailsvc"
)

// GrantSource returns this computer's current route grant from the account
// service. The mail service learns whose mailbox it is from it.
type GrantSource interface {
	Grant(ctx context.Context) (string, error)
}

// Client calls the hosted mail service as this computer.
type Client struct {
	BaseURL string
	Auth    *auth.Manager
	Grants  GrantSource
	HTTP    *http.Client
}

// ServiceError is a refusal from the mail service.
type ServiceError struct {
	Status int
	Code   string
}

func (e *ServiceError) Error() string {
	switch e.Code {
	case "mailbox_limit":
		return "this Mewla account already has as many open mailboxes as it may; release one first"
	case "no_mailbox":
		return "no such mailbox on this computer"
	case "grant", "unauthorized":
		return "the mail service did not accept this computer's sign-in"
	}
	return fmt.Sprintf("the mail service answered %d %s", e.Status, e.Code)
}

// Create asks for a new address.
func (c *Client) Create(ctx context.Context, hint string, ttl time.Duration) (mailsvc.Mailbox, error) {
	var out mailsvc.Mailbox
	err := c.do(ctx, http.MethodPost, "/v1/mailboxes", mailsvc.CreateRequest{Hint: hint, TTLSeconds: int64(ttl / time.Second)}, &out)
	return out, err
}

// Standing returns the standing addresses (postmaster@, abuse@) this
// computer's account reads: none unless it is the service operator's.
func (c *Client) Standing(ctx context.Context) ([]string, error) {
	var out mailsvc.StandingResponse
	err := c.do(ctx, http.MethodGet, "/v1/standing", nil, &out)
	return out.Addresses, err
}

// List returns this computer's mailboxes the service has open.
func (c *Client) List(ctx context.Context) ([]mailsvc.Mailbox, error) {
	var out struct {
		Mailboxes []mailsvc.Mailbox `json:"mailboxes"`
	}
	err := c.do(ctx, http.MethodGet, "/v1/mailboxes", nil, &out)
	return out.Mailboxes, err
}

// Extend sets a mailbox to close ttl from now.
func (c *Client) Extend(ctx context.Context, address string, ttl time.Duration) (mailsvc.Mailbox, error) {
	var out mailsvc.Mailbox
	err := c.do(ctx, http.MethodPut, "/v1/mailboxes/"+url.PathEscape(address)+"/expiry", mailsvc.ExpiryRequest{TTLSeconds: int64(ttl / time.Second)}, &out)
	return out, err
}

// Release closes a mailbox for good: mail to it is refused from now on.
func (c *Client) Release(ctx context.Context, address string) error {
	return c.do(ctx, http.MethodDelete, "/v1/mailboxes/"+url.PathEscape(address), nil, nil)
}

// Fetched is a message as it left the service.
type Fetched struct {
	ID         string
	Address    string
	ReceivedAt time.Time
	MailFrom   string
	Raw        []byte
}

// Inbox returns waiting messages, holding the request up to wait for one.
func (c *Client) Inbox(ctx context.Context, wait time.Duration) ([]Fetched, error) {
	var out mailsvc.InboxResponse
	if err := c.do(ctx, http.MethodPost, "/v1/inbox", mailsvc.InboxRequest{WaitSeconds: int(wait / time.Second)}, &out); err != nil {
		return nil, err
	}
	fetched := make([]Fetched, 0, len(out.Messages))
	for _, message := range out.Messages {
		raw, err := base64.StdEncoding.DecodeString(message.Raw)
		if err != nil {
			return nil, fmt.Errorf("mail service sent an unreadable message: %w", err)
		}
		fetched = append(fetched, Fetched{
			ID: message.ID, Address: message.Address, ReceivedAt: time.UnixMilli(message.ReceivedAt),
			MailFrom: message.MailFrom, Raw: raw,
		})
	}
	return fetched, nil
}

// Ack tells the service the messages are kept here, so it deletes them.
func (c *Client) Ack(ctx context.Context, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	return c.do(ctx, http.MethodPost, "/v1/inbox/ack", mailsvc.AckRequest{IDs: ids}, nil)
}

func (c *Client) do(ctx context.Context, method, path string, body, out any) error {
	var raw []byte
	if body != nil {
		var err error
		if raw, err = json.Marshal(body); err != nil {
			return err
		}
	}
	grant, err := c.Grants.Grant(ctx)
	if err != nil {
		return err
	}
	base := strings.TrimRight(c.BaseURL, "/")
	parsed, err := url.Parse(base + path)
	if err != nil {
		return err
	}
	request, err := http.NewRequestWithContext(ctx, method, parsed.String(), bytes.NewReader(raw))
	if err != nil {
		return err
	}
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	timestamp := strconv.FormatInt(time.Now().UnixMilli(), 10)
	nonce, err := linkproto.RandomID(16)
	if err != nil {
		return err
	}
	signature := c.Auth.CreateLinkSignature(mailsvc.Scheme.Payload(method, parsed.Path, timestamp, nonce, raw))
	request.Header.Set("Authorization", mailsvc.Scheme.Header(c.Auth.PublicKeyHex(), timestamp, nonce, signature))
	request.Header.Set(mailsvc.GrantHeader, grant)
	httpClient := c.HTTP
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	response, err := httpClient.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	payload, err := io.ReadAll(io.LimitReader(response.Body, 64<<20))
	if err != nil {
		return err
	}
	if response.StatusCode < 200 || response.StatusCode > 299 {
		var failure struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(payload, &failure)
		return &ServiceError{Status: response.StatusCode, Code: failure.Error}
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(payload, out); err != nil {
		return errors.New("the mail service sent an unreadable answer")
	}
	return nil
}
