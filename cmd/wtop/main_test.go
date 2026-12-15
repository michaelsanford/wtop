package main

import (
	"errors"
	"flag"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/michaelsanford/wtop/internal/ui"
)

func TestParseArgs(t *testing.T) {
	tests := []struct {
		args     []string
		interval time.Duration
		version  bool
		err      string // substring; "" means no error
	}{
		{nil, ui.DefaultInterval, false, ""},
		{[]string{"-version"}, ui.DefaultInterval, true, ""},
		{[]string{"--version"}, ui.DefaultInterval, true, ""},
		{[]string{"-interval", "500ms"}, 500 * time.Millisecond, false, ""},
		{[]string{"--interval=2s"}, 2 * time.Second, false, ""},
		{[]string{"-interval", "10ms"}, 0, false, "below the minimum"},
		{[]string{"-interval", "fast"}, 0, false, "invalid value"},
		{[]string{"-bogus"}, 0, false, "not defined"},
		{[]string{"extra"}, 0, false, "unexpected argument"},
	}
	for _, tc := range tests {
		t.Run(strings.Join(tc.args, " "), func(t *testing.T) {
			o, err := parseArgs(tc.args, io.Discard)
			if tc.err != "" {
				if err == nil || !strings.Contains(err.Error(), tc.err) {
					t.Fatalf("err = %v, want one containing %q", err, tc.err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if o.interval != tc.interval || o.showVersion != tc.version {
				t.Errorf("got %+v, want interval %s version %v", o, tc.interval, tc.version)
			}
		})
	}
}

// -h must not be reported as an error: it prints usage and exits 0.
func TestParseArgs_HelpIsNotAnError(t *testing.T) {
	var out strings.Builder
	for _, a := range []string{"-h", "--help"} {
		out.Reset()
		if _, err := parseArgs([]string{a}, &out); !errors.Is(err, flag.ErrHelp) {
			t.Errorf("%s: err = %v, want flag.ErrHelp", a, err)
		}
		if !strings.Contains(out.String(), "-interval") {
			t.Errorf("%s: usage does not list -interval:\n%s", a, out.String())
		}
	}
}
