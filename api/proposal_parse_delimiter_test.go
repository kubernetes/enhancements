package api

import (
	"strings"
	"testing"
)

func TestKEPHandlerParseIgnoresInlineTripleDashes(t *testing.T) {
	input := strings.Join([]string{
		"---",
		"title: Example KEP --- With Dashes",
		"kep-number: 1234",
		"authors:",
		"  - '@example'",
		"owning-sig: sig-architecture",
		"status: provisional",
		"creation-date: 2026-01-01",
		"reviewers:",
		"  - '@rev'",
		"approvers:",
		"  - '@app'",
		"---",
		"",
		"| col1 | col2 |",
		"| --- | --- |",
		"| a | b |",
		"",
	}, "\n")

	h := &KEPHandler{}
	p, err := h.Parse(strings.NewReader(input))
	if err != nil {
		t.Fatalf("Parse failed on inline triple-dashes: %v", err)
	}
	if p.Title != "Example KEP --- With Dashes" {
		t.Fatalf("unexpected title: %q", p.Title)
	}
	if !strings.Contains(p.Contents, "| --- | --- |") {
		t.Fatalf("expected markdown table separator to be preserved in Contents, got %q", p.Contents)
	}
}
