package core

import (
	"regexp"
	"testing"
)

func TestFilterLogLines(t *testing.T) {
	tests := []struct {
		name          string
		log           string
		pattern       string
		maxLineLength int
		want          string
	}{
		{name: "no filter keeps all lines", log: "a\nb\n", want: "a\nb\n"},
		{name: "last line without newline is kept", log: "a\nb", pattern: "b", want: "b\n"},
		{name: "pattern drops non matching lines", log: "info x\nerror y\ninfo z\n", pattern: "error", want: "error y\n"},
		{name: "cut states removed bytes", log: "abcdefghij\n", maxLineLength: 4, want: "abcd... [6 bytes truncated]\n"},
		{name: "line of exactly max length is not cut", log: "abcd\n", maxLineLength: 4, want: "abcd\n"},
		// "ü" is two bytes, a cut after 2 bytes would split it
		{name: "cut never splits a UTF-8 character", log: "aüb\n", maxLineLength: 2, want: "a... [3 bytes truncated]\n"},
		{name: "pattern matches before the cut", log: "short\nlong line with error at the end\n", pattern: "error", maxLineLength: 4,
			want: "long... [27 bytes truncated]\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var re *regexp.Regexp
			if tt.pattern != "" {
				re = regexp.MustCompile(tt.pattern)
			}
			if got := filterLogLines(tt.log, re, tt.maxLineLength); got != tt.want {
				t.Errorf("filterLogLines() = %q, want %q", got, tt.want)
			}
		})
	}
}
