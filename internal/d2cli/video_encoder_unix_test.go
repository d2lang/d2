//go:build unix

package d2cli

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/d2lang/util-go/xmain"
)

type fifoReadResult struct {
	data []byte
	err  error
}

// startFIFOReader reads fifoPath in a background goroutine and registers a
// cleanup unblocker so early test failures never leave the goroutine stuck in
// open(O_RDONLY).
func startFIFOReader(t *testing.T, fifoPath string) <-chan fifoReadResult {
	t.Helper()
	return startFIFOReaderAfter(t, fifoPath, 0)
}

func startFIFOReaderAfter(t *testing.T, fifoPath string, delay time.Duration) <-chan fifoReadResult {
	t.Helper()
	results := make(chan fifoReadResult, 1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		if delay > 0 {
			time.Sleep(delay)
		}
		reader, err := os.Open(fifoPath)
		if err != nil {
			results <- fifoReadResult{err: err}
			return
		}
		defer reader.Close()
		data, err := io.ReadAll(reader)
		results <- fifoReadResult{data: data, err: err}
	}()
	t.Cleanup(func() {
		select {
		case <-done:
			return
		default:
		}
		deadline := time.Now().Add(time.Second)
		for {
			select {
			case <-done:
				return
			default:
			}
			if fd, err := unix.Open(fifoPath, unix.O_WRONLY|unix.O_NONBLOCK|unix.O_CLOEXEC, 0); err == nil {
				_ = unix.Close(fd)
			}
			if time.Now().After(deadline) {
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
	})
	return results
}

func TestVideoWriteToFIFO(t *testing.T) {
	const payload = "fifo-video-payload"
	tempDir := stubVideoFFmpeg(t, payload)

	dir := t.TempDir()
	fifoPath := filepath.Join(dir, "out.mp4")
	if err := unix.Mkfifo(fifoPath, 0o600); err != nil {
		t.Fatal(err)
	}
	readDone := startFIFOReader(t, fifoPath)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	written, err := writeVideoWithStatus(ctx, &xmain.State{}, fifoPath, MP4, "high", 0, emitSingleVideoFrame)
	if !written || err != nil {
		t.Fatalf("written=%v err=%v", written, err)
	}
	res := <-readDone
	if res.err != nil || string(res.data) != payload {
		t.Fatalf("FIFO read = %q, %v; want %q", res.data, res.err, payload)
	}
	info, err := os.Lstat(fifoPath)
	if err != nil || info.Mode()&os.ModeNamedPipe == 0 || info.Mode().IsRegular() {
		t.Fatalf("FIFO replaced or altered: mode=%v err=%v", info.Mode(), err)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 {
		t.Fatalf("unexpected files in FIFO dir: %v, %v", entries, err)
	}
	assertDirEmpty(t, tempDir)
}

func TestVideoExportMP4ToFIFO(t *testing.T) {
	_, ffprobe := videoTestTools(t, "libx264")

	dir := t.TempDir()
	fifoPath := filepath.Join(dir, "stream.mp4")
	if err := unix.Mkfifo(fifoPath, 0o600); err != nil {
		t.Fatal(err)
	}
	readDone := startFIFOReader(t, fifoPath)

	env := []string{"PATH=" + os.Getenv("PATH")}
	out, err := imageCLIWithEnv(t, dir, "a -> b\n", env, "--video-duration=100ms", fifoPath)
	if err != nil {
		t.Fatalf("MP4 export to FIFO failed: %v", err)
	}
	if len(out) != 0 {
		t.Fatalf("unexpected stdout bytes: %d", len(out))
	}
	res := <-readDone
	if res.err != nil {
		t.Fatalf("reading FIFO failed: %v", res.err)
	}
	info, err := os.Lstat(fifoPath)
	if err != nil || info.Mode()&os.ModeNamedPipe == 0 {
		t.Fatalf("FIFO mode = %v, %v; want named pipe", info.Mode(), err)
	}
	if moov, mdat := bytes.Index(res.data, []byte("moov")), bytes.Index(res.data, []byte("mdat")); moov < 0 || mdat <= moov {
		t.Fatal("FIFO MP4 is missing its fast-start index")
	}
	cmd := exec.CommandContext(t.Context(), ffprobe, "-v", "error", "-select_streams", "v:0",
		"-show_entries", "stream=codec_name:format=duration", "-of", "csv=p=0", "-i", "pipe:0")
	cmd.Stdin = bytes.NewReader(res.data)
	probe, err := cmd.Output()
	if err != nil || strings.Join(strings.Fields(string(probe)), " ") != "h264 0.100000" {
		t.Fatalf("FIFO MP4 probe = %q, %v; want h264 0.100000", probe, err)
	}
}

func TestStagedOutputPreservesFIFOCreatedDuringRender(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "target.mp4")

	staged, err := stageOutputFile(path, "d2-video-*")
	if err != nil {
		t.Fatal(err)
	}
	defer staged.cleanup()
	if !staged.atomic {
		t.Fatal("expected atomic staging for non-existent target")
	}
	const payload = "swapped-to-fifo"
	if _, err := io.WriteString(staged.file, payload); err != nil {
		t.Fatal(err)
	}
	if err := staged.close(); err != nil {
		t.Fatal(err)
	}

	// Simulate the destination becoming a FIFO while rendering was in progress.
	if err := unix.Mkfifo(path, 0o600); err != nil {
		t.Fatal(err)
	}
	readDone := startFIFOReader(t, path)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	written, err := staged.publish(ctx, path)
	if !written || err != nil {
		t.Fatalf("publish: written=%v err=%v", written, err)
	}
	staged.cleanup()

	res := <-readDone
	if res.err != nil || string(res.data) != payload {
		t.Fatalf("FIFO read = %q, %v; want %q", res.data, res.err, payload)
	}
	if info, err := os.Lstat(path); err != nil || info.Mode()&os.ModeNamedPipe == 0 {
		t.Fatalf("FIFO replaced by publish: mode=%v err=%v", info.Mode(), err)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 || entries[0].Name() != "target.mp4" {
		t.Fatalf("sibling temp file leaked after cleanup: %v, %v", entries, err)
	}
}

func TestCopyStagedFileToUnreadFIFOCanceled(t *testing.T) {
	dir := t.TempDir()
	fifoPath := filepath.Join(dir, "unread.mp4")
	if err := unix.Mkfifo(fifoPath, 0o600); err != nil {
		t.Fatal(err)
	}
	sourcePath := filepath.Join(dir, "staged.mp4")
	if err := os.WriteFile(sourcePath, []byte("unread-fifo-payload"), 0o600); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	written, err := copyStagedFileWithStatus(ctx, sourcePath, fifoPath)
	elapsed := time.Since(start)
	if written || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("written=%v err=%v, want false / context.DeadlineExceeded", written, err)
	}
	if elapsed > 5*time.Second {
		t.Fatalf("cancellation took %s", elapsed)
	}
	if info, err := os.Lstat(fifoPath); err != nil || info.Mode()&os.ModeNamedPipe == 0 {
		t.Fatalf("FIFO mode = %v, %v; want named pipe", info.Mode(), err)
	}
}

func TestCopyStagedFileToBlockedFIFOCanceled(t *testing.T) {
	dir := t.TempDir()
	fifoPath := filepath.Join(dir, "blocked.mp4")
	if err := unix.Mkfifo(fifoPath, 0o600); err != nil {
		t.Fatal(err)
	}
	sourcePath := filepath.Join(dir, "staged.mp4")
	if err := os.WriteFile(sourcePath, make([]byte, 8<<20), 0o600); err != nil {
		t.Fatal(err)
	}

	// Keep the read end open without draining so the writer fills the pipe buffer and blocks.
	reader, err := os.OpenFile(fifoPath, os.O_RDONLY|unix.O_NONBLOCK, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	written, err := copyStagedFileWithStatus(ctx, sourcePath, fifoPath)
	elapsed := time.Since(start)
	if !written || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("written=%v err=%v, want true / context.DeadlineExceeded", written, err)
	}
	if elapsed > 5*time.Second {
		t.Fatalf("cancellation took %s", elapsed)
	}
	if info, err := os.Lstat(fifoPath); err != nil || info.Mode()&os.ModeNamedPipe == 0 {
		t.Fatalf("FIFO mode = %v, %v; want named pipe", info.Mode(), err)
	}
}

func TestCopyStagedFileLargeDelayedFIFOReader(t *testing.T) {
	dir := t.TempDir()
	fifoPath := filepath.Join(dir, "large.mp4")
	if err := unix.Mkfifo(fifoPath, 0o600); err != nil {
		t.Fatal(err)
	}
	// Exceed the OS pipe buffer (typically 64 KiB on macOS/Linux) so the
	// non-blocking writer exercises multiple poller wakeups without EAGAIN errors.
	want := bytes.Repeat([]byte("0123456789abcdef"), 32<<10) // 512 KiB
	sourcePath := filepath.Join(dir, "staged.mp4")
	if err := os.WriteFile(sourcePath, want, 0o600); err != nil {
		t.Fatal(err)
	}

	// Attach the reader after a brief delay so openNamedPipeWriter exercises ENXIO retry.
	results := startFIFOReaderAfter(t, fifoPath, 20*time.Millisecond)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	written, err := copyStagedFileWithStatus(ctx, sourcePath, fifoPath)
	if !written || err != nil {
		t.Fatalf("written=%v err=%v", written, err)
	}
	res := <-results
	if res.err != nil || !bytes.Equal(res.data, want) {
		t.Fatalf("FIFO read %d bytes (err=%v), want %d bytes", len(res.data), res.err, len(want))
	}
}

func TestPNGWritePreservesFIFO(t *testing.T) {
	dir := t.TempDir()
	fifoPath := filepath.Join(dir, "out.png")
	if err := unix.Mkfifo(fifoPath, 0o600); err != nil {
		t.Fatal(err)
	}
	const payload = "png-fifo-payload"
	readDone := startFIFOReader(t, fifoPath)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	written, err := writePNGWithStatus(ctx, &xmain.State{}, fifoPath, func(w io.Writer) error {
		_, err := io.WriteString(w, payload)
		return err
	})
	if !written || err != nil {
		t.Fatalf("written=%v err=%v", written, err)
	}
	res := <-readDone
	if res.err != nil || string(res.data) != payload {
		t.Fatalf("FIFO read = %q, %v; want %q", res.data, res.err, payload)
	}
	if info, err := os.Lstat(fifoPath); err != nil || info.Mode()&os.ModeNamedPipe == 0 {
		t.Fatalf("FIFO replaced by writePNGWithStatus: mode=%v err=%v", info.Mode(), err)
	}
}
