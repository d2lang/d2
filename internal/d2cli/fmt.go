package d2cli

import (
	"bytes"
	"context"
	"io"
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

	paths, err := fmtPaths(ctx, ms.PWD, ms.Opts.Flags.Args()[1:])
	if err != nil {
		return err
	}

	unformattedCount := 0
	for _, inputPath := range paths {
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

// Expand all arguments before writing. In particular, an empty shell variable
// must never turn into a request to recursively format the working directory.
func fmtPaths(ctx context.Context, pwd string, args []string) ([]string, error) {
	if len(args) == 0 {
		return nil, xmain.UsageErrorf("fmt requires a file, directory or - for stdin")
	}
	var paths []string
	for _, arg := range args {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		switch arg {
		case "":
			return nil, xmain.UsageErrorf("fmt received an empty path. Use . to format the current directory")
		case "-":
			paths = append(paths, arg)
			continue
		}

		path, isDir, err := fmtInputPath(pwd, arg)
		if err != nil {
			return nil, err
		}
		if isDir {
			paths, err = appendFmtDir(ctx, paths, path)
			if err != nil {
				return nil, err
			}
		} else {
			paths = append(paths, path)
		}
	}
	return paths, nil
}

// Stat the original spelling first. Join would collapse link/.. or even
// missing/.. before the operating system gets to resolve it.
func fmtInputPath(pwd, arg string) (path string, isDir bool, err error) {
	raw := arg
	if !filepath.IsAbs(arg) {
		if filepath.VolumeName(arg) != "" || os.IsPathSeparator(arg[0]) {
			// Windows drive-relative or current-drive rooted path.
			raw, err = filepath.Abs(arg)
			if err != nil {
				return "", false, err
			}
		} else {
			raw = pwd + string(filepath.Separator) + arg
		}
	}
	info, err := os.Stat(raw)
	if err != nil {
		return "", false, err
	}
	path = filepath.Clean(raw)
	if path != raw && !fmtSameFile(info, path) {
		path, err = fmtResolveParent(raw)
	}
	return path, info.IsDir(), err
}

func fmtSameFile(info os.FileInfo, path string) bool {
	other, err := os.Stat(path)
	return err == nil && os.SameFile(info, other)
}

// ReadDir follows a directory link named on the command line and returns
// entries in name order. DirEntry.IsDir and Type leave nested links alone.
func appendFmtDir(ctx context.Context, paths []string, dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		name := entry.Name()
		if strings.HasPrefix(name, ".") {
			continue
		}
		if entry.IsDir() {
			paths, err = appendFmtDir(ctx, paths, filepath.Join(dir, name))
			if err != nil {
				return nil, err
			}
		} else if entry.Type().IsRegular() && strings.EqualFold(filepath.Ext(name), ".d2") {
			paths = append(paths, filepath.Join(dir, name))
		}
	}
	return paths, nil
}

// Keep the final component so that a link named guide.md selects Markdown.
func fmtResolveParent(path string) (string, error) {
	dir, name := filepath.Split(path)
	dir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, name), nil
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

// A leading ".." climbs from the physical working directory. Rel only
// compares strings, so resolve both directories when PWD includes a link.
func fmtDiffPath(pwd, path string) (string, error) {
	relative, err := filepath.Rel(pwd, path)
	if err != nil || filepath.IsLocal(relative) {
		return relative, err
	}
	info, err := os.Stat(path)
	if err != nil || fmtSameFile(info, pwd+string(filepath.Separator)+relative) {
		return relative, err
	}
	wd, err := filepath.EvalSymlinks(pwd)
	if err != nil {
		return "", err
	}
	resolved, err := fmtResolveParent(path)
	if err != nil {
		return "", err
	}
	return filepath.Rel(wd, resolved)
}

func writeFormatDiff(ms *xmain.State, path string, input, output []byte) error {
	if path == "-" {
		path = "stdin"
	} else if relative, err := fmtDiffPath(ms.PWD, path); err == nil {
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
