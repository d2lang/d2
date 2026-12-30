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

	inputs, err := expandFmtPaths(ctx, ms, paths)
	if err != nil {
		return err
	}

	for _, in := range inputs {
		if err := ctx.Err(); err != nil {
			return err
		}

		input, err := ms.ReadPath(in.path)
		if err != nil {
			return err
		}

		output, err := formatSource(ctx, in.name, input)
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
				if err := writeFormatDiff(ms, in.name, input, output); err != nil {
					return err
				}
			}
			if check {
				unformattedCount++
				if !showDiff {
					log.Warn(ctx, in.name)
				}
			}
			continue
		}
		if in.path == "-" {
			if _, err := ms.Stdout.Write(output); err != nil {
				return err
			}
		} else if changed {
			if err := ms.WritePath(in.path, output); err != nil {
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

// fmtInput is one file to format. path is where it is read from and written
// to. name is what diffs and diagnostics call it, which is the same as path
// unless the file was found through a directory symlink named on the command
// line.
type fmtInput struct {
	path string
	name string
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
// symlink. The argument is resolved exactly as the operating system would
// resolve it, so ".." after a symlink means the parent of the link's target,
// not the parent of the link. Files are always read and written at the
// location the walk found them. They are shown under the name that was typed
// only when that name still leads to the same directory once it is cleaned up
// lexically. Otherwise the resolved path is shown, so a diff never names one
// directory while changing another.
func expandFmtPaths(ctx context.Context, ms *xmain.State, paths []string) ([]fmtInput, error) {
	var files []fmtInput
	for _, arg := range paths {
		if arg == "-" {
			files = append(files, fmtInput{path: arg, name: arg})
			continue
		}
		// Do not clean the argument before resolving it. filepath.Clean
		// removes "dir/.." lexically, which is wrong when dir is a symlink.
		raw := arg
		if !filepath.IsAbs(raw) {
			raw = ms.PWD + string(filepath.Separator) + raw
		}
		info, err := os.Stat(raw)
		if err != nil || !info.IsDir() {
			// Let ReadPath report a missing or unreadable file.
			p := ms.AbsPath(arg)
			files = append(files, fmtInput{path: p, name: p})
			continue
		}
		root, err := filepath.EvalSymlinks(raw)
		if err != nil {
			return nil, err
		}
		// The name to show for files under root: what the user typed if it
		// resolves to the same place after lexical cleaning, else root.
		base := root
		if typed := filepath.Clean(raw); typed != root {
			if resolved, err := filepath.EvalSymlinks(typed); err == nil && resolved == root {
				base = typed
			}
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
				files = append(files, fmtInput{path: path, name: filepath.Join(base, rel)})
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
