package theme

import (
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// Every built-in theme must be complete and readable.
func TestBuiltInThemes(t *testing.T) {
	themes, err := All("")
	if err != nil {
		t.Fatal(err)
	}
	if Named(themes, "does not exist").Name != Standard {
		t.Errorf("the standard theme %q is missing", Standard)
	}
	for _, theme := range themes {
		for part, p := range map[string]Palette{"#1e1e1e": theme.Dark, "#ffffff": theme.Light} {
			for name, c := range p.Colours() {
				if name == "selected" || name == "on_badge" { // these are not text on the background
					continue
				}
				if got := contrast(c, part); got < 3 {
					t.Errorf("%s: %s %s is hard to read on %s (contrast %.1f, needs 3)", theme.Name, name, c, part, got)
				}
			}
			for name, c := range map[string]string{"accent": p.Accent, "bad": p.Bad, "good": p.Good, "warning": p.Warning} {
				if got := contrast(p.OnBadge, c); got < 3 {
					t.Errorf("%s: on_badge is hard to read on %s (contrast %.1f, needs 3)", theme.Name, name, got)
				}
			}
		}
	}
}

func TestOwnThemes(t *testing.T) {
	folder := t.TempDir()
	good, err := os.ReadFile("themes/nord.yaml")
	if err != nil {
		t.Fatal(err)
	}
	write := func(name, text string) {
		if err := os.WriteFile(filepath.Join(folder, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("mine.yaml", strings.ReplaceAll(string(good), "#88c0d0", "#123456"))
	write("typo.yaml", strings.ReplaceAll(string(good), "accent:", "acent:"))
	write("colour.yaml", strings.ReplaceAll(string(good), "#88c0d0", "blue"))
	themes, err := All(folder)
	if err == nil || !strings.Contains(err.Error(), "typo.yaml") || !strings.Contains(err.Error(), "colour.yaml") {
		t.Errorf("a broken file must be explained, got %v", err)
	}
	if got := Named(themes, "mine").Dark.Accent; got != "#123456" {
		t.Errorf("own theme has accent %q", got)
	}
	if _, err := All(filepath.Join(folder, "missing")); err != nil {
		t.Errorf("a missing folder is normal: %v", err)
	}
}

// contrast is the number that web accessibility rules use, from 1 to 21.
func contrast(a, b string) float64 {
	x, y := brightness(a), brightness(b)
	return (max(x, y) + 0.05) / (min(x, y) + 0.05)
}

func brightness(c string) float64 {
	part := func(from int) float64 {
		n, _ := strconv.ParseUint(c[from:from+2], 16, 8)
		v := float64(n) / 255
		if v <= 0.04045 {
			return v / 12.92
		}
		return math.Pow((v+0.055)/1.055, 2.4)
	}
	return 0.2126*part(1) + 0.7152*part(3) + 0.0722*part(5)
}
