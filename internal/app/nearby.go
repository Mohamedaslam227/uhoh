package app

// span is a range of line numbers. from is included, to is not.
type span struct{ from, to int }

// nearby returns the lines to show for some matches: each match with a number of
// lines around it. Spans that touch or overlap become one, so no line is shown
// twice. Only the lines from first up to (not including) next exist.
//
// The matches are sorted, oldest first.
func nearby(matches []int, around, first, next int) []span {
	var spans []span
	for _, match := range matches {
		s := span{max(first, match-around), min(next, match+around+1)}
		if n := len(spans); n > 0 && s.from <= spans[n-1].to {
			spans[n-1].to = s.to
			continue
		}
		spans = append(spans, s)
	}
	return spans
}
