package main

import (
	"reflect"
	"testing"
)

func TestNormalizeReportedAgents(t *testing.T) {
	got := normalizeReportedAgents([]string{" superwagie,claude ", "claude", "", "codex,superwagie"})
	want := []string{"superwagie", "claude", "codex"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("normalizeReportedAgents = %v, want %v", got, want)
	}
	if got := normalizeReportedAgents(nil); len(got) != 0 {
		t.Fatalf("empty input = %v", got)
	}
}
