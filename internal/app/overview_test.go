package app

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

// What stands in the same column must start at the same place.
func TestNewsLinesAreColumns(t *testing.T) {
	m := deskScreen(t, Options{}, 120, 30)
	lines := m.newsLines([][4]string{
		{"3h", "new version", "shop/deployment/web", "image web:2"},
		{"10d", "scaled", "payments/deployment/fraud-check", "image fraud:7\nsecond line"},
	}, m.theme.text, 100)
	if len(lines) != 2 {
		t.Fatalf("got %d lines, want one for each item: %q", len(lines), lines)
	}
	first, second := ansi.Strip(lines[0]), ansi.Strip(lines[1])
	if strings.Index(first, "image") != strings.Index(second, "image") || strings.Index(first, "shop/") != strings.Index(second, "payments/") {
		t.Errorf("the columns don't line up:\n%s\n%s", first, second)
	}
}

func TestOverviewSections(t *testing.T) {
	m := deskScreen(t, Options{}, 120, 40)
	want(t, m, "NEEDS ATTENTION  1 ─", "TOP CPU ─", "TOP MEMORY ─", "RECENT WARNINGS ─", "shop/worker   keeps crashing")
}
