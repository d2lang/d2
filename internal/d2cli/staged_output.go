package d2cli

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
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
		file, err := createOutputTemp(filepath.Dir(outputPath), pattern)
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
		file, err := createOutputTemp(directory, pattern)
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

// createOutputTemp is like os.CreateTemp, but creates the file with mode 0o666
// instead of 0o600. A staged output is renamed into place, so its mode becomes
// the output's mode: with 0o666 the umask decides it, as it does for any file
// created with os.Create.
func createOutputTemp(directory, pattern string) (*os.File, error) {
	prefix, suffix := pattern, ""
	if i := strings.LastIndexByte(pattern, '*'); i >= 0 {
		prefix, suffix = pattern[:i], pattern[i+1:]
	}
	for range 100 {
		var random [8]byte
		if _, err := rand.Read(random[:]); err != nil {
			return nil, err
		}
		path := filepath.Join(directory, prefix+hex.EncodeToString(random[:])+suffix)
		file, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o666)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		return file, err
	}
	return nil, &os.PathError{Op: "createtemp", Path: filepath.Join(directory, pattern), Err: os.ErrExist}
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

func (s *stagedOutputFile) publish(ctx context.Context, outputPath string) (bool, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if s.atomic {
		info, err := os.Lstat(outputPath)
		switch {
		case err == nil:
			if info.IsDir() {
				return false, fmt.Errorf("output path %s is a directory", outputPath)
			}
			if info.Mode().IsRegular() {
				if perm := info.Mode().Perm(); perm&0o600 == 0o600 {
					_ = os.Chmod(s.path, perm)
				}
				if err := os.Rename(s.path, outputPath); err == nil {
					s.path = ""
					return true, nil
				}
			}
		case errors.Is(err, os.ErrNotExist):
			if err := os.Rename(s.path, outputPath); err == nil {
				s.path = ""
				return true, nil
			}
		default:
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
