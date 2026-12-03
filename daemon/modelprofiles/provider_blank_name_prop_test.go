package modelprofiles

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"pgregory.net/rapid"
)

// Bug 17cf0926f: a Provider connection created or edited with a blank name
// was given the preset's label instead of being refused, so what the person
// typed (nothing, or only spaces) was silently replaced. Property: for any
// name made only of whitespace (any Unicode spaces, tabs, line breaks), with
// any preset and address, creating a connection is refused and changes
// nothing in the catalog, while the same connection with a name is created.
func TestPropBlankProviderNameIsRefusedWithoutWrites(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("CODEX_HOME", t.TempDir())
	base := t.TempDir()
	space := rapid.SampledFrom([]rune{' ', '\t', '\n', '\r', '\v', '\f', '\u0085', '\u00a0', '\u1680', '\u2000', '\u2007', '\u2028', '\u2029', '\u205f', '\u3000'})
	rapid.Check(t, func(t *rapid.T) {
		root, err := os.MkdirTemp(base, "owner")
		if err != nil {
			t.Fatal(err)
		}
		owner, err := StartOwner(OwnerConfig{
			ProfilesPath:  filepath.Join(root, "model-profiles.toml"),
			RoutesPath:    filepath.Join(root, "route-bindings.json"),
			ListenerPath:  filepath.Join(root, "route-listener.json"),
			DiscoveryPath: filepath.Join(root, "provider-discovery.json"),
			Lookup:        func(string) (string, bool) { return "", false },
			Verifier:      BuiltinEnvelopeVerifier{},
			Credentials:   NewMemoryCredentialStore(),
		})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = owner.Close() }()
		name := string(rapid.SliceOfN(space, 0, 6).Draw(t, "name"))
		preset := rapid.SampledFrom([]string{ProviderPresetCustom, ProviderPresetOpenRouter, ProviderPresetDeepSeek}).Draw(t, "preset")
		client := rapid.SampledFrom([]string{ClientCodex, ClientClaude}).Draw(t, "client")
		in := ProviderConnectionInput{Name: name, PresetID: preset, Client: client}
		if preset == ProviderPresetCustom {
			in.BaseURL = "https://" + rapid.StringMatching(`[a-z]{1,8}`).Draw(t, "host") + ".example/v1"
			in.ModelID, in.Advanced = "some-model", true
		}
		before := owner.Catalog()
		if _, err := owner.UpsertProviderConnection(in, "sk-not-real", before.Revision, true); err == nil {
			t.Fatalf("a connection named %q (%s, %s) was created", name, preset, client)
		}
		after := owner.Catalog()
		if after.Revision != before.Revision || !reflect.DeepEqual(after, before) {
			t.Fatalf("a refused blank name %q changed the catalog (revision %d -> %d)", strings.TrimSpace(name), before.Revision, after.Revision)
		}
		// The same connection with a name of its own is taken: the refusal
		// is the name's.
		in.Name = name + "Work" + name
		if _, err := owner.UpsertProviderConnection(in, "sk-not-real", after.Revision, true); err != nil {
			t.Fatalf("a connection named %q (%s, %s) was refused: %v", in.Name, preset, client, err)
		}
	})
}
