package connections

import (
	"encoding/json"
	"testing"
)

// A call of Mewla's own (the person's switch) needs no grant to agents and no
// review of a changed definition; it gives no agent anything, only reviewed
// tools run that way, and nobody outside the daemon can ask for it.
func TestMewlasOwnCall(t *testing.T) {
	schema := json.RawMessage(`{"type":"object"}`)
	tools := []Tool{{Name: "generate_image", InputSchema: schema}, {Name: "publish_everything", InputSchema: schema}}
	r := &record{
		Account: Account{Integration: "onlora", Endpoint: onloraMCP, AuthMethod: "mcp_oauth", Enabled: true, Status: "connected", Tools: tools},
		Grants:  map[string]string{},
		Updates: map[string]string{"generate_image": fingerprint(tools[0])},
	}
	if _, _, err := checkInvoke(r, Request{Tool: "generate_image"}); err == nil {
		t.Fatal("an agent ran a tool it was not allowed")
	}
	if _, _, err := checkInvoke(r, Request{Tool: "generate_image", Own: true}); err != nil {
		t.Fatal(err)
	}
	if len(r.Grants) != 0 || len(r.Updates) != 1 {
		t.Fatalf("an agent was given something: %v %v", r.Grants, r.Updates)
	}
	if _, _, err := checkInvoke(r, Request{Tool: "publish_everything", Own: true}); err == nil {
		t.Fatal("a tool nobody reviewed ran")
	}
	r.Account.Endpoint = "https://elsewhere.example/mcp"
	if _, _, err := checkInvoke(r, Request{Tool: "generate_image", Own: true}); err == nil {
		t.Fatal("ran on another endpoint")
	}
	r.Account.Endpoint, r.Account.Enabled = onloraMCP, false
	if _, _, err := checkInvoke(r, Request{Tool: "generate_image", Own: true}); err == nil {
		t.Fatal("ran on an account that is off")
	}
	var wire Request
	if err := json.Unmarshal([]byte(`{"action":"invoke","Own":true,"own":true}`), &wire); err != nil || wire.Own {
		t.Fatalf("set from the wire: %v %v", wire.Own, err)
	}
}
