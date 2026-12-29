// Package theme holds the colours. Each theme is one YAML file, so adding one needs
// no Go. How the screen is arranged is a layout, which is in internal/app.
package theme

import (
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"sigs.k8s.io/yaml"
)

// Standard is used when you didn't choose one.
const Standard = "catppuccin"

// Theme is one file. Its name is the file's name.
type Theme struct {
	Name  string  `json:"-"`
	Dark  Palette `json:"dark"`
	Light Palette `json:"light"`
}

// Palette is a set of colours, such as "#89b4fa".
type Palette struct {
	Accent   string `json:"accent"`
	Muted    string `json:"muted"`
	Selected string `json:"selected"` // background of the highlighted row
	OnBadge  string `json:"on_badge"` // text on a coloured background

	// These are only used for health.
	Bad      string `json:"bad"`
	Warning  string `json:"warning"`
	Changing string `json:"changing"`
	Good     string `json:"good"`

	Names []string `json:"names"` // to tell pods and database types apart
}

//go:embed themes/*.yaml
var builtIn embed.FS

// All returns the built-in themes and the user's own, sorted by name. The user's own
// win when the names are equal. A broken file gives an error, but the other themes
// still work. The folder may be empty or missing.
func All(folder string) ([]Theme, error) {
	files, err := fs.Sub(builtIn, "themes")
	if err != nil {
		return nil, err
	}
	themes, problems := readAll(files)
	if folder != "" {
		own, err := readAll(os.DirFS(folder))
		problems = errors.Join(problems, err)
		for _, t := range own {
			themes = slices.DeleteFunc(themes, func(o Theme) bool { return o.Name == t.Name })
			themes = append(themes, t)
		}
	}
	slices.SortFunc(themes, func(a, b Theme) int { return strings.Compare(a.Name, b.Name) })
	return themes, problems
}

// Named finds a theme, or else the standard one.
func Named(themes []Theme, name string) Theme {
	for _, want := range []string{name, Standard} {
		if i := slices.IndexFunc(themes, func(t Theme) bool { return t.Name == want }); i >= 0 {
			return themes[i]
		}
	}
	return Theme{}
}

func readAll(files fs.FS) (themes []Theme, problems error) {
	names, err := fs.Glob(files, "*.yaml")
	if err != nil {
		return nil, err
	}
	for _, name := range names {
		data, err := fs.ReadFile(files, name)
		if err != nil {
			problems = errors.Join(problems, err)
			continue
		}
		t := Theme{Name: strings.TrimSuffix(filepath.Base(name), ".yaml")}
		if err := yaml.UnmarshalStrict(data, &t); err != nil {
			problems = errors.Join(problems, fmt.Errorf("theme %s: %w", name, err))
			continue
		}
		if err := errors.Join(t.Dark.check("dark"), t.Light.check("light")); err != nil {
			problems = errors.Join(problems, fmt.Errorf("theme %s: %w", name, err))
			continue
		}
		themes = append(themes, t)
	}
	return themes, problems
}

var colour = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

// Colours lists every colour with its name in the file.
func (p Palette) Colours() map[string]string {
	all := map[string]string{
		"accent": p.Accent, "muted": p.Muted, "selected": p.Selected, "on_badge": p.OnBadge,
		"bad": p.Bad, "warning": p.Warning, "changing": p.Changing, "good": p.Good,
	}
	for i, c := range p.Names {
		all[fmt.Sprintf("names[%d]", i)] = c
	}
	return all
}

func (p Palette) check(part string) (problems error) {
	if len(p.Names) == 0 {
		problems = fmt.Errorf("%s: names needs at least one colour", part)
	}
	for name, value := range p.Colours() {
		if !colour.MatchString(value) {
			problems = errors.Join(problems, fmt.Errorf("%s: %s is %q, but must look like \"#89b4fa\"", part, name, value))
		}
	}
	return problems
}
