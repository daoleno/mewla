package watch

import (
	"fmt"
	"maps"
	"slices"
	"testing"
	"time"

	"pgregory.net/rapid"
)

// Bug ca66148d0: a Watch project was copied by a JSON round trip, which
// rewrites what JSON cannot hold (bytes that are not UTF-8, a time's zone and
// nanoseconds beyond its text). Property: for any project, the copy holds the
// same bytes in every string, the same instants in the same zones, and shares
// no slice, map or pointer with the original.
func TestPropCloneProjectIsExactAndIndependent(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		project := projectGen().Draw(t, "project")
		want := projectText(project)
		clone := cloneProject(project)
		if got := projectText(clone); got != want {
			t.Fatalf("clone differs:\n got %s\nwant %s", got, want)
		}
		// Change everything the clone can reach; the original stays.
		for i := range clone.Remotes {
			clone.Remotes[i].URL += "x"
		}
		if clone.GitHub != nil {
			clone.GitHub.Owner += "x"
			for key := range clone.GitHub.Endpoints {
				clone.GitHub.Endpoints[key] += "x"
			}
		}
		if clone.Linear != nil {
			clone.Linear.Coverage += "x"
			for i := range clone.Linear.Suggested {
				clone.Linear.Suggested[i].Key += "x"
			}
			if clone.Linear.Confirmed != nil {
				clone.Linear.Confirmed.Key += "x"
			}
		}
		if got := projectText(project); got != want {
			t.Fatalf("changing the clone changed the project:\n got %s\nwant %s", got, want)
		}
	})
}

// projectText prints a project with what its pointers point at, each string
// quoted byte for byte and each time with its zone.
func projectText(p Project) string {
	s := fmt.Sprintf("%q %q %q %#v %v %v %q %q", p.ID, p.Name, p.Root, p.Remotes, p.Builtin, p.Renamed, p.FirstSeen.String(), p.LastSeen.String())
	if g := p.GitHub; g != nil {
		var endpoints []string
		for _, k := range slices.Sorted(maps.Keys(g.Endpoints)) {
			endpoints = append(endpoints, fmt.Sprintf("%q=%q", k, g.Endpoints[k]))
		}
		s += fmt.Sprintf(" github{%q %q %q %q %v %q %q %q}", g.Owner, g.Repo, g.AccountID, g.Branch, endpoints, g.CheckedAt.String(), g.Coverage, g.Reason)
	}
	if l := p.Linear; l != nil {
		s += fmt.Sprintf(" linear{%#v %q %q", l.Suggested, l.Coverage, l.Reason)
		if l.Confirmed != nil {
			s += fmt.Sprintf(" %#v", *l.Confirmed)
		}
		s += "}"
	}
	return s
}

// anyText is any string, bytes that are not UTF-8 included.
var anyText = rapid.OneOf(rapid.String(), rapid.Map(rapid.SliceOfN(rapid.Byte(), 0, 6), func(b []byte) string { return string(b) }))

var anyTime = rapid.Custom(func(t *rapid.T) time.Time {
	at := time.Unix(rapid.Int64Range(0, 4e9).Draw(t, "unix"), rapid.Int64Range(0, 999999999).Draw(t, "nanos"))
	switch rapid.IntRange(0, 2).Draw(t, "zone") {
	case 0:
		return at.UTC()
	case 1:
		return at.In(time.FixedZone("CST", 8*3600))
	}
	return time.Time{}
})

func teamGen() *rapid.Generator[LinearTeam] {
	return rapid.Custom(func(t *rapid.T) LinearTeam {
		return LinearTeam{AccountID: anyText.Draw(t, "account"), TeamID: anyText.Draw(t, "team"), Key: anyText.Draw(t, "key"), Name: anyText.Draw(t, "name"), Reason: anyText.Draw(t, "reason")}
	})
}

func projectGen() *rapid.Generator[Project] {
	return rapid.Custom(func(t *rapid.T) Project {
		p := Project{
			ID: anyText.Draw(t, "id"), Name: anyText.Draw(t, "name"), Root: anyText.Draw(t, "root"),
			Builtin: rapid.Bool().Draw(t, "builtin"), Renamed: rapid.Bool().Draw(t, "renamed"),
			FirstSeen: anyTime.Draw(t, "first"), LastSeen: anyTime.Draw(t, "last"),
		}
		// Slices and maps are absent or hold something: JSON's omitempty
		// turning an empty one into none is not what this checks.
		for range rapid.IntRange(0, 3).Draw(t, "remotes") {
			p.Remotes = append(p.Remotes, Remote{Name: anyText.Draw(t, "remote"), URL: anyText.Draw(t, "url")})
		}
		if rapid.Bool().Draw(t, "github") {
			g := &GitHub{Owner: anyText.Draw(t, "owner"), Repo: anyText.Draw(t, "repo"), AccountID: anyText.Draw(t, "account"),
				Branch: anyText.Draw(t, "branch"), CheckedAt: anyTime.Draw(t, "checked"), Coverage: anyText.Draw(t, "coverage"), Reason: anyText.Draw(t, "reason")}
			for range rapid.IntRange(0, 3).Draw(t, "endpoints") {
				if g.Endpoints == nil {
					g.Endpoints = map[string]string{}
				}
				g.Endpoints[anyText.Draw(t, "endpoint")] = anyText.Draw(t, "answer")
			}
			p.GitHub = g
		}
		if rapid.Bool().Draw(t, "linear") {
			l := &Linear{Coverage: anyText.Draw(t, "coverage"), Reason: anyText.Draw(t, "reason")}
			for range rapid.IntRange(0, 3).Draw(t, "suggested") {
				l.Suggested = append(l.Suggested, teamGen().Draw(t, "team"))
			}
			if rapid.Bool().Draw(t, "confirmed") {
				team := teamGen().Draw(t, "confirmed team")
				l.Confirmed = &team
			}
			p.Linear = l
		}
		return p
	})
}
