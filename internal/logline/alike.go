package logline

import (
	"regexp"
	"strings"
)

const (
	alikeRoom = 300 // the start of a line says what it is about
	changes   = "#" // stands for a part that is different in each line
)

var uuid = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}`)

// Alike gives lines that say the same thing the same text: "order 7 failed" and
// "order 12 failed" both become "order # failed". Only numbers and ids are
// replaced. A name is kept, because it may be what matters.
func Alike(text string) (Level, string) {
	line := Parse(text)
	if line.Message != "" {
		text = line.Message
	}
	if len(text) > alikeRoom {
		text = strings.ToValidUTF8(text[:alikeRoom], "")
	}

	var b strings.Builder
	for i := 0; i < len(text); {
		if !isWordByte(text[i]) {
			b.WriteByte(text[i])
			i++
			continue
		}
		end := wordEnd(text, i)
		switch word := text[i:end]; {
		case uuid.MatchString(text[i:min(len(text), i+36)]):
			end = i + 36
			b.WriteString(changes)
		case !strings.ContainsAny(word, "0123456789"), isStatus(text, i, end):
			b.WriteString(word)
			i = end
			continue
		default:
			b.WriteString(withoutNumber(word))
		}
		// A time, an address or a version has more numbers right behind this one.
		for end+1 < len(text) && strings.IndexByte(".:-,+", text[end]) >= 0 {
			next := wordEnd(text, end+1)
			if !strings.ContainsAny(text[end+1:next], "0123456789") {
				break
			}
			end = next
		}
		i = end
	}
	return line.Level, strings.TrimSpace(b.String())
}

func isWordByte(c byte) bool {
	return '0' <= c && c <= '9' || 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || c >= 0x80
}

func wordEnd(text string, i int) int {
	for i < len(text) && isWordByte(text[i]) {
		i++
	}
	return i
}

// isStatus finds the answer in the line of a web server: "GET / HTTP/1.1" 502.
// Without it, pages that work and pages that fail would look the same.
func isStatus(text string, from, to int) bool {
	return to-from == 3 && '1' <= text[from] && text[from] <= '5' && strings.HasSuffix(text[:from], `" `)
}

// withoutNumber keeps the name in "worker12". An id such as 7f9c2e has no name.
func withoutNumber(word string) string {
	name := strings.TrimRight(word, "0123456789")
	isID := len(word) >= 6 && strings.Trim(word, "0123456789abcdefABCDEF") == ""
	if isID || strings.ContainsAny(name, "0123456789") {
		return changes
	}
	return name + changes
}
