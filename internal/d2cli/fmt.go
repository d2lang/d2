package d2cli

import (
	"bytes"
	"context"
	"io"
	"io/fs"
	"os"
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

	unformattedCount := 0

	inputPaths, err := expandFmtPaths(ctx, ms, paths)
	if err != nil {
		return err
	}

	for _, inputPath := range inputPaths {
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

// expandFmtPaths resolves the arguments of d2 fmt into the files to format.
//
// "-" (stdin) and plain files are passed through unchanged. A directory is
// replaced by every .d2 file beneath it, found recursively and in lexical
// order, in the same way gofmt treats a directory. Hidden files and
// directories (names starting with ".") and anything that is not a regular
// file, such as a symlink, are skipped while walking. A directory that
// contains no .d2 files formats nothing and is not an error.
//
// A symlink to a directory that is named on the command line is followed,
// because filepath.WalkDir does not descend into a root that is itself a
// symlink. The files found are still reported under the name that was given,
// so diagnostics and diffs show the path the user typed.
func expandFmtPaths(ctx context.Context, ms *xmain.State, paths []string) ([]string, error) {
	var files []string
	for _, p := range paths {
		if p == "-" {
			files = append(files, p)
			continue
		}
		p = ms.AbsPath(p)
		info, err := os.Stat(p)
		if err != nil || !info.IsDir() {
			// Let ReadPath report a missing or unreadable file.
			files = append(files, p)
			continue
		}
		root, err := filepath.EvalSymlinks(p)
		if err != nil {
			return nil, err
		}
		err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			if path != root && strings.HasPrefix(d.Name(), ".") {
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			if d.Type().IsRegular() && strings.EqualFold(filepath.Ext(path), ".d2") {
				rel, err := filepath.Rel(root, path)
				if err != nil {
					return err
				}
				files = append(files, filepath.Join(p, rel))
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return files, nil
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
