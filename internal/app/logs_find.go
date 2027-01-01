package app

import (
	"errors"
	"regexp"
	"regexp/syntax"
	"strings"

	"github.com/Mohamedaslam227/uhoh/internal/logstore"
)

// finder looks for the text you typed, or for a regular expression. Both ignore
// upper and lower case.
type finder struct {
	text string         // folded, for a plain text
	re   *regexp.Regexp // or nil
}

func newFinder(query string, regex bool) (finder, error) {
	if !regex || query == "" {
		return finder{text: logstore.Fold(query)}, nil
	}
	re, err := regexp.Compile("(?i)" + query)
	if err != nil {
		var wrong *syntax.Error
		if errors.As(err, &wrong) {
			err = errors.New(wrong.Code.String()) // without our own (?i)
		}
		return finder{}, err
	}
	return finder{re: re}, nil
}

func (f finder) isEmpty() bool { return f.re == nil && f.text == "" }

// in says if a text fits. Everything fits when you look for nothing.
func (f finder) in(text string) bool {
	if f.re != nil {
		return f.re.MatchString(text)
	}
	return strings.Contains(logstore.Fold(text), f.text)
}

// inLine also looks at the pod, so ^ still means the start of the line itself.
func (f finder) inLine(saved string) bool {
	pod, line := splitPod(saved)
	return f.in(line) || pod != "" && f.in(pod)
}

// places lists where the matches start and end. An expression such as x* also
// matches nothing at all, which can't be shown.
func (f finder) places(text string) [][]int {
	var found [][]int
	if f.re != nil {
		for _, place := range f.re.FindAllStringIndex(text, -1) {
			if place[0] < place[1] {
				found = append(found, place)
			}
		}
		return found
	}
	if f.text == "" {
		return nil
	}
	folded := logstore.Fold(text)
	for done := 0; ; {
		i := strings.Index(folded[done:], f.text)
		if i < 0 {
			return found
		}
		found = append(found, []int{done + i, done + i + len(f.text)})
		done += i + len(f.text)
	}
}

// grepFlags are the ones that make grep read the text as we do. Only -P knows
// signs such as \d.
func (v *logView) grepFlags() string {
	switch {
	case !v.regex:
		return "-iF"
	case strings.Contains(v.query, `\`) || strings.Contains(v.query, "(?") || strings.Contains(v.query, "*?") || strings.Contains(v.query, "+?"):
		return "-iP"
	}
	return "-iE"
}
