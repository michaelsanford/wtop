package collector

import (
	"testing"
	"unicode/utf8"
)

func TestCleanName(t *testing.T) {
	tests := []struct {
		name, in, want string
	}{
		{"plain", "explorer.exe", "explorer.exe"},
		{"unicode kept", "日本語.exe", "日本語.exe"},
		{"empty", "", ""},
		{"CSI clear screen", "a\x1b[2Jb.exe", "a\uFFFD[2Jb.exe"},
		{"OSC title", "\x1b]0;pwned\x07x", "\uFFFD]0;pwned\uFFFDx"},
		{"newline", "a\nb", "a\uFFFDb"},
		{"DEL", "a\x7fb", "a\uFFFDb"},
		{"8-bit CSI", "a\u009b2Jb", "a\uFFFD2Jb"},
		{"RLO spoof", "evil\u202eexe.txt", "evil\uFFFDexe.txt"},
		{"isolates", "\u2066a\u2069", "\uFFFDa\uFFFD"},
		{"invalid UTF-8", "a\xffb", "a\uFFFDb"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := cleanName(tc.in); got != tc.want {
				t.Errorf("cleanName(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

// A clean name is the hot path — every process, every tick on the fallback, and
// once per process lifetime on the native path — and must not allocate.
func TestCleanName_CleanInputDoesNotAllocate(t *testing.T) {
	s := "msedgewebview2.exe"
	if n := testing.AllocsPerRun(100, func() { _ = cleanName(s) }); n != 0 {
		t.Errorf("cleanName on clean input: %v allocs, want 0", n)
	}
}

func FuzzCleanName(f *testing.F) {
	for _, s := range []string{"a.exe", "a\x1b[31mb", "\u202e", "\xff\xfe", "\u009b"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		out := cleanName(s)
		if !utf8.ValidString(out) {
			t.Fatalf("cleanName(%q) = %q: invalid UTF-8", s, out)
		}
		for _, r := range out {
			if r != utf8.RuneError && unsafeRune(r) {
				t.Fatalf("cleanName(%q) = %q: kept unsafe rune %U", s, out, r)
			}
		}
		if again := cleanName(out); again != out {
			t.Fatalf("cleanName not idempotent: %q -> %q", out, again)
		}
		if firstUnsafe(s) < 0 && out != s {
			t.Fatalf("clean input %q changed to %q", s, out)
		}
	})
}
