//go:build unix

package d2cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/d2lang/util-go/xmain"
)

func TestOutputModes(t *testing.T) {
	// umask is process-wide. Keep it out of the other CLI tests.
	if os.Getenv("D2_TEST_OUTPUT_MODES") != "1" {
		cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestOutputModes$")
		cmd.Env = append(os.Environ(), "D2_TEST_OUTPUT_MODES=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		return
	}

	for _, mask := range []int{0o002, 0o022, 0o077} {
		t.Run(fmt.Sprintf("%03o", mask), func(t *testing.T) {
			previous := unix.Umask(mask)
			defer unix.Umask(previous)
			dir := t.TempDir()
			want := 0o666 &^ os.FileMode(mask)
			for _, ext := range []string{"svg", "png"} {
				path := filepath.Join(dir, "out."+ext)
				write := func() {
					t.Helper()
					if ext == "svg" {
						if err := Write(&xmain.State{}, path, []byte("new")); err != nil {
							t.Fatal(err)
						}
						return
					}
					written, err := writePNGWithStatus(t.Context(), &xmain.State{}, path, func(w io.Writer) error {
						_, err := io.WriteString(w, "new")
						return err
					})
					if err != nil || !written {
						t.Fatalf("write PNG = %v, %v", written, err)
					}
				}
				write()
				checkOutputMode(t, path, want)
				if got, err := os.ReadFile(path); err != nil || string(got) != "new" {
					t.Fatalf("output = %q, %v", got, err)
				}
				for _, mode := range []os.FileMode{0o664, 0o640, 0o600, 0o400, 0o200, 0o444, 0} {
					if err := os.Chmod(path, mode); err != nil {
						t.Fatal(err)
					}
					before, err := os.Stat(path)
					if err != nil {
						t.Fatal(err)
					}
					write()
					checkOutputMode(t, path, mode)
					after, err := os.Stat(path)
					if err != nil || os.SameFile(before, after) {
						t.Fatalf("%s was not atomically replaced: %v", path, err)
					}
				}
			}

			// A dangling symlink must survive, creating its target with the same umask.
			target, link := filepath.Join(dir, "new.svg"), filepath.Join(dir, "link.svg")
			if err := os.Symlink(target, link); err != nil {
				t.Fatal(err)
			}
			if err := Write(&xmain.State{}, link, []byte("new")); err != nil {
				t.Fatal(err)
			}
			if got, err := os.Readlink(link); err != nil || got != target {
				t.Fatalf("symlink = %q, %v", got, err)
			}
			checkOutputMode(t, target, want)

			input, output := filepath.Join(dir, "multi.d2"), filepath.Join(dir, "multi.svg")
			if err := os.WriteFile(input, []byte("a\nlayers.b: { c }\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			runBoardOutputCLI(t, dir, input, output)
			index := filepath.Join(dir, "multi", "index.svg")
			checkOutputMode(t, index, want)
			if err := os.Chmod(index, 0o640); err != nil {
				t.Fatal(err)
			}
			runBoardOutputCLI(t, dir, input, output)
			checkOutputMode(t, index, 0o640)
		})
	}
}

func checkOutputMode(t *testing.T, path string, want os.FileMode) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != want {
		t.Errorf("%s mode = %04o, want %04o", filepath.Base(path), got, want)
	}
}

func TestOutputStaysPrivateUntilPublish(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "private.svg")
	if err := os.WriteFile(path, []byte("original"), 0o600); err != nil {
		t.Fatal(err)
	}
	staged, err := stageOutputFile(path, ".d2-*")
	if err != nil {
		t.Fatal(err)
	}
	defer staged.cleanup()
	if _, err := io.WriteString(staged.file, "replacement"); err != nil {
		t.Fatal(err)
	}
	if err := staged.close(); err != nil {
		t.Fatal(err)
	}
	checkOutputMode(t, staged.path, 0o600)
	if err := os.Remove(staged.path); err != nil {
		t.Fatal(err)
	}
	touched, err := staged.publish(t.Context(), path)
	var pathErr *os.PathError
	if touched || !errors.As(err, &pathErr) || pathErr.Op != "chmod" {
		t.Fatalf("publish = %v, %v, want chmod failure without replacement", touched, err)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "original" {
		t.Fatalf("destination = %q, %v", data, err)
	}
}

func TestBufferedOutputPreservesFIFOOnCancellation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "out.svg")
	if err := unix.Mkfifo(path, 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	touched, err := writeWithStatus(ctx, &xmain.State{}, path, []byte("out"))
	if touched || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("unread FIFO: touched=%v err=%v", touched, err)
	}
	if info, err := os.Lstat(path); err != nil || info.Mode()&os.ModeNamedPipe == 0 {
		t.Fatalf("FIFO was replaced: %v, %v", info, err)
	}
}
