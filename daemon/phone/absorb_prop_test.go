package phone

import (
	"fmt"
	"strings"
	"testing"

	"pgregory.net/rapid"
)

// Bug 886007b05: a pressable row with no text of its own took the text of
// nodes inside a pressable or editable child (their whole subtree was walked),
// and a scrolling container took its rows' text, so those rows stopped being
// elements. Property: for any node tree, the elements appendWindow makes are
// exactly what a model gives: a plain labelled node goes into the text of its
// nearest interactive ancestor only when that ancestor is pressable with
// nothing to say itself (at most three, in tree order); every other labelled
// or interactive node is an element of its own.
func TestPropAbsorbStopsAtInteractiveChildren(t *testing.T) {
	flagChoices := []int{0, 0, 0, FlagClickable, FlagLongClickable, FlagCheckable, FlagEditable, FlagScrollable, FlagScrollable | FlagClickable}
	rapid.Check(t, func(t *rapid.T) {
		n := rapid.IntRange(1, 14).Draw(t, "n")
		nodes := make([]Node, n)
		for i := range nodes {
			depth := 0
			if i > 0 {
				depth = rapid.IntRange(0, nodes[i-1].D+1).Draw(t, fmt.Sprintf("d%d", i))
			}
			f := rapid.SampledFrom(flagChoices).Draw(t, fmt.Sprintf("f%d", i))
			text := ""
			if rapid.Bool().Draw(t, fmt.Sprintf("labelled%d", i)) {
				text = fmt.Sprintf("t%d", i)
			}
			nodes[i] = Node{D: depth, C: "View", R: fmt.Sprintf("r%d", i), T: text, B: [4]int{0, 0, 10, 10}, F: f | FlagEnabled}
		}

		got := appendWindow(nil, Window{Pkg: "p", Nodes: nodes}, 0, 0, 0)

		// The model.
		interactive := func(i int) bool { return nodes[i].F&interactiveMask != 0 }
		pressable := func(i int) bool {
			return nodes[i].F&(FlagClickable|FlagLongClickable|FlagCheckable) != 0
		}
		nearest := func(j int) int { // nearest interactive ancestor, or -1
			d := nodes[j].D
			for i := j - 1; i >= 0; i-- {
				if nodes[i].D < d {
					if interactive(i) {
						return i
					}
					d = nodes[i].D
				}
			}
			return -1
		}
		absorbed := map[int]bool{}
		texts := map[int][]string{}
		for i := range nodes {
			if !pressable(i) || nodes[i].T != "" {
				continue
			}
			for j := i + 1; j < n && nodes[j].D > nodes[i].D && len(texts[i]) < 3; j++ {
				if !interactive(j) && nodes[j].T != "" && nearest(j) == i {
					texts[i] = append(texts[i], nodes[j].T)
					absorbed[j] = true
				}
			}
		}
		var want []string
		for i := range nodes {
			if absorbed[i] || nodes[i].T == "" && !interactive(i) {
				continue
			}
			text := nodes[i].T
			if pressable(i) && text == "" {
				text = strings.Join(texts[i], " · ")
			}
			want = append(want, nodes[i].R+"="+text)
		}
		var have []string
		for _, c := range got {
			have = append(have, c.el.Res+"="+c.el.Text)
		}
		if strings.Join(have, "\n") != strings.Join(want, "\n") {
			t.Fatalf("elements differ\nhave %q\nwant %q", have, want)
		}
	})
}
