package friends

import (
	"testing"
	"time"
)

func TestSolarTermsFallOnTheirRealDays(t *testing.T) {
	want := map[string]string{
		"2026-12-07": "大雪", "2026-12-22": "冬至", "2027-01-05": "小寒", "2027-01-20": "大寒", "2027-02-04": "立春",
		"2027-03-21": "春分", "2027-06-21": "夏至", "2027-09-23": "秋分", "2025-02-03": "立春", "2025-12-21": "冬至",
	}
	for day, term := range want {
		at, _ := time.Parse("2006-01-02", day)
		if got := SolarTerm(at); got != term {
			t.Errorf("%s = %q, want %q", day, got, term)
		}
	}
	// A year has each of them once, and no other day has one.
	seen := map[string]int{}
	for at := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC); at.Year() == 2027; at = at.AddDate(0, 0, 1) {
		if term := SolarTerm(at); term != "" {
			seen[term]++
		}
	}
	if len(seen) != 24 {
		t.Fatalf("%d terms in 2027: %v", len(seen), seen)
	}
	for term, n := range seen {
		if n != 1 {
			t.Errorf("%s falls on %d days", term, n)
		}
	}
}
