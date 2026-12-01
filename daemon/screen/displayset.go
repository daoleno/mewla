package screen

// sameDisplays says whether two lists of displays are the same displays, each as it was, in any order.
func sameDisplays[T comparable](a, b []T) bool {
	if len(a) != len(b) {
		return false
	}
	left := make(map[T]int, len(a))
	for _, d := range a {
		left[d]++
	}
	for _, d := range b {
		if left[d] == 0 {
			return false
		}
		left[d]--
	}
	return true
}
