//go:build unix

package d2cli

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestStagedOutputModeFollowsUmask(t *testing.T) {
	previous := syscall.Umask(0o002)
	defer syscall.Umask(previous)

	for _, test := range []struct {
		name     string
		existing os.FileMode // 0 means the output does not exist yet
		want     os.FileMode
	}{
		{name: "new output", want: 0o664},
		{name: "existing group-writable output", existing: 0o664, want: 0o664},
		{name: "existing owner-only output", existing: 0o600, want: 0o600},
		{name: "existing world-readable output", existing: 0o644, want: 0o644},
	} {
		t.Run(test.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "out.svg")
			if test.existing != 0 {
				if err := os.WriteFile(path, []byte("old"), test.existing); err != nil {
					t.Fatal(err)
				}
				if err := os.Chmod(path, test.existing); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := writeStagedWithStatus(path, []byte("new")); err != nil {
				t.Fatal(err)
			}
			info, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			if got := info.Mode().Perm(); got != test.want {
				t.Fatalf("mode = %o, want %o", got, test.want)
			}
			if content, err := os.ReadFile(path); err != nil || string(content) != "new" {
				t.Fatalf("content = %q, %v; want %q", content, err, "new")
			}
		})
	}
}
