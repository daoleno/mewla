package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/daoleno/mewla/daemon/auth"
	"github.com/daoleno/mewla/daemon/control"
	"github.com/daoleno/mewla/daemon/modelprofiles"
)

func runProvidersCommand(args []string, stderr io.Writer) error {
	if len(args) > 0 && args[0] == "fallback" {
		return runProvidersFallback(args[1:], stderr)
	}
	if len(args) > 0 && args[0] == "local" {
		return runProvidersLocal(args[1:], stderr)
	}
	if len(args) > 0 && args[0] == "usage" {
		return runProvidersUsage(args[1:], stderr)
	}
	if len(args) > 0 && args[0] == "gateway-token" {
		return runProvidersGatewayToken(args[1:], os.Stdout, stderr)
	}
	if len(args) == 0 || isHelpArg(args[0]) || args[0] != "image-model" {
		fmt.Fprintln(stderr, "Usage: mewla providers image-model [show | set <model> | clear] [--connection <id>]")
		fmt.Fprintln(stderr, "       mewla providers fallback [show | set <fallback-id> | clear] [--connection <id>]")
		fmt.Fprintln(stderr, "       mewla providers local")
		fmt.Fprintln(stderr, "       mewla providers usage --connection <id>")
		fmt.Fprintln(stderr, "       mewla providers gateway-token [-rotate]")
		return flag.ErrHelp
	}
	return runProvidersImageModel(args[1:], stderr)
}

// runProvidersFallback shows or changes the connection each connection's
// model requests go to while it fails.
func runProvidersFallback(args []string, stderr io.Writer) error {
	fs := flag.NewFlagSet("mewla providers fallback", flag.ContinueOnError)
	fs.SetOutput(stderr)
	cfg := cliConfig{json: true}
	var connectionID string
	fs.StringVar(&cfg.stateDir, "state-dir", "", "state directory for daemon identity and control socket")
	fs.StringVar(&connectionID, "connection", "", "the connection whose fallback to set or clear")
	fs.Usage = func() {
		fmt.Fprintln(stderr, "Usage: mewla providers fallback [show | set <fallback-id> | clear] [--connection <id>]")
		fmt.Fprintln(stderr, "")
		fmt.Fprintln(stderr, "When a connection fails a request before the agent heard anything (unreachable,")
		fmt.Fprintln(stderr, "busy, rate-limited, out of credit, key refused), the request goes to its fallback,")
		fmt.Fprintln(stderr, "and the connection rests for a while before it is asked again.")
		fmt.Fprintln(stderr, "")
		fs.PrintDefaults()
	}
	action := "show"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		action, args = args[0], args[1:]
	}
	positional, err := parseInterleaved(fs, args)
	if err != nil {
		return err
	}
	req := control.Request{Type: "provider_list"}
	switch action {
	case "show":
	case "set":
		if len(positional) != 1 || connectionID == "" {
			return fmt.Errorf("usage: mewla providers fallback set <fallback-id> --connection <id>")
		}
		req = control.Request{Type: "provider_set_fallback", ConnectionID: connectionID, FallbackConnectionID: positional[0]}
	case "clear":
		if connectionID == "" {
			return fmt.Errorf("usage: mewla providers fallback clear --connection <id>")
		}
		req = control.Request{Type: "provider_set_fallback", ConnectionID: connectionID}
	default:
		fs.Usage()
		return fmt.Errorf("unknown fallback action: %s", action)
	}
	resp, err := callControl(cfg, req)
	if err != nil {
		return err
	}
	if !resp.OK || resp.Providers == nil {
		return writeControlResponse(os.Stdout, resp, true)
	}
	type row struct {
		ConnectionID string `json:"connection_id"`
		Name         string `json:"name"`
		Fallback     string `json:"fallback_connection_id"`
	}
	rows := []row{}
	for _, conn := range resp.Providers.Connections {
		rows = append(rows, row{ConnectionID: conn.ID, Name: conn.Name, Fallback: conn.FallbackID})
	}
	encoder := json.NewEncoder(os.Stdout)
	encoder.SetIndent("", "  ")
	return encoder.Encode(rows)
}

// runProvidersLocal lists the model servers running on this computer (Ollama,
// LM Studio, an OpenAI-style server on a usual port), as Add Provider offers
// them.
func runProvidersLocal(args []string, stderr io.Writer) error {
	fs := flag.NewFlagSet("mewla providers local", flag.ContinueOnError)
	fs.SetOutput(stderr)
	cfg := cliConfig{json: true}
	fs.StringVar(&cfg.stateDir, "state-dir", "", "state directory for daemon identity and control socket")
	if _, err := parseInterleaved(fs, args); err != nil {
		return err
	}
	resp, err := callControl(cfg, control.Request{Type: "provider_detect_local"})
	if err != nil {
		return err
	}
	if !resp.OK {
		return writeControlResponse(os.Stdout, resp, true)
	}
	found := resp.LocalProviders
	if found == nil {
		found = []modelprofiles.LocalProvider{}
	}
	encoder := json.NewEncoder(os.Stdout)
	encoder.SetIndent("", "  ")
	return encoder.Encode(found)
}

// runProvidersUsage prints what a connection's model requests used, its last
// failures and its daily totals, as its Provider page shows them.
func runProvidersUsage(args []string, stderr io.Writer) error {
	fs := flag.NewFlagSet("mewla providers usage", flag.ContinueOnError)
	fs.SetOutput(stderr)
	cfg := cliConfig{json: true}
	var connectionID string
	fs.StringVar(&cfg.stateDir, "state-dir", "", "state directory for daemon identity and control socket")
	fs.StringVar(&connectionID, "connection", "", "the connection whose usage to show")
	if _, err := parseInterleaved(fs, args); err != nil {
		return err
	}
	if strings.TrimSpace(connectionID) == "" {
		fmt.Fprintln(stderr, "Usage: mewla providers usage --connection <id>")
		return flag.ErrHelp
	}
	resp, err := callControl(cfg, control.Request{Type: "provider_usage", ConnectionID: connectionID})
	if err != nil {
		return err
	}
	if !resp.OK || resp.ProviderUsage == nil {
		return writeControlResponse(os.Stdout, resp, true)
	}
	encoder := json.NewEncoder(os.Stdout)
	encoder.SetIndent("", "  ")
	return encoder.Encode(resp.ProviderUsage)
}

// runProvidersImageModel shows or changes the image_model of Codex
// connections: the model the gateway sends for Codex's built-in image_gen
// instead of the gpt-image-2 Codex names.
func runProvidersImageModel(args []string, stderr io.Writer) error {
	fs := flag.NewFlagSet("mewla providers image-model", flag.ContinueOnError)
	fs.SetOutput(stderr)
	cfg := cliConfig{json: true}
	var connectionID string
	fs.StringVar(&cfg.stateDir, "state-dir", "", "state directory for daemon identity and control socket")
	fs.StringVar(&connectionID, "connection", "", "Codex connection id (default: the selected Codex connection)")
	fs.Usage = func() {
		fmt.Fprintln(stderr, "Usage: mewla providers image-model [show | set <model> | clear] [--connection <id>]")
		fmt.Fprintln(stderr, "")
		fmt.Fprintln(stderr, "Codex's built-in image_gen always asks for gpt-image-2. A Codex connection's")
		fmt.Fprintln(stderr, "image_model makes the gateway send that model instead on /v1/images/generations")
		fmt.Fprintln(stderr, "and /v1/images/edits; clear restores the unchanged request. The next image_gen")
		fmt.Fprintln(stderr, "call uses it; Codex does not restart.")
		fmt.Fprintln(stderr, "")
		fs.PrintDefaults()
	}
	action := "show"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		action, args = args[0], args[1:]
	}
	positional, err := parseInterleaved(fs, args)
	if err != nil {
		return err
	}
	req := control.Request{Type: "provider_list"}
	switch action {
	case "show":
		if len(positional) != 0 {
			return fmt.Errorf("usage: mewla providers image-model show")
		}
	case "set":
		if len(positional) != 1 || strings.TrimSpace(positional[0]) == "" {
			return fmt.Errorf("usage: mewla providers image-model set <model> [--connection <id>]")
		}
		req = control.Request{Type: "provider_set_image_model", ConnectionID: connectionID, ModelID: positional[0]}
	case "clear":
		if len(positional) != 0 {
			return fmt.Errorf("usage: mewla providers image-model clear [--connection <id>]")
		}
		req = control.Request{Type: "provider_set_image_model", ConnectionID: connectionID}
	default:
		fs.Usage()
		return fmt.Errorf("unknown image-model action: %s", action)
	}
	resp, err := callControl(cfg, req)
	if err != nil {
		return err
	}
	if !resp.OK || resp.Providers == nil {
		return writeControlResponse(os.Stdout, resp, true)
	}
	encoder := json.NewEncoder(os.Stdout)
	encoder.SetIndent("", "  ")
	return encoder.Encode(codexImageModels(*resp.Providers))
}

// parseInterleaved parses flags given before or after positional arguments
// (flag.Parse alone stops at the first positional one).
func parseInterleaved(fs *flag.FlagSet, args []string) ([]string, error) {
	positional := []string{}
	for {
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		if fs.NArg() == 0 {
			return positional, nil
		}
		positional = append(positional, fs.Arg(0))
		args = fs.Args()[1:]
	}
}

type codexImageModelRow struct {
	ConnectionID string `json:"connection_id"`
	Name         string `json:"name"`
	Selected     bool   `json:"selected"`
	ImageModel   string `json:"image_model"`
}

func codexImageModels(proj modelprofiles.ProviderCatalogProjection) []codexImageModelRow {
	selected := proj.Defaults[modelprofiles.ClientCodex].ConnectionID
	rows := []codexImageModelRow{}
	for _, conn := range proj.Connections {
		isCodex := false
		for _, client := range conn.Clients {
			isCodex = isCodex || client == modelprofiles.ClientCodex
		}
		if isCodex {
			rows = append(rows, codexImageModelRow{ConnectionID: conn.ID, Name: conn.Name, Selected: conn.ID == selected, ImageModel: conn.ImageModel})
		}
	}
	return rows
}

// runProvidersGatewayToken prints the header the machine gateway requires,
// for a program pointed at the gateway by hand (Mewla writes it into Codex's
// and Claude Code's own configs). -rotate makes a new token: the running
// daemon takes it up within seconds and rewrites those configs; programs
// already running keep working until they restart.
func runProvidersGatewayToken(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("mewla providers gateway-token", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var stateDir string
	var rotate bool
	fs.StringVar(&stateDir, "state-dir", "", "state directory of the daemon whose gateway this is")
	fs.BoolVar(&rotate, "rotate", false, "make a new token (the daemon rewrites the Codex and Claude Code configs)")
	fs.Usage = func() {
		fmt.Fprintln(stderr, "Usage: mewla providers gateway-token [-rotate] [-state-dir DIR]")
		fmt.Fprintln(stderr, "")
		fmt.Fprintln(stderr, "Prints the header every request to Mewla's local model gateway must carry:")
		fmt.Fprintln(stderr, "  "+modelprofiles.GatewayTokenHeader+": <token>")
		fmt.Fprintln(stderr, "Codex and Claude Code get it from the configs Mewla writes; this is for a")
		fmt.Fprintln(stderr, "program you point at the gateway yourself. Keep it secret: it spends your")
		fmt.Fprintln(stderr, "Providers' credit.")
		fmt.Fprintln(stderr, "")
		fs.PrintDefaults()
	}
	if _, err := parseInterleaved(fs, args); err != nil {
		return err
	}
	dir, err := auth.ResolveStorageDir(stateDir)
	if err != nil {
		return err
	}
	gatewayDir := filepath.Join(dir, "codex-gateway")
	if rotate {
		token, err := modelprofiles.NewGatewayToken()
		if err != nil {
			return err
		}
		if err := modelprofiles.WriteGatewayToken(gatewayDir, token); err != nil {
			return err
		}
		fmt.Fprintln(stderr, "Made a new gateway token. The running daemon rewrites the Codex and Claude Code configs within seconds; programs started before keep working until they restart.")
	}
	token, err := modelprofiles.ReadGatewayToken(gatewayDir)
	if err != nil {
		return fmt.Errorf("%w (the daemon makes the token when it starts)", err)
	}
	_, err = fmt.Fprintln(stdout, modelprofiles.GatewayTokenHeaderLine(token.Value))
	return err
}
