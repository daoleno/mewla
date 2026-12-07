package classifier

import (
	"strings"

	"github.com/rivo/uniseg"
)

// StripSidePanel removes a panel Claude Code draws to the right of the
// conversation in a wide enough pane (a diff summary such as "Only tests and
// generated files changed"). Its left border is a "│" at one display column on
// every line from the bottom of the pane up; those lines are cut at the border
// and the panel's text goes with it, so a prompt beside it reads as it would
// without it. A pane whose last line has no such border is returned as it is,
// and the walk stops at the first line that runs past the column without one.
// Column 0 is never a border: a long question's "│ " gutter sits there.
func StripSidePanel(pane string) string {
	lines := strings.Split(strings.ReplaceAll(pane, "\r\n", "\n"), "\n")
	bottom := len(lines) - 1
	for bottom >= 0 && strings.TrimSpace(lines[bottom]) == "" {
		bottom--
	}
	if bottom < 0 {
		return pane
	}
	column := sidePanelBorder(lines[bottom])
	if column <= 0 {
		return pane
	}
	for index := bottom; index >= 0; index-- {
		cut, ok := cutAtSidePanel(lines[index], column)
		if !ok {
			break
		}
		lines[index] = cut
	}
	return strings.Join(lines, "\n")
}

// sidePanelBorder is the display column of the leftmost "│" after column 0,
// or -1.
func sidePanelBorder(line string) int {
	column := 0
	state := -1
	for line != "" {
		var cluster string
		cluster, line, _, state = uniseg.FirstGraphemeClusterInString(line, state)
		if cluster == "│" && column > 0 {
			return column
		}
		column += uniseg.StringWidth(cluster)
	}
	return -1
}

// cutAtSidePanel cuts a line at a "│" drawn at the display column. A line
// that ends before the column has nothing beside it and is kept; one that
// runs past it with something else there is not beside a panel.
func cutAtSidePanel(line string, column int) (string, bool) {
	at := 0
	rest := line
	state := -1
	for rest != "" {
		if at == column {
			if strings.HasPrefix(rest, "│") {
				return strings.TrimRight(line[:len(line)-len(rest)], " "), true
			}
			return line, false
		}
		var cluster string
		cluster, rest, _, state = uniseg.FirstGraphemeClusterInString(rest, state)
		at += uniseg.StringWidth(cluster)
		if at > column {
			return line, false // a wide character covers the column
		}
	}
	return line, true
}
