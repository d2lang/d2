package d2cli

import (
	"bytes"
	"context"
	"io"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/aymanbagabas/go-udiff"

	"github.com/d2lang/util-go/xdefer"
	"github.com/d2lang/util-go/xmain"

	"github.com/d2lang/d2/d2format"
	"github.com/d2lang/d2/d2parser"
	"github.com/d2lang/d2/internal/log"
)

func fmtCmd(ctx context.Context, ms *xmain.State, check, showDiff bool) (err error) {
	defer xdefer.Errorf(&err, "failed to fmt")

	paths := ms.Opts.Flags.Args()[1:]
	if len(paths) == 0 {
		return xmain.UsageErrorf("fmt must be passed at least one file to be formatted")
	}

	expandedPaths := make([]string, 0, len(paths))
	for _, inputPath := range paths {
		if inputPath == "-" {
			expandedPaths = append(expandedPaths, inputPath)
			continue
		}
		matches, err := expandFmtPath(ms.AbsPath(inputPath))
		if err != nil {
			return err
		}
		expandedPaths = append(expandedPaths, matches...)
	}

	unformattedCount := 0

	for _, inputPath := range expandedPaths {
		if err := ctx.Err(); err != nil {
			return err
		}

		input, err := ms.ReadPath(inputPath)
		if err != nil {
			return err
		}

		output, err := formatSource(ctx, inputPath, input)
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}

		changed := !bytes.Equal(output, input)
		if check || showDiff {
			if !changed {
				continue
			}
			if showDiff {
				if err := writeFormatDiff(ms, inputPath, input, output); err != nil {
					return err
				}
			}
			if check {
				unformattedCount++
				if !showDiff {
					log.Warn(ctx, inputPath)
				}
			}
			continue
		}
		if inputPath == "-" {
			if _, err := ms.Stdout.Write(output); err != nil {
				return err
			}
		} else if changed {
			if err := ms.WritePath(inputPath, output); err != nil {
				return err
			}
		}
	}

	if unformattedCount > 0 {
		pluralFiles := "file"
		if unformattedCount > 1 {
			pluralFiles = "files"
		}

		return xmain.ExitErrorf(1, "found %d unformatted %s. Run d2 fmt to fix.", unformattedCount, pluralFiles)
	}

	return nil
}

func formatSource(ctx context.Context, path string, input []byte) ([]byte, error) {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".md", ".markdown":
		return d2format.FormatMarkdown(ctx, path, input)
	}
	parsed, err := d2parser.ParseContext(ctx, path, bytes.NewReader(input), nil)
	if err != nil {
		return nil, err
	}
	return []byte(d2format.Format(parsed)), nil
}

func writeFormatDiff(ms *xmain.State, path string, input, output []byte) error {
	if path == "-" {
		path = "stdin"
	} else if relative, err := filepath.Rel(ms.PWD, path); err == nil {
		path = relative
	}
	path = filepath.ToSlash(path)
	before, after := "a/"+path, "b/"+path
	if strings.ContainsAny(path, "\t\r\n\"\\") {
		before, after = strconv.Quote(before), strconv.Quote(after)
	}
	original := string(input)
	edits := udiff.Lines(original, string(output))
	patch, err := udiff.ToUnified(before, after, original, edits, udiff.DefaultContextLines)
	if err != nil {
		return err
	}
	_, err = io.WriteString(ms.Stdout, patch)
	return err
}
