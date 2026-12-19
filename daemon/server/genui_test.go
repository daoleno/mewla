package server

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestGenuiSwitchAndBuildAreSigned(t *testing.T) {
	a, priv, device := sessionFileAuthFixture(t)
	s := New(a, nil, nil, nil, nil, nil, nil)
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	request := func(method, purpose, body string) (int, map[string]any) {
		t.Helper()
		req, _ := http.NewRequest(method, srv.URL+"/genui", strings.NewReader(body))
		req.Header.Set("Authorization", calendarAuthHeader(priv, a.DaemonID(), device, purpose))
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var view map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&view)
		return resp.StatusCode, view
	}
	post := func(body string) (int, map[string]any) {
		raw, _ := json.Marshal(json.RawMessage(body))
		sum := sha256.Sum256(raw)
		return request(http.MethodPost, genuiPostPurpose+":sha256="+hex.EncodeToString(sum[:]), string(raw))
	}
	if code, view := request(http.MethodGet, genuiGetPurpose, ""); code != http.StatusOK || view["enabled"] != false {
		t.Fatalf("off until turned on: %d %v", code, view)
	}
	if code, view := post(`{"action":"set","enabled":true}`); code != http.StatusOK || view["enabled"] != true {
		t.Fatalf("on: %d %v", code, view)
	}
	if code, view := request(http.MethodGet, genuiGetPurpose, ""); code != http.StatusOK || view["enabled"] != true {
		t.Fatalf("kept: %d %v", code, view)
	}
	good, _ := json.Marshal(map[string]string{"action": "build", "source": "// Hi\nimport { Text } from \"nsh\";\nexport default () => <Text>Hi</Text>;\n"})
	if code, view := post(string(good)); code != http.StatusOK || view["ok"] != true || view["title"] != "Hi" || !strings.Contains(view["bundle"].(string), "__mewlaMount(") {
		t.Fatalf("build: %d %v", code, view)
	}
	bad, _ := json.Marshal(map[string]string{"action": "build", "source": "// Oops\nimport { View } from \"nsh\";\nexport default () => <View>;\n"})
	if code, view := post(string(bad)); code != http.StatusOK || view["ok"] != false || view["kind"] != "compile" || view["title"] != "Oops" {
		t.Fatalf("a card that does not compile: %d %v", code, view)
	}
	refused, _ := json.Marshal(map[string]string{"action": "build", "source": "import { fetch } from \"nsh\";\nexport default () => { fetch(\"x\"); return null; };\n"})
	if code, view := post(string(refused)); code != http.StatusOK || view["kind"] != "refused" {
		t.Fatalf("a refused card: %d %v", code, view)
	}
	sum := sha256.Sum256([]byte(`{"action":"set","enabled":false}`))
	if code, _ := request(http.MethodPost, genuiPostPurpose+":sha256="+hex.EncodeToString(sum[:]), `{"action":"set","enabled":true}`); code != http.StatusUnauthorized {
		t.Fatalf("a body other than the signed one: %d", code)
	}
}
