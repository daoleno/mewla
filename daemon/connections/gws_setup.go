package connections

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/daoleno/mewla/daemon/atomicfile"
	"github.com/daoleno/mewla/daemon/lazyre"
)

// gws signs in with an OAuth client in the person's own Google Cloud project.
// Google's Personal mode page makes that project and a Desktop app client in
// one step: the client works only for the Google account that made it, needs
// no review, shows no unverified-app screen and its sign-in doesn't expire
// after seven days. Google offers no API for it, so the person presses
// Continue there and pastes the client here.
// https://support.google.com/cloud/answer/15544987#personal-mode
const gwsPersonalMode = "https://console.cloud.google.com/auth/overview/personal?apis=ws&clientType=desktop&isAgent=true"
const gwsSetupMessage = "On a computer, open Google's page as the Google account whose mail and calendar you want read, tick the agreement and press Continue. Then paste the client ID and secret here."

// setupFlow reports whether Connect first needs the person's OAuth client.
func (gwsCLI) setupFlow(m *Manager, ctx context.Context, f *connectFlow) (bool, error) {
	st, err := m.gwsAuthStatus(ctx)
	if err != nil {
		return false, err
	}
	if st.ClientConfigExists && st.ClientConfigError == "" {
		return false, nil
	}
	f.SetupRequired = true
	f.Expires = time.Now().Add(30 * time.Minute)
	f.CodeRequired, f.AuthorizationURL, f.Message = true, gwsPersonalMode, gwsSetupMessage
	return true, nil
}

var gwsClientID = lazyre.New(`^[0-9]{6,}-[a-z0-9]+\.apps\.googleusercontent\.com$`)
var gwsClientSecret = lazyre.New(`^[A-Za-z0-9_-]{10,200}$`)
var gwsProjectID = lazyre.New(`^[a-z][a-z0-9-]{4,28}[a-z0-9]$`)

// parseGWSClient accepts the JSON the console downloads, or the client ID and
// secret pasted as two words.
func parseGWSClient(raw string) (id, secret, project string, err error) {
	raw = strings.TrimSpace(raw)
	bad := errors.New("Paste the client ID and secret. The ID ends in .apps.googleusercontent.com.")
	if raw == "" || len(raw) > 4096 {
		return "", "", "", bad
	}
	if strings.HasPrefix(raw, "{") {
		var file map[string]struct {
			ClientID     string `json:"client_id"`
			ClientSecret string `json:"client_secret"`
			ProjectID    string `json:"project_id"`
		}
		if json.Unmarshal([]byte(raw), &file) != nil {
			return "", "", "", bad
		}
		if _, web := file["web"]; web {
			return "", "", "", errors.New("That is a web client. Create a Desktop app client instead.")
		}
		c, ok := file["installed"]
		if !ok {
			return "", "", "", bad
		}
		id, secret, project = c.ClientID, c.ClientSecret, c.ProjectID
	} else {
		fields := strings.FieldsFunc(raw, func(r rune) bool { return r == ' ' || r == '\t' || r == ',' || r == '\n' || r == '\r' || r == ':' })
		if len(fields) != 2 {
			return "", "", "", bad
		}
		id, secret = fields[0], fields[1]
		if !strings.HasSuffix(id, ".apps.googleusercontent.com") {
			id, secret = secret, id
		}
	}
	if !gwsClientID.MatchString(id) || !gwsClientSecret.MatchString(secret) || project != "" && !gwsProjectID.MatchString(project) {
		return "", "", "", bad
	}
	return id, secret, project, nil
}

// finishSetup stores the client where gws itself reads it. The secret goes only
// to gws's client_secret.json, never to Mewla's records.
func (gwsCLI) finishSetup(m *Manager, ctx context.Context, f *connectFlow, pasted string) error {
	id, secret, project, err := parseGWSClient(pasted)
	if err != nil {
		return err
	}
	st, err := m.gwsAuthStatus(ctx)
	if err != nil {
		return err
	}
	if st.ClientConfig == "" || !filepath.IsAbs(st.ClientConfig) {
		return errors.New("Could not find the Google Workspace CLI configuration.")
	}
	data, _ := json.MarshalIndent(map[string]any{"installed": map[string]any{
		"client_id": id, "client_secret": secret, "project_id": project,
		"auth_uri": "https://accounts.google.com/o/oauth2/auth", "token_uri": "https://oauth2.googleapis.com/token",
		"auth_provider_x509_cert_url": "https://www.googleapis.com/oauth2/v1/certs", "redirect_uris": []string{"http://localhost"},
	}}, "", "  ")
	if err := os.MkdirAll(filepath.Dir(st.ClientConfig), 0700); err != nil {
		return errors.New("Could not save the Google client.")
	}
	if err := atomicfile.Write(st.ClientConfig, data, 0600); err != nil {
		return errors.New("Could not save the Google client.")
	}
	return nil
}
