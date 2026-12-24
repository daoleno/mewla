package agentupkeep

import (
	"regexp"
	"strconv"
	"strings"
)

var stableVersionRe = regexp.MustCompile(`^v?(\d+)\.(\d+)\.(\d+)$`)

// newer reports whether version a is a later stable release than b. A
// prerelease or a build of the person's own is neither older nor newer than
// anything: it is left alone.
func newer(a, b string) bool {
	left, right := stableVersionRe.FindStringSubmatch(strings.TrimSpace(a)), stableVersionRe.FindStringSubmatch(strings.TrimSpace(b))
	if left == nil || right == nil {
		return false
	}
	for i := 1; i <= 3; i++ {
		x, _ := strconv.Atoi(left[i])
		y, _ := strconv.Atoi(right[i])
		if x != y {
			return x > y
		}
	}
	return false
}

func stable(version string) bool { return stableVersionRe.MatchString(version) }
