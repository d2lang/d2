//go:build unix

package d2cli

import (
	"context"
	"errors"
	"os"
	"time"

	"golang.org/x/sys/unix"
)

func openStagedDestination(ctx context.Context, path string) (*os.File, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if info, err := os.Stat(path); err == nil && info.Mode()&os.ModeNamedPipe != 0 {
		return openNamedPipeWriter(ctx, path)
	}
	return os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
}

// openNamedPipeWriter opens a FIFO for writing without blocking indefinitely in
// open(2) when no reader is attached yet. Opening with O_NONBLOCK retries ENXIO
// until a reader attaches or ctx is canceled, and wraps the descriptor with
// os.NewFile so Go's runtime poller handles blocked writes and cancellation.
func openNamedPipeWriter(ctx context.Context, path string) (*os.File, error) {
	const (
		initialDelay = 2 * time.Millisecond
		maxDelay     = 25 * time.Millisecond
	)
	delay := initialDelay
	var timer *time.Timer
	defer func() {
		if timer != nil {
			timer.Stop()
		}
	}()
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		fd, err := unix.Open(path, unix.O_WRONLY|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
		if err == nil {
			var st unix.Stat_t
			for {
				err = unix.Fstat(fd, &st)
				if !errors.Is(err, unix.EINTR) {
					break
				}
			}
			if err != nil {
				_ = unix.Close(fd)
				return nil, &os.PathError{Op: "stat", Path: path, Err: err}
			}
			if st.Mode&unix.S_IFMT != unix.S_IFIFO {
				// Destination changed from a FIFO between Stat and Open; reopen
				// through the regular path so truncation and blocking flags apply.
				_ = unix.Close(fd)
				return os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
			}
			return os.NewFile(uintptr(fd), path), nil
		}
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if errors.Is(err, unix.ENOENT) {
			return os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
		}
		if !errors.Is(err, unix.ENXIO) {
			return nil, &os.PathError{Op: "open", Path: path, Err: err}
		}
		if timer == nil {
			timer = time.NewTimer(delay)
		} else {
			timer.Reset(delay)
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-timer.C:
		}
		if delay < maxDelay {
			delay = min(delay*2, maxDelay)
		}
	}
}
