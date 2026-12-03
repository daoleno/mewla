package connections

import (
	"fmt"
	"testing"

	"pgregory.net/rapid"
)

// Bug 4eb1efb05: a tool that changed and then changed back to the definition
// the person had allowed stayed waiting for a confirmation. Property: over any
// sequence of tool lists a service sends and of the person allowing tools,
// after each list: a tool whose definition is the one allowed never waits; a
// new tool, or one allowed or waiting that changes to a definition not
// allowed, waits with that definition; and only present tools wait, each with
// its current definition.
func TestPropSyncToolsWaitsOnlyForUnallowedDefinitions(t *testing.T) {
	names := []string{"a", "b", "c"}
	rapid.Check(t, func(t *rapid.T) {
		r := &record{}
		steps := rapid.IntRange(1, 12).Draw(t, "steps")
		for step := 0; step < steps; step++ {
			if step > 0 && rapid.Bool().Draw(t, fmt.Sprintf("allow%d", step)) {
				// The person allows one tool as it is now.
				if len(r.Account.Tools) > 0 {
					tool := rapid.SampledFrom(r.Account.Tools).Draw(t, fmt.Sprintf("allowed%d", step))
					if r.Grants == nil {
						r.Grants = map[string]string{}
					}
					r.Grants[tool.Name] = fingerprint(tool)
					delete(r.Updates, tool.Name)
				}
				continue
			}
			var current []Tool
			for _, name := range names {
				version := rapid.IntRange(-1, 2).Draw(t, fmt.Sprintf("%s@%d", name, step))
				if version >= 0 {
					current = append(current, Tool{Name: name, Description: fmt.Sprintf("%s v%d", name, version)})
				}
			}
			before := map[string]string{}
			for _, tool := range r.Account.Tools {
				before[tool.Name] = fingerprint(tool)
			}
			grants := map[string]string{}
			for k, v := range r.Grants {
				grants[k] = v
			}
			waitingBefore := map[string]bool{}
			for k := range r.Updates {
				waitingBefore[k] = true
			}

			syncTools(r, current)

			present := map[string]string{}
			for _, tool := range current {
				fp := fingerprint(tool)
				present[tool.Name] = fp
				waiting, isWaiting := r.Updates[tool.Name]
				old, existed := before[tool.Name]
				switch {
				case grants[tool.Name] == fp && isWaiting:
					t.Fatalf("step %d: %q is back to the allowed definition but waits", step, tool.Name)
				case grants[tool.Name] != fp && !existed && !isWaiting:
					t.Fatalf("step %d: new tool %q does not wait", step, tool.Name)
				case grants[tool.Name] != fp && existed && old != fp && (grants[tool.Name] == old || waitingBefore[tool.Name]) && !isWaiting:
					t.Fatalf("step %d: %q changed from an allowed or waiting definition but does not wait", step, tool.Name)
				case isWaiting && waiting != fp:
					t.Fatalf("step %d: %q waits with a definition it no longer has", step, tool.Name)
				}
			}
			for name := range r.Updates {
				if _, ok := present[name]; !ok {
					t.Fatalf("step %d: %q waits but the service no longer offers it", step, name)
				}
			}
		}
	})
}
