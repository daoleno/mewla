package main

import (
	"bytes"
	"io"
	"path/filepath"
	"strings"
	"testing"

	"github.com/daoleno/mewla/daemon/modelprofiles"
)

func TestProvidersGatewayTokenPrintsAndRotates(t *testing.T) {
	state := t.TempDir()
	gatewayDir := filepath.Join(state, "codex-gateway")
	if err := runProvidersGatewayToken([]string{"-state-dir", state}, io.Discard, io.Discard); err == nil || !strings.Contains(err.Error(), "makes the token when it starts") {
		t.Fatalf("no token yet: %v", err)
	}
	token, _, err := modelprofiles.LoadOrCreateGatewayToken(gatewayDir)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := runProvidersGatewayToken([]string{"-state-dir", state}, &out, io.Discard); err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(out.String()); got != modelprofiles.GatewayTokenHeader+": "+token.Value {
		t.Fatalf("printed %q", got)
	}
	out.Reset()
	if err := runProvidersGatewayToken([]string{"-rotate", "-state-dir", state}, &out, io.Discard); err != nil {
		t.Fatal(err)
	}
	rotated, err := modelprofiles.ReadGatewayToken(gatewayDir)
	if err != nil || rotated.Value == token.Value {
		t.Fatalf("rotate: %+v %v", rotated, err)
	}
	if got := strings.TrimSpace(out.String()); got != modelprofiles.GatewayTokenHeader+": "+rotated.Value {
		t.Fatalf("printed after rotate %q", got)
	}
}
