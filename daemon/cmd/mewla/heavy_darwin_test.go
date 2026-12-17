//go:build darwin

package main

import "testing"

func TestParsePSTime(t *testing.T) {
	for text, want := range map[string]float64{"0:01.50": 1.5, "12:03.25": 723.25, "1:02:03": 3723, "1-00:00:10": 86410} {
		if got := parsePSTime(text); got != want {
			t.Errorf("%s: %v, want %v", text, got, want)
		}
	}
}
