package logline

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestAlike(t *testing.T) {
	for text, want := range map[string]string{
		`level=error msg="order 1047 failed: connection refused" user=5`: "order # failed: connection refused",
		`{"level":"warn","msg":"slow answer: 812 ms","trace":"ab12"}`:    "slow answer: # ms",
		`took 1.25s`:                                    "took #",
		`dial tcp 10.0.3.17:5432: refused`:              "dial tcp #: refused",
		`job 1b4e28ba-2fa1-11d2-883f-b9a761bde3fb done`: "job # done",
		`trace abcdef12 and 7f9c2e1d`:                   "trace # and #",
		`from 2026-12-29T15:46:46.5+01:00 until now`:    "from # until now",
		`worker12 joined worker3`:                       "worker# joined worker#",
		`pod web-7f9c8d6b5-xk2zp was killed`:            "pod web-# was killed",
		`no numbers at all`:                             "no numbers at all",
		`größe 12 für café7`:                            "größe # für café#",
		`192.0.2.7 - "GET /products/12 HTTP/1.1" 502 9`: `# - "GET /products/# HTTP/#" 502 #`,
		`192.0.2.7 - "GET /products/99 HTTP/1.1" 200 7`: `# - "GET /products/# HTTP/#" 200 #`,
		``:    "",
		`12:`: "#:",
	} {
		if _, got := Alike(text); got != want {
			t.Errorf("%s:\n got %s\nwant %s", text, got, want)
		}
	}
	if level, _ := Alike(`level=error msg="a"`); level != Error {
		t.Errorf("the level is %v", level)
	}
}

func TestAlikeKeepsLongLinesShort(t *testing.T) {
	_, got := Alike(strings.Repeat("é", 1000))
	if len(got) > alikeRoom || !utf8.ValidString(got) {
		t.Errorf("%d bytes, valid: %v", len(got), utf8.ValidString(got))
	}
}
