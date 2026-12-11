package config

import (
	"testing"
	"time"
)

func TestParseDurationUnits(t *testing.T) {
	cases := map[string]time.Duration{
		"30m":     30 * time.Minute,
		"3h":      3 * time.Hour,
		"2d":      48 * time.Hour,
		"2 days":  48 * time.Hour,
		"1 day":   24 * time.Hour,
		"4 hours": 4 * time.Hour,
		"45 secs": 45 * time.Second,
		"forever": 0,
		"0":       0,
	}
	for in, want := range cases {
		got, err := ParseDuration(in)
		if err != nil || got != want {
			t.Fatalf("ParseDuration(%q) = %v, %v; want %v", in, got, err, want)
		}
	}
	for _, in := range []string{"-1h", "2 months", "abc"} {
		if _, err := ParseDuration(in); err == nil {
			t.Fatalf("ParseDuration(%q) should fail", in)
		}
	}
}
