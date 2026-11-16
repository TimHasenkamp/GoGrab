package textutil

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestTruncate(t *testing.T) {
	tests := []struct {
		name string
		in   string
		max  int
		want string
	}{
		{"short ascii untouched", "hello", 10, "hello"},
		{"exact length", "hello", 5, "hello"},
		{"ascii cut", "hello world", 5, "hello"},
		{"does not split ü (2 bytes)", "Müller", 2, "M"},
		{"keeps whole ü", "Müller", 3, "Mü"},
		{"does not split emoji (4 bytes)", "a😀b", 4, "a"},
		{"keeps whole emoji", "a😀b", 5, "a😀"},
		{"zero max", "abc", 0, ""},
		{"negative max", "abc", -1, ""},
		{"invalid utf8 is scrubbed", "ab\xffcd", 10, "abcd"},
		{"empty", "", 5, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Truncate(tt.in, tt.max)
			if got != tt.want {
				t.Fatalf("Truncate(%q, %d) = %q, want %q", tt.in, tt.max, got, tt.want)
			}
			if !utf8.ValidString(got) {
				t.Fatalf("result is not valid UTF-8: %q", got)
			}
			if tt.max >= 0 && len(got) > tt.max {
				t.Fatalf("len %d exceeds max %d", len(got), tt.max)
			}
		})
	}
}

func TestTruncate_LongGermanDescription(t *testing.T) {
	s := strings.Repeat("ä", 150) // 300 bytes
	got := Truncate(s, 200)
	if len(got) != 200 || !utf8.ValidString(got) {
		t.Fatalf("len=%d valid=%v", len(got), utf8.ValidString(got))
	}
}
