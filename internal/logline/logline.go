// Package logline finds the message in a log line. Every app writes its lines in
// its own way, and most of a line is often JSON around a few useful words.
package logline

import (
	"bytes"
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

// Level is how bad a line is.
type Level int

const (
	Unknown Level = iota
	Debug
	Info
	Warn
	Error
)

func (l Level) String() string { return [...]string{"", "DEBUG", "INFO", "WARN", "ERROR"}[l] }

// Line is a log line, split into what you want to read and the rest.
type Line struct {
	Level   Level
	Message string
	Rest    string // the other fields, as name=value
}

var (
	// "level":"info", level=info, "error_severity":"ERROR"
	levelField = regexp.MustCompile(`(?i)\b(?:level|lvl|severity|levelname|log\.level)\\?"?\s*[:=]\s*\\?"?(\w+)`)
	// Postgres puts its own level inside another line, and that one counts.
	postgresField = regexp.MustCompile(`"error_severity":"(\w+)"`)
	levelWord     = regexp.MustCompile(`\b(TRACE|DEBUG|INFO|NOTICE|WARN|WARNING|ERROR|ERR|FATAL|PANIC|CRITICAL|SEVERE)\b|\[(trace|debug|info|notice|warn|warning|error|err|fatal|panic|critical)\]`)
	googleStart   = regexp.MustCompile(`^([IWEF])\d{4} \d\d:\d\d:\d\d\.\d+\s+\d+ `)
	redisStart    = regexp.MustCompile(`^\d+:[MSCX] \d+ \w{3} \d{4} [\d:.]+ ([#*.-]) `)
	soundsBad     = regexp.MustCompile(`(?i)\b(error|exception|fatal|panic)\b\s*:|^Traceback \(most recent`)

	timeStart  = regexp.MustCompile(`^\[?\d{4}[-/]\d\d[-/]\d\d[T ]\d\d:\d\d:\d\d(?:[.,]\d+)?(?:Z|[+-]\d\d:?\d\d| UTC)?\]?[\s|:,-]*`)
	levelStart = regexp.MustCompile(`^(?:[\[(](?i:trace|debug|info|notice|warn|warning|error|err|fatal|panic|critical)[\])]|(?:TRACE|DEBUG|INFO|NOTICE|WARN|WARNING|ERROR|FATAL|PANIC|CRITICAL)\b)[\s|:-]*`)
	pair       = regexp.MustCompile(`([\w.@-]+)=("(?:[^"\\]|\\.)*"|\S*)`)
)

const levelRoom = 120 // a level further on is probably part of the message

// LevelOf is quick, because it runs on every line that arrives.
func LevelOf(text string) Level {
	if found := postgresField.FindStringSubmatch(text); found != nil {
		return levelNamed(found[1])
	}
	if strings.HasPrefix(text, "{") || strings.Contains(text, "=") {
		if found := levelField.FindStringSubmatch(text); found != nil {
			if level := levelNamed(found[1]); level != Unknown {
				return level
			}
		}
	}
	if found := googleStart.FindStringSubmatch(text); found != nil {
		return map[string]Level{"I": Info, "W": Warn, "E": Error, "F": Error}[found[1]]
	}
	if found := redisStart.FindStringSubmatch(text); found != nil {
		return map[string]Level{"#": Warn, "*": Info, "-": Debug, ".": Debug}[found[1]]
	}
	if found := levelWord.FindStringSubmatch(text[:min(len(text), levelRoom)]); found != nil {
		return levelNamed(found[1] + found[2])
	}
	if soundsBad.MatchString(text) {
		return Error
	}
	return Unknown
}

func levelNamed(name string) Level {
	switch strings.ToLower(name) {
	case "trace", "debug", "debug1", "debug2", "debug3", "debug4", "debug5":
		return Debug
	case "info", "information", "notice", "log", "statement", "detail", "hint":
		return Info
	case "warn", "warning", "wrn":
		return Warn
	case "error", "err", "fatal", "panic", "critical", "crit", "severe", "alert", "emergency", "dpanic":
		return Error
	}
	switch n, err := strconv.Atoi(name); { // Node apps often count: 30 is info
	case err != nil || n < 10:
		return Unknown
	case n >= 50:
		return Error
	case n >= 40:
		return Warn
	case n >= 30:
		return Info
	}
	return Debug
}

// Parse splits a line. The time is left out, because the screen shows it already.
func Parse(text string) Line {
	line := Line{Level: LevelOf(text)}
	if strings.HasPrefix(text, "{") {
		if fields := fieldsOf([]byte(text)); fields != nil {
			line.Message, line.Rest = fromFields(fields)
			return line
		}
	}
	body := text
	for _, start := range []*regexp.Regexp{googleStart, redisStart, timeStart, levelStart, timeStart} {
		body = body[len(start.FindString(body)):]
	}
	if strings.Contains(body, "msg=") {
		if message, rest := fromPairs(body); message != "" {
			line.Message, line.Rest = message, rest
			return line
		}
	}
	line.Message = body
	if strings.TrimSpace(body) == "" {
		line.Message = text
	}
	return line
}

type field struct{ name, value string }

// fieldsOf reads one JSON object and keeps its order. It returns nil if the text is
// something else.
func fieldsOf(text []byte) []field {
	d := json.NewDecoder(bytes.NewReader(text))
	if start, err := d.Token(); err != nil || start != json.Delim('{') {
		return nil
	}
	fields := []field{}
	for d.More() {
		name, err := d.Token()
		if err != nil {
			return nil
		}
		var value json.RawMessage
		if d.Decode(&value) != nil {
			return nil
		}
		fields = append(fields, field{name.(string), string(value)})
	}
	if _, err := d.Token(); err != nil || d.More() {
		return nil
	}
	return fields
}

func isOneOf(name string, names ...string) bool {
	for _, n := range names {
		if strings.EqualFold(name, n) {
			return true
		}
	}
	return false
}

func isKnown(name string) bool {
	return isOneOf(name, "ts", "t", "time", "timestamp", "@timestamp", "datetime", "log_time",
		"level", "lvl", "severity", "levelname", "log.level", "error_severity")
}

func fromFields(fields []field) (message, rest string) {
	// Some programs wrap the line of another one, such as CloudNativePG does.
	for _, f := range fields {
		if f.name == "record" && strings.HasPrefix(f.value, "{") {
			if inner := fieldsOf([]byte(f.value)); inner != nil {
				if message, rest := fromFields(inner); message != "" {
					return message, rest
				}
			}
		}
	}
	at := -1
	for _, name := range []string{"message", "msg", "event", "log", "error", "err"} {
		for i, f := range fields {
			if at < 0 && strings.EqualFold(f.name, name) && strings.HasPrefix(f.value, `"`) && f.value != `""` {
				at = i
			}
		}
	}
	var others []string
	for i, f := range fields {
		if i == at {
			message = plain(f.value)
		} else if !isKnown(f.name) && f.value != "null" && f.value != `""` {
			others = append(others, clean(f.name)+"="+plain(f.value))
		}
	}
	return message, strings.Join(others, " ")
}

// fromPairs reads lines such as: level=info msg="it works" user=5
func fromPairs(text string) (message, rest string) {
	var others []string
	for _, p := range pair.FindAllStringSubmatch(text, -1) {
		switch {
		case isOneOf(p[1], "msg", "message"):
			message = plain(p[2])
		case !isKnown(p[1]):
			others = append(others, p[1]+"="+plain(p[2]))
		}
	}
	return message, strings.Join(others, " ")
}

// plain takes the quotes off a text.
func plain(value string) string {
	var text string
	if strings.HasPrefix(value, `"`) && json.Unmarshal([]byte(value), &text) == nil {
		return clean(text)
	}
	return clean(value)
}

// clean is needed again after taking the quotes off, because "\u001b" becomes a
// real control code then.
func clean(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\n' || r == '\t' || r == '\r':
			return ' '
		case unicode.IsControl(r):
			return -1
		}
		return r
	}, s)
}
