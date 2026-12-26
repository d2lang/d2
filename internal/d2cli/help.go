package d2cli

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/d2lang/util-go/xmain"

	"github.com/d2lang/d2/d2themes/d2themescatalog"
	"github.com/d2lang/d2/internal/d2layoutfeatures"
	"github.com/d2lang/d2/lib/version"
)

func help(ms *xmain.State) {
	fmt.Fprintf(ms.Stdout, `%[1]s %[2]s
Usage:
  %[1]s [--watch=false] [--theme=0] file.d2 [file.svg | file.png | file.pdf | file.pptx | file.gif | file.apng | file.mp4 | file.webm | file.txt | file.json]
  %[1]s --out-dir=dir [--out-format=svg] file.d2 ...
  %[1]s layout [name]
  %[1]s fmt [--check] [--diff] file.d2|file.md|- ...
  %[1]s play [--theme=0] [--sketch] file.d2
  %[1]s validate [--warn rule] [--max-warnings count] [--json] file.d2|-
  %[1]s storyboard file.d2 [board.png]
  %[1]s lint --motion file.d2
  %[1]s lsp
  %[1]s mcp [--root dir]
  %[1]s serve [--host=localhost] [--port=0]

%[1]s compiles and renders file.d2 to file.svg | file.png | file.pdf | file.pptx | file.gif | file.apng | file.mp4 | file.webm | file.txt | file.json
It defaults to file.svg if an output path is not provided.
The second path is the output, even with --watch. D2 rejects output paths ending in .d2.
With --out-dir, every file.d2 is compiled to dir/file.svg, or to the format set by --out-format.

Use - to have d2 read from stdin or write to stdout.
Use file.json or --stdout-format=json - to export shape positions and connection routes.

Video exports require FFmpeg 5.1 or newer on PATH with libx264 for MP4 or libvpx-vp9 for WebM. APNG needs no FFmpeg.
PNG exports support up to 32768 pixels per dimension, subject to rendering resource limits.

See man d2 for more detailed docs.

Flags:
%[3]s

Subcommands:
  %[1]s layout - Lists available layout engine options with short help
  %[1]s layout [name] - Display long help for a particular layout engine, including its configuration options
  %[1]s themes - Lists available themes
  %[1]s fmt file.d2|file.md|- ... - Format D2 files, D2 code fences in Markdown, or D2 from stdin
	%[1]s play file.d2 - Opens the file in playground, an online web viewer (https://play.d2lang.com)
  %[1]s validate file.d2|- - Checks source errors and warnings. Use --warn for optional warnings, --max-warnings 0 to fail on warnings, or --json for JSON output.
  %[1]s storyboard - Render playback frames with board names and timestamps to a single PNG
  %[1]s lint --motion - Report motion and readability findings with source locations
  %[1]s lsp - Run a Language Server Protocol server on stdin and stdout for editors
  %[1]s mcp - Run a Model Context Protocol server on stdin and stdout for AI clients
  %[1]s serve - Runs an HTTP server responding to /render/{svg,png,txt,ascii,gif,apng,pdf,pptx} and /healthz requests (local-file access defaults to false)

See more docs and the source code at https://github.com/d2lang/d2.
Hosted icons at https://icons.d2lang.com.
Playground runner at https://play.d2lang.com.
`, filepath.Base(ms.Name), version.Version, ms.Opts.Defaults())
}

func layoutCmd(ctx context.Context, ms *xmain.State) error {
	if len(ms.Opts.Flags.Args()) == 1 {
		return shortLayoutHelp(ctx, ms)
	} else if len(ms.Opts.Flags.Args()) == 2 {
		return longLayoutHelp(ctx, ms)
	} else {
		return xmain.UsageErrorf("layout subcommand accepts at most one argument")
	}
}

func themesCmd(_ context.Context, ms *xmain.State) {
	fmt.Fprintf(ms.Stdout, "Available themes:\n%s", d2themescatalog.CLIString())
}

func shortLayoutHelp(ctx context.Context, ms *xmain.State) error {
	var layoutLines []string
	for _, name := range builtinLayoutNames() {
		shortHelp, _ := builtinLayoutHelp(name)
		layoutLines = append(layoutLines, fmt.Sprintf("%s (built-in) - %s", name, shortHelp))
	}
	fmt.Fprintf(ms.Stdout, `Available layout engines:

%s

Usage:
  To use a particular layout engine, set the environment variable D2_LAYOUT=[name] or flag --layout=[name].

Example:
  D2_LAYOUT=tala d2 in.d2 out.svg

Subcommands:
  %s layout [layout name] - Display long help for a particular layout engine, including its configuration options

See more docs at https://d2lang.com/tour/layouts
`, strings.Join(layoutLines, "\n"), ms.Name)
	return nil
}

func longLayoutHelp(ctx context.Context, ms *xmain.State) error {
	name := strings.ToLower(ms.Opts.Flags.Arg(1))
	if !isBuiltinLayout(name) {
		return layoutNotFound(name)
	}
	_, longHelp := builtinLayoutHelp(name)
	fmt.Fprintf(ms.Stdout, "%s (built-in):\n\n%s", name, longHelp)
	return nil
}

func builtinLayoutHelp(name string) (shortHelp, longHelp string) {
	opts := xmain.NewOpts(nil, nil)
	switch name {
	case "tala":
		shortHelp, longHelp = talaShortHelp, talaLongHelp
		registerTALAFlags(opts)
	}
	return shortHelp, longHelp + "\nFlags:\n" + opts.Defaults() + "\n"
}

func layoutNotFound(name string) error {
	if msg := d2layoutfeatures.RemovedMessage(name); msg != "" {
		return xmain.UsageErrorf("%s", msg)
	}
	return xmain.UsageErrorf(`D2_LAYOUT "%s" is not a supported built-in layout engine.
The available options are: %s. For details on each option, run "d2 layout".
External d2plugin executables are no longer supported.`, name, strings.Join(builtinLayoutNames(), ", "))
}
