package customdomain

import "testing"

func TestZoneNamesRespectDNSLabelBoundariesAndNormalization(t *testing.T) {
	for _, tc := range []struct {
		zone, base string
		want       bool
	}{
		{"EXAMPLE.COM.", "demo.Test.Example.COM.", true}, {"example.com", "example.com", true},
		{"example.com", "notexample.com", false}, {"example.com", "example.com.attacker.test", false},
		{"test.example.com", "example.com", false}, {"", "example.com", false},
	} {
		if got := zoneContains(tc.zone, tc.base); got != tc.want {
			t.Fatalf("zoneContains(%q,%q)=%t", tc.zone, tc.base, got)
		}
	}
}
