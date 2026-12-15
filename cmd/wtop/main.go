package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/michaelsanford/wtop/internal/collector"
	"github.com/michaelsanford/wtop/internal/ui"
	"github.com/michaelsanford/wtop/internal/version"
)

// Embed the Windows VERSIONINFO block and application manifest from
// winres/winres.json.  The generated rsrc_windows_<arch>.syso files are
// gitignored and picked up implicitly by `go build` via their GOARCH filename
// suffix; releases regenerate them with the tag's version numbers.  A binary
// built without running this carries no resource block, which is one of the
// signals that got v1.2.1 flagged by Defender's ML heuristics (see #20).
//
//go:generate go run github.com/tc-hib/go-winres@v0.3.3 make --arch amd64,arm64 --out rsrc

// options is what the command line selects.
type options struct {
	interval    time.Duration
	showVersion bool
}

// parseArgs parses the command line.  It is separate from main so the flag
// handling can be tested without starting the TUI.  -h and --help are handled
// by the flag package and reported as flag.ErrHelp; the flag package accepts
// either one or two leading dashes for every flag.
func parseArgs(args []string, out io.Writer) (options, error) {
	var o options
	fs := flag.NewFlagSet("wtop", flag.ContinueOnError)
	fs.SetOutput(out)
	fs.DurationVar(&o.interval, "interval", ui.DefaultInterval,
		fmt.Sprintf("refresh interval, e.g. 500ms or 2s (minimum %s)", ui.MinInterval))
	fs.BoolVar(&o.showVersion, "version", false, "print the version and exit")
	fs.Usage = func() {
		_, _ = fmt.Fprintf(fs.Output(), "wtop %s: a terminal system monitor for Windows\n\nUsage:\n  wtop [flags]\n\nFlags:\n", version.Version)
		fs.PrintDefaults()
		_, _ = fmt.Fprintln(fs.Output(), "\nPress h inside wtop for the key reference.")
	}
	// The flag package reports its own parse errors to out; report ours the same
	// way, so the caller only has to pick an exit code.
	fail := func(format string, a ...any) (options, error) {
		err := fmt.Errorf(format, a...)
		_, _ = fmt.Fprintf(out, "wtop: %v\n", err)
		return o, err
	}
	if err := fs.Parse(args); err != nil {
		return o, err
	}
	if fs.NArg() > 0 {
		return fail("unexpected argument %q (see wtop -h)", fs.Arg(0))
	}
	if o.interval < ui.MinInterval {
		return fail("-interval %s is below the minimum of %s", o.interval, ui.MinInterval)
	}
	return o, nil
}

func main() {
	opts, err := parseArgs(os.Args[1:], os.Stderr)
	switch {
	case errors.Is(err, flag.ErrHelp):
		return
	case err != nil:
		os.Exit(2) // parseArgs has already said why
	}
	if opts.showVersion {
		fmt.Println("wtop " + version.Version)
		return
	}

	coll := collector.New()
	model := ui.New(coll).WithInterval(opts.interval)

	// The alternate screen is declared on the tea.View that ui.Model.View
	// returns; Bubble Tea v2 has no program option for it.
	p := tea.NewProgram(model)

	if _, err := p.Run(); err != nil {
		_, _ = fmt.Fprintf(os.Stderr, "wtop: %v\n", err)
		os.Exit(1)
	}
}
