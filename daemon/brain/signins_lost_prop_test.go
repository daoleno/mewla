package brain

import (
	"strings"
	"testing"

	"pgregory.net/rapid"
)

// Bug 2bd81a1e5: the Chat notice for the agents' browser losing sign-ins named
// only the first 8 sites and "N more", so the person could not tell which
// sites to sign in to again. Property: for any set of sites, the notice names
// every one of them.
func TestPropSignInsLostNoticeNamesEverySite(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		sites := rapid.SliceOfNDistinct(rapid.StringMatching(`[a-z]{1,10}\.(com|io|org|cn)`), 1, 30, func(site string) string { return site }).Draw(t, "sites")
		body := agentBrowserSignInsLostBody(sites)
		named := strings.TrimSuffix(strings.TrimPrefix(body, "The agents' browser no longer has your sign-in for "), ". To sign in again, open an agent's screen in Screen and sign in there.")
		listed := map[string]bool{}
		for _, site := range strings.Split(named, ", ") {
			listed[site] = true
		}
		for _, site := range sites {
			if !listed[site] {
				t.Fatalf("%d sites: %q is not named in %q", len(sites), site, body)
			}
		}
	})
}
