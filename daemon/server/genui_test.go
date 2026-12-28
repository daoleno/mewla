package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/daoleno/mewla/daemon/connections"
	"github.com/daoleno/mewla/daemon/publicweb"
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
	// A streaming answer: the app that holds the head gets only each version's code.
	partial, _ := json.Marshal(map[string]any{"action": "build", "partial": true, "head": "old", "source": "# Plan\nSome words.\n<Panel>\n<Text>Half"})
	code, view := post(string(partial))
	if code != http.StatusOK || view["ok"] != true || view["answer"] != true || view["head"] == nil || view["code"] == nil || view["bundle"] != nil {
		t.Fatalf("partial build: %d %v", code, view)
	}
	again, _ := json.Marshal(map[string]any{"action": "build", "partial": true, "head": view["head_digest"], "source": "# Plan\nSome words.\n<Panel>\n<Text>Half way"})
	if code, view := post(string(again)); code != http.StatusOK || view["ok"] != true || view["head"] != nil || view["code"] == nil {
		t.Fatalf("a version for an app holding the head: %d %v", code, view)
	}
	sum := sha256.Sum256([]byte(`{"action":"set","enabled":false}`))
	if code, _ := request(http.MethodPost, genuiPostPurpose+":sha256="+hex.EncodeToString(sum[:]), `{"action":"set","enabled":true}`); code != http.StatusUnauthorized {
		t.Fatalf("a body other than the signed one: %d", code)
	}
}

type stubLibrary struct {
	accounts []connections.ReadAccount
	body     string
	asked    []map[string]any
}

func (l *stubLibrary) ReadAccounts(string) []connections.ReadAccount { return l.accounts }
func (l *stubLibrary) ReadTool(_ context.Context, _, tool string, args map[string]any) (connections.ReadResult, error) {
	l.asked = append(l.asked, args)
	return connections.ReadResult{Body: []byte(l.body)}, nil
}

func TestACardsPictureComesFromOnloraAsADataURIWithItsCredit(t *testing.T) {
	picture := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write([]byte("\x89PNG fake"))
	}))
	defer picture.Close()
	body, _ := json.Marshal(map[string]any{"structuredContent": map[string]any{"results": []map[string]any{
		{"kind": "image", "previewUrl": "http://plain.example/x.png", "author": "skip"},
		{"kind": "image", "previewUrl": picture.URL + "/thumb", "author": "kevin dooley", "license": "CC BY 2.0"},
	}}})
	library := &stubLibrary{body: string(body), accounts: []connections.ReadAccount{
		{ID: "off", Enabled: false, Reads: map[string]bool{"search_library": true}},
		{ID: "on", Enabled: true, Reads: map[string]bool{"search_library": true}},
	}}
	f := newImageFinder(library)
	f.client = picture.Client()
	image, ok := f.find(context.Background(), "  Lighthouse   at dusk ", 5*time.Second)
	if !ok || !strings.HasPrefix(image.Src, "data:image/png;base64,") || image.Credit != "kevin dooley · CC BY 2.0" {
		t.Fatalf("%v %+v", ok, image)
	}
	if again, _ := f.find(context.Background(), "lighthouse at dusk", time.Second); again != image || len(library.asked) != 1 {
		t.Fatalf("the same words searched again: %d", len(library.asked))
	}
	if library.asked[0]["kind"] != "image" || library.asked[0]["query"] != "lighthouse at dusk" {
		t.Fatalf("asked %v", library.asked[0])
	}
	none := newImageFinder(&stubLibrary{body: string(body)})
	if image, ok := none.find(context.Background(), "x", time.Second); !ok || image.Src != "none" {
		t.Fatalf("no Onlora: %+v", image)
	}
}

func TestPicturesAreFetchedOnlyFromPublicAddresses(t *testing.T) {
	for ip, want := range map[string]bool{"8.8.8.8": true, "198.18.0.7": true, "127.0.0.1": false, "10.1.2.3": false, "192.168.1.1": false, "169.254.1.1": false, "100.101.2.3": false, "::1": false} {
		if got := publicweb.Public(net.ParseIP(ip)); got != want {
			t.Errorf("%s: %v", ip, got)
		}
	}
	got := imageQueries(`<Image query="a cat" height={9} /> <Image alt="x" query='a dog'/> <Image query={"a fox"} />`)
	if strings.Join(got, "|") != "a cat|a dog|a fox" {
		t.Fatalf("%v", got)
	}
}
