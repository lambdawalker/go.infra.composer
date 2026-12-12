package main

import (
	"strings"
	"testing"
)

func TestDiagnosticTailKeepsOnlyRecentCompleteLines(t *testing.T) {
	var tail diagnosticTail
	first := "credential-" + strings.Repeat("a", diagnosticTailLimit)
	for _, chunk := range []string{first, "\nrecent ", "error\n"} {
		if n, err := tail.Write([]byte(chunk)); n != len(chunk) || err != nil {
			t.Fatalf("write returned %d, %v", n, err)
		}
	}
	if got := tail.String(); got != "[Earlier output omitted]\nrecent error\n" {
		t.Fatalf("unexpected tail: %q", got)
	}
}

func TestProcessLinesEmitWholeLinesAcrossWrites(t *testing.T) {
	var lines []string
	w := processLines{emit: func(line string) { lines = append(lines, line) }}
	for _, chunk := range []string{"to", "ken=value\n", strings.Repeat("x", diagnosticTailLimit+1), "tail\n", "done"} {
		w.Write([]byte(chunk))
	}
	w.flush()
	if got := strings.Join(lines, "|"); got != "token=value|[Long output line omitted]|done" {
		t.Fatal(got)
	}
}
