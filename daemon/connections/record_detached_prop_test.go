package connections

import (
	"fmt"
	"reflect"
	"testing"

	"pgregory.net/rapid"
)

// propRecordShape is what a generated record is built from, so the same
// record can be built twice: once to work on, once to compare with.
type propRecordShape struct {
	grants, updates map[string]string
	aliases         []string
	spec            string
	cli             bool
	configs         []string
	oauth           bool
}

func (s propRecordShape) build() *record {
	r := &record{Account: Account{ID: "acct", Integration: "mcp", Name: "n"}}
	if s.grants != nil {
		r.Grants = map[string]string{}
		for k, v := range s.grants {
			r.Grants[k] = v
		}
	}
	if s.updates != nil {
		r.Updates = map[string]string{}
		for k, v := range s.updates {
			r.Updates[k] = v
		}
	}
	r.Aliases = append([]string(nil), s.aliases...)
	if s.spec != "" {
		r.Spec = []byte(s.spec)
	}
	if s.cli {
		r.CLI = &cloudAccount{Profile: "p", Configurations: append([]string(nil), s.configs...)}
	}
	if s.oauth {
		r.OAuth = &oauthAccount{ClientID: "client", Issuer: "https://issuer.example"}
	}
	return r
}

// propMutate changes one map, slice or pointee inside r, as a caller working
// on its copy outside the lock might.
func propMutate(t *rapid.T, r *record, label string) {
	switch rapid.IntRange(0, 7).Draw(t, label) {
	case 0:
		if r.Grants != nil {
			r.Grants["tool-new"] = "fp-new"
		}
	case 1:
		for k := range r.Grants {
			delete(r.Grants, k)
			break
		}
	case 2:
		if r.Updates != nil {
			r.Updates["tool-new"] = "fp-new"
		}
	case 3:
		for k := range r.Updates {
			r.Updates[k] = "changed"
			break
		}
	case 4:
		if len(r.Aliases) > 0 {
			r.Aliases[0] = "changed"
		}
	case 5:
		if len(r.Spec) > 0 {
			r.Spec[0] = 'X'
		}
	case 6:
		if r.CLI != nil {
			r.CLI.Profile = "changed"
			if len(r.CLI.Configurations) > 0 {
				r.CLI.Configurations[0] = "changed"
			}
		}
	case 7:
		if r.OAuth != nil {
			r.OAuth.ClientID = "changed"
		}
	}
}

// Bug e4ca702c5: the copies of a record taken for calls made outside the
// manager lock shared Grants, Updates and pointers with the live record, so a
// write to the live record raced the copy (CI panic encoding a Grants map).
// Property: for any record, nothing done to a detached copy's maps, slices
// or pointees changes the record, and nothing done to the record changes the
// copy.
func TestPropDetachedRecordSharesNothing(t *testing.T) {
	key := rapid.StringMatching(`tool-[a-z]{1,3}`)
	rapid.Check(t, func(t *rapid.T) {
		var shape propRecordShape
		if rapid.Bool().Draw(t, "grants") {
			shape.grants = rapid.MapOfN(key, rapid.StringMatching(`fp-[0-9]{1,3}`), 1, 4).Draw(t, "grantMap")
		}
		if rapid.Bool().Draw(t, "updates") {
			shape.updates = rapid.MapOfN(key, rapid.StringMatching(`fp-[0-9]{1,3}`), 1, 4).Draw(t, "updateMap")
		}
		shape.aliases = rapid.SliceOfN(rapid.StringMatching(`id-[a-z]{1,4}`), 0, 3).Draw(t, "aliases")
		if rapid.Bool().Draw(t, "spec") {
			shape.spec = fmt.Sprintf(`{"k":%d}`, rapid.IntRange(0, 99).Draw(t, "specValue"))
		}
		shape.cli = rapid.Bool().Draw(t, "cli")
		shape.configs = rapid.SliceOfN(rapid.StringMatching(`cfg-[a-z]{1,3}`), 0, 3).Draw(t, "configs")
		shape.oauth = rapid.Bool().Draw(t, "oauth")
		ops := rapid.IntRange(1, 5).Draw(t, "ops")

		// The copy changes: the record does not.
		live, want := shape.build(), shape.build()
		copied := live.detached()
		for i := 0; i < ops; i++ {
			propMutate(t, &copied, fmt.Sprintf("copyOp%d", i))
		}
		if !reflect.DeepEqual(live, want) {
			t.Fatalf("changing the copy changed the record:\n got  %+v\n want %+v", live, want)
		}

		// The record changes: the copy does not.
		live = shape.build()
		copied = live.detached()
		wantCopy := *shape.build()
		for i := 0; i < ops; i++ {
			propMutate(t, live, fmt.Sprintf("liveOp%d", i))
		}
		if !reflect.DeepEqual(copied, wantCopy) {
			t.Fatalf("changing the record changed the copy:\n got  %+v\n want %+v", copied, wantCopy)
		}
	})
}
