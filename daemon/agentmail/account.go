package agentmail

import (
	"context"
	"errors"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/daoleno/mewla/daemon/auth"
	"github.com/daoleno/mewla/daemon/remote"
)

// DefaultServiceURL is Mewla's hosted mail service.
const DefaultServiceURL = "https://api.mewlamail.com"

// ServiceURL is the mail service this computer uses: MEWLA_MAIL_URL when
// set (development), else DefaultServiceURL.
func ServiceURL() string {
	if value := strings.TrimSpace(os.Getenv("MEWLA_MAIL_URL")); value != "" {
		return strings.TrimRight(value, "/")
	}
	return DefaultServiceURL
}

// AccountGrants fetches this computer's route grant from the Mewla account
// service and keeps it until shortly before it expires.
type AccountGrants struct {
	StateDir string
	Auth     *auth.Manager

	mu      sync.Mutex
	grant   string
	expires time.Time
}

// Grant returns a grant valid for at least five more minutes.
func (g *AccountGrants) Grant(ctx context.Context) (string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.grant != "" && time.Until(g.expires) > 5*time.Minute {
		return g.grant, nil
	}
	config, ok, err := remote.LoadAccount(g.StateDir)
	if err != nil {
		return "", err
	}
	if !ok {
		return "", ErrSignedOut
	}
	client, err := remote.NewClient(config.ServiceURL, config.ServiceCAPEM, g.Auth)
	if err != nil {
		return "", err
	}
	machine, err := client.Machine(ctx)
	if errors.Is(err, remote.ErrSignedOut) {
		return "", ErrSignedOut
	}
	if err != nil {
		return "", err
	}
	if machine.Grant == "" {
		return "", errors.New("the Mewla account service sent no grant")
	}
	g.grant = machine.Grant
	g.expires = time.UnixMilli(machine.GrantExpiresAtMS)
	return g.grant, nil
}

// ClientFactory returns the NewClient function a Runtime needs for this
// computer: signed requests with this computer's key and account grant.
func ClientFactory(stateDir string, authManager *auth.Manager) func(context.Context) (*Client, error) {
	grants := &AccountGrants{StateDir: stateDir, Auth: authManager}
	client := &Client{
		BaseURL: ServiceURL(),
		Auth:    authManager,
		Grants:  grants,
		HTTP:    &http.Client{Timeout: 70 * time.Second},
	}
	return func(context.Context) (*Client, error) {
		if _, ok, err := remote.LoadAccount(stateDir); err != nil {
			return nil, err
		} else if !ok {
			return nil, ErrSignedOut
		}
		return client, nil
	}
}
