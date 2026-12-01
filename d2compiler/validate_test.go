package d2compiler_test

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/require"
	"golang.org/x/text/encoding/unicode"

	"github.com/d2lang/d2/d2compiler"
)

func TestValidateReport(t *testing.T) {
	report, err := d2compiler.Validate("main.d2", strings.NewReader("a -> b"), nil)
	require.NoError(t, err)
	require.Equal(t, d2compiler.ValidationReport{
		Version: "1.0", Valid: true, Diagnostics: []d2compiler.ValidationDiagnostic{},
	}, report)

	report, err = d2compiler.Validate("main.d2", strings.NewReader("a: {"), nil)
	require.NoError(t, err)
	require.False(t, report.Valid)
	require.Equal(t, 1, report.ErrorCount)
	require.Zero(t, report.WarningCount)
	require.Len(t, report.Diagnostics, 1)
	require.Equal(t, "error", report.Diagnostics[0].Severity)
	require.Equal(t, "main.d2", report.Diagnostics[0].File)

	const mixed = "*: {&shape: oval; !&shape: oval; style.fill: gold}\na.style.opacity: 7"
	report, err = d2compiler.Validate("main.d2", strings.NewReader(mixed), nil)
	require.NoError(t, err)
	require.False(t, report.Valid)
	require.Equal(t, 1, report.ErrorCount)
	require.Equal(t, 1, report.WarningCount)
	require.Len(t, report.Diagnostics, 2)
	require.Equal(t, "contradictory-glob-filters", report.Diagnostics[0].Code)
	require.Equal(t, "warning", report.Diagnostics[0].Severity)
	require.Equal(t, "error", report.Diagnostics[1].Severity)
	require.Equal(t, 2, report.Diagnostics[1].Line)
}

func TestEnableWarning(t *testing.T) {
	const src = "a.style.fill: red\na.style.fill: blue\nnever*.style.fill: pink"
	opts := d2compiler.CompileOptions{Context: t.Context()}
	before := opts
	require.ErrorContains(t, opts.EnableWarning("typo"), "typo")
	require.Equal(t, before, opts)
	for _, tt := range []struct {
		enable string
		codes  []string
	}{
		{"", nil},
		{"unmatched-glob", []string{"unmatched-glob"}},
		{"overwritten-style", []string{"overwritten-style", "unmatched-glob"}},
		{"unmatched-glob", []string{"overwritten-style", "unmatched-glob"}},
	} {
		if tt.enable != "" {
			require.NoError(t, opts.EnableWarning(tt.enable))
		}
		before := opts
		report, err := d2compiler.Validate("main.d2", strings.NewReader(src), &opts)
		require.NoError(t, err)
		require.True(t, report.Valid)
		require.Zero(t, report.ErrorCount)
		require.Equal(t, len(tt.codes), report.WarningCount)
		var codes []string
		for _, d := range report.Diagnostics {
			codes = append(codes, d.Code)
		}
		require.Equal(t, tt.codes, codes)
		require.Equal(t, before, opts)
	}
}

func TestValidatePositions(t *testing.T) {
	const src = `"😀"; a -> b: {width: 6}`
	encoded, err := unicode.UTF16(unicode.LittleEndian, unicode.UseBOM).NewEncoder().Bytes([]byte(src))
	require.NoError(t, err)
	for _, tc := range []struct {
		name     string
		data     []byte
		utf16Pos bool
		start    int
		end      int
	}{
		{"utf8", []byte(src), false, 18, 26},
		{"utf8 as UTF-16 positions", []byte(src), true, 16, 24},
		{"utf16le", encoded, false, 18, 26},
		{"utf16le as UTF-16 positions", encoded, true, 16, 24},
	} {
		t.Run(tc.name, func(t *testing.T) {
			opts := &d2compiler.CompileOptions{UTF16Pos: tc.utf16Pos}
			report, err := d2compiler.Validate("entry.d2", bytes.NewReader(tc.data), opts)
			require.NoError(t, err)
			require.True(t, report.Valid)
			require.Len(t, report.Diagnostics, 1)
			d := report.Diagnostics[0]
			require.Equal(t, "inapplicable-edge-attribute", d.Code)
			require.Equal(t, "entry.d2", d.File)
			require.Equal(t, []int{1, tc.start, 1, tc.end}, []int{d.Line, d.Column, d.EndLine, d.EndColumn})
		})
	}

	utf16Import, err := unicode.UTF16(unicode.LittleEndian, unicode.UseBOM).NewEncoder().Bytes([]byte(`"😀"; direction: LR`))
	require.NoError(t, err)
	files := fstest.MapFS{"child.d2": {Data: utf16Import}}
	for _, tc := range []struct {
		utf16Pos bool
		column   int
	}{{false, 20}, {true, 18}} {
		opts := &d2compiler.CompileOptions{FS: files, UTF16Pos: tc.utf16Pos}
		report, err := d2compiler.Validate("entry.d2", strings.NewReader("...@child"), opts)
		require.NoError(t, err)
		require.False(t, report.Valid)
		require.Len(t, report.Diagnostics, 1)
		d := report.Diagnostics[0]
		require.Equal(t, "child.d2", d.File)
		require.Equal(t, tc.column, d.Column)
		require.Equal(t, tc.column+2, d.EndColumn)
	}
}

func TestValidateCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	report, err := d2compiler.Validate("entry.d2", strings.NewReader("a: {"), &d2compiler.CompileOptions{Context: ctx})
	require.ErrorIs(t, err, context.Canceled)
	require.Equal(t, d2compiler.ValidationReport{}, report)
}
