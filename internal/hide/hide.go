// Package hide takes out what looks like a password, a key or an e-mail address,
// before a text leaves this computer. It can't know every secret, so a person must
// still read the text. When in doubt, it hides too much.
package hide

import (
	"regexp"
	"strings"
	"unicode"
)

// Mark stands where something was.
const Mark = "[hidden]"

// A key has fewer lines than this. Without an end, we must not hide all that follows.
const mostKeyLines = 100

const names = `(?:pass(?:word|wd|phrase|code)|\bpass\b|_pass\b|pwd|secret|token|api[_-]?key|access[_-]?key|private[_-]?key|signing[_-]?key|encryption[_-]?key|credential|authorization|\bauth\b|\bdsn\b|signature)`

var (
	privateKey = regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY-----.*`)
	cookie     = regexp.MustCompile(`(?i)(\b(?:set-)?cookie\\?["']?\s*[:=]\s*).+`)
	// postgres://user:password@host. To the last @, because a password can have one too.
	address = regexp.MustCompile(`([A-Za-z][A-Za-z0-9+.-]*://[^\s:/@"']*:)[^\s"']+@`)
	scheme  = regexp.MustCompile(`(?i)\b(bearer|basic|digest|apikey)(\s+)([A-Za-z0-9._~+/=-]{6,})`)
	// password=x, "password": "x", PASSWORD: 'x' and --password x
	named = regexp.MustCompile(`(?i)([\w.-]*` + names + `[\w.-]*\\?["']?\s*(?:[:=]|=>)\s*|--?[\w-]*` + names + `[\w-]*\s+)` +
		`(\\"[^"\\]*\\"|"(?:[^"\\]|\\.)*"?|'[^']*'?|[^\s,;&}\])"']+)`)
	// The start of keys that are easy to know.
	known = regexp.MustCompile(`\b(?:(?:AKIA|ASIA)[A-Z0-9]{16}|gh[pousr]_\w{20,}|github_pat_\w{20,}|glpat-[\w-]{16,}|xox[abeoprs]-[\w-]{10,}|` +
		`sk[-_][\w-]{16,}|[rp]k_(?:live|test)_\w{10,}|AIza[\w-]{30,}|npm_\w{30,}|dop_v1_\w{30,}|hvs\.[\w-]{20,}|eyJ[\w-]{8,}\.[\w-]+(?:\.[\w-]*)?)`)
	email  = regexp.MustCompile(`[A-Za-z0-9._%+-]+@[A-Za-z0-9-]+(?:\.[A-Za-z0-9-]+)*\.[A-Za-z]{2,}`)
	long   = regexp.MustCompile(`(?:sha256:)?[A-Za-z0-9+/_-]{24,}={0,2}`)
	onlyID = regexp.MustCompile(`^(?:[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})$`)
	hex    = regexp.MustCompile(`^(?:[0-9a-f]{32,}|[0-9A-F]{32,})$`)
)

// Secrets returns the text without them, and how many there were.
func Secrets(text string) (string, int) {
	lines, inKey, keyLines := strings.Split(text, "\n"), false, 0
	for i, line := range lines {
		// A private key goes on over many lines.
		switch {
		case inKey && keyLines < mostKeyLines:
			keyLines++
			inKey = !strings.Contains(line, "-----END")
			lines[i] = Mark
			continue
		case strings.Contains(line, "PRIVATE KEY-----") && strings.Contains(line, "-----BEGIN"):
			inKey, keyLines = !strings.Contains(line, "-----END"), 0
			line = privateKey.ReplaceAllString(line, Mark)
		}
		lines[i] = inLine(line)
	}
	text = strings.Join(lines, "\n")
	return text, strings.Count(text, Mark)
}

func inLine(line string) string {
	line = cookie.ReplaceAllString(line, "${1}"+Mark)
	line = address.ReplaceAllString(line, "${1}"+Mark+"@")
	line = scheme.ReplaceAllStringFunc(line, func(found string) string {
		p := scheme.FindStringSubmatch(found)
		if !looksRandom(p[3], 1) { // such as "basic settings"
			return found
		}
		return p[1] + p[2] + Mark
	})
	line = named.ReplaceAllStringFunc(line, func(found string) string {
		p := named.FindStringSubmatch(found)
		// "Authorization: Bearer [hidden]" says more than "Authorization: [hidden] [hidden]".
		if word := strings.ToLower(p[2]); word == "bearer" || word == "basic" || word == "digest" || strings.HasPrefix(p[2], Mark[:7]) {
			return found
		}
		for _, quote := range []string{`\"`, `"`, `'`} {
			if strings.HasPrefix(p[2], quote) {
				return p[1] + quote + Mark + quote
			}
		}
		return p[1] + Mark
	})
	line = known.ReplaceAllString(line, Mark)
	line = email.ReplaceAllString(line, Mark)
	return long.ReplaceAllStringFunc(line, func(word string) string {
		switch {
		case strings.HasPrefix(word, "sha256:"), onlyID.MatchString(word):
			return word // the version of an image, or an id to search for
		case hex.MatchString(word), strings.Count(word, "/") <= len(word)/16 && looksRandom(word, 3):
			return Mark
		}
		return word
	})
}

// looksRandom is true for a mix of letters and numbers that is no normal word. It
// counts the kinds: small letters, capitals and numbers.
func looksRandom(word string, kinds int) bool {
	lower, upper, digit := 0, 0, 0
	for i, r := range word {
		switch {
		case unicode.IsLower(r):
			lower = 1
		case unicode.IsUpper(r) && i > 0: // not "Settings"
			upper = 1
		case unicode.IsDigit(r):
			digit = 1
		}
	}
	return upper+digit > 0 && lower+upper+digit >= kinds
}
