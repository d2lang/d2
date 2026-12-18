package d2cli

import (
	"os"
	"path/filepath"
	"strings"
)

// expandFmtPath returns the file paths to format for a single command-line
// path. Directories are expanded recursively to all .d2 files. If path does
// not exist, it is returned unchanged so the caller's normal read error is
// preserved.
func expandFmtPath(path string) ([]string, error) {
	info, err := os.Stat(path)
	if err != nil || !info.IsDir() {
		return []string{path}, nil
	}

	var files []string
	err = filepath.WalkDir(path, func(entryPath string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			return nil
		}
		if strings.EqualFold(filepath.Ext(entryPath), ".d2") {
			files = append(files, entryPath)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return files, nil
}
