package d2cli_test

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/d2lang/d2/internal/d2cli"
	"github.com/d2lang/util-go/xmain"
)

type bufferWriteCloser struct {
	*bytes.Buffer
}

func (bufferWriteCloser) Close() error { return nil }

func TestRunWithCrashReportRecoversPanic(t *testing.T) {
	var stderr bytes.Buffer
	ms := &xmain.State{Stderr: bufferWriteCloser{&stderr}}

	err := d2cli.RunWithCrashReport(context.Background(), ms, func(context.Context, *xmain.State) error {
		panic("boom")
	})

	var exitErr xmain.ExitError
	if !errors.As(err, &exitErr) || exitErr.Code != 1 {
		t.Fatalf("error = %v, want an ExitError with code 1", err)
	}
	report := stderr.String()
	for _, want := range []string{"boom", d2cli.IssueURL, "goroutine"} {
		if !strings.Contains(report, want) {
			t.Fatalf("crash report = %q, want it to contain %q", report, want)
		}
	}
}

func TestRunWithCrashReportReturnsRunError(t *testing.T) {
	var stderr bytes.Buffer
	ms := &xmain.State{Stderr: bufferWriteCloser{&stderr}}
	wantErr := errors.New("bad input")

	err := d2cli.RunWithCrashReport(context.Background(), ms, func(context.Context, *xmain.State) error {
		return wantErr
	})

	if !errors.Is(err, wantErr) {
		t.Fatalf("error = %v, want %v", err, wantErr)
	}
	if stderr.Len() != 0 {
		t.Fatalf("stderr = %q, want no crash report", stderr.String())
	}
}
