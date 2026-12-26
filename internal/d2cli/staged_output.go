package d2cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

type stagedOutputFile struct {
	file   *os.File
	path   string
	atomic bool
}

func stageTempOutputFile(pattern string) (*stagedOutputFile, error) {
	file, err := os.CreateTemp("", pattern)
	if err != nil {
		return nil, err
	}
	return &stagedOutputFile{
		file: file,
		path: file.Name(),
	}, nil
}

// stageOutputFile prepares a temporary file for rendering before publishing to
// outputPath. Regular and non-existent targets stage alongside outputPath for
// atomic rename. Non-regular destinations (devices such as /dev/null, FIFOs,
// or symlinks) and existing files in non-writable directories stage in the
// system temporary directory and stream-copy on publication so rename never
// replaces a special file or symlink.
func stageOutputFile(outputPath, pattern string) (*stagedOutputFile, error) {
	if outputPath == "" {
		return nil, &os.PathError{Op: "open", Path: outputPath, Err: os.ErrNotExist}
	}
	if os.IsPathSeparator(outputPath[len(outputPath)-1]) {
		return nil, fmt.Errorf("output path %s is a directory", outputPath)
	}
	info, err := os.Lstat(outputPath)
	switch {
	case err == nil:
		if info.IsDir() {
			return nil, fmt.Errorf("output path %s is a directory", outputPath)
		}
		if info.Mode()&(os.ModeSymlink|os.ModeIrregular) != 0 {
			targetInfo, statErr := os.Stat(outputPath)
			if statErr == nil {
				if targetInfo.IsDir() {
					return nil, fmt.Errorf("output path %s is a directory", outputPath)
				}
			} else if !errors.Is(statErr, os.ErrNotExist) {
				return nil, statErr
			}
		}
		if !info.Mode().IsRegular() {
			return stageTempOutputFile(pattern)
		}
		file, err := os.CreateTemp(filepath.Dir(outputPath), pattern)
		if err != nil {
			// An existing writable regular file can live in a directory that
			// does not allow creating siblings (for example a read-only parent
			// or a single-file mount). Spool to the system temporary directory
			// and fall back to a non-atomic write.
			return stageTempOutputFile(pattern)
		}
		return &stagedOutputFile{
			file:   file,
			path:   file.Name(),
			atomic: true,
		}, nil

	case errors.Is(err, os.ErrNotExist):
		directory := filepath.Dir(outputPath)
		if err := os.MkdirAll(directory, 0o755); err != nil {
			return nil, err
		}
		file, err := os.CreateTemp(directory, pattern)
		if err != nil {
			return nil, err
		}
		return &stagedOutputFile{
			file:   file,
			path:   file.Name(),
			atomic: true,
		}, nil

	default:
		return nil, err
	}
}

func writeStagedOutput(ctx context.Context, path, pattern string, render func(io.Writer) error) (bool, error) {
	staged, err := stageOutputFile(path, pattern)
	if err != nil {
		return false, err
	}
	defer staged.cleanup()
	if err := render(staged.file); err != nil {
		return false, err
	}
	if err := staged.close(); err != nil {
		return false, err
	}
	return runStatusFinalizer(ctx, func() (bool, error) {
		return staged.publish(ctx, path)
	})
}

func (s *stagedOutputFile) close() error {
	if s.file == nil {
		return nil
	}
	err := s.file.Close()
	s.file = nil
	return err
}

func (s *stagedOutputFile) cleanup() {
	if s.file != nil {
		_ = s.file.Close()
		s.file = nil
	}
	if s.path != "" {
		_ = os.Remove(s.path)
		s.path = ""
	}
}

// Ask the filesystem what permissions a new output would receive in this
// directory. Only the empty probe is created with 0666. The rendered data
// stays private while staging and no goroutine changes the process umask.
func newOutputMode(stagedPath string) (os.FileMode, error) {
	probe, err := os.OpenFile(stagedPath+".mode", os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o666)
	if err != nil {
		return 0, err
	}
	info, err := probe.Stat()
	if err := errors.Join(err, probe.Close(), os.Remove(probe.Name())); err != nil {
		return 0, err
	}
	return info.Mode().Perm(), nil
}

func (s *stagedOutputFile) publish(ctx context.Context, outputPath string) (bool, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if s.atomic {
		info, err := os.Lstat(outputPath)
		var mode os.FileMode
		switch {
		case errors.Is(err, os.ErrNotExist):
			mode, err = newOutputMode(s.path)
			if err != nil {
				return false, err
			}
		case err != nil:
			return false, err
		case info.IsDir():
			return false, fmt.Errorf("output path %s is a directory", outputPath)
		case !info.Mode().IsRegular():
			return copyStagedFileWithStatus(ctx, s.path, outputPath)
		default:
			mode = info.Mode().Perm()
		}

		if err := os.Chmod(s.path, mode); err != nil {
			return false, err
		}
		if err := os.Rename(s.path, outputPath); err == nil {
			s.path = ""
			return true, nil
		}
		// The copy fallback must be able to read even a write-only output.
		if err := os.Chmod(s.path, 0o600); err != nil {
			return false, err
		}
	}
	return copyStagedFileWithStatus(ctx, s.path, outputPath)
}

func copyStagedFileWithStatus(ctx context.Context, sourcePath, destinationPath string) (bool, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	source, err := os.Open(sourcePath)
	if err != nil {
		return false, err
	}
	defer source.Close()
	destination, err := openStagedDestination(ctx, destinationPath)
	if err != nil {
		return false, err
	}
	_, copyErr := copyCancellable(ctx, destination, source)
	return true, copyErr
}
