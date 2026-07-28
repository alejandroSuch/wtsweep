package main

import "testing"

func TestParseAgeDays(t *testing.T) {
	cases := []struct {
		in   string
		days int
		ok   bool
	}{
		{"", 0, true}, // no filter
		{"30d", 30, true},
		{"2w", 14, true},
		{"1d", 1, true},
		{"6h", 0, false},  // sub-day would silently disable the filter: reject
		{"0d", 0, false},  // zero threshold is meaningless: reject
		{"-5d", 0, false}, // negative: reject
		{"abc", 0, false},
		{"10x", 0, false}, // unknown unit
	}
	for _, c := range cases {
		days, ok := parseAgeDays(c.in)
		if ok != c.ok || days != c.days {
			t.Errorf("parseAgeDays(%q) = (%d,%v), want (%d,%v)", c.in, days, ok, c.days, c.ok)
		}
	}
}
