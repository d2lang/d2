package d2compiler

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/d2parser"
	"github.com/d2lang/d2/internal/xsort"
)

// ValidationDiagnostic locates a finding in the input or an import. Lines and
// columns start at one, and the end is exclusive. Columns use UTF-8 bytes by
// default, or UTF-16 code units when CompileOptions.UTF16Pos is set.
type ValidationDiagnostic struct {
	Severity  string `json:"severity"`
	Code      string `json:"code,omitempty"`
	File      string `json:"file,omitempty"`
	Line      int    `json:"line,omitempty"`
	Column    int    `json:"column,omitempty"`
	EndLine   int    `json:"end_line,omitempty"`
	EndColumn int    `json:"end_column,omitempty"`
	Message   string `json:"message"`
}

// ValidationReport is the versioned result returned by Validate.
type ValidationReport struct {
	Version      string                 `json:"format_version"`
	Valid        bool                   `json:"valid"`
	ErrorCount   int                    `json:"error_count"`
	WarningCount int                    `json:"warning_count"`
	Diagnostics  []ValidationDiagnostic `json:"diagnostics"`
}

func diagnostic(severity string, d d2ast.Error) ValidationDiagnostic {
	return ValidationDiagnostic{
		Severity: severity, Code: d.Code, File: d.Range.Path,
		Line: d.Range.Start.Line + 1, Column: d.Range.Start.Column + 1,
		EndLine: d.Range.End.Line + 1, EndColumn: d.Range.End.Column + 1,
		Message: strings.TrimPrefix(d.Message, d.Range.String()+": "),
	}
}

// EnableWarning enables a named optional rule. Validate also runs the default rules.
func (opts *CompileOptions) EnableWarning(name string) error {
	switch name {
	case "unmatched-glob":
		opts.WarnUnmatchedGlob = true
	case "overwritten-style":
		opts.WarnOverwrittenStyle = true
	default:
		return fmt.Errorf("unknown opt-in warning %q (choose unmatched-glob or overwritten-style)", name)
	}
	return nil
}

// Validate checks a source file without layout or rendering. Source errors are
// returned in a report with Valid false. Cancellation and failures without a
// source diagnostic return an error. Warnings are collected in the report.
func Validate(path string, r io.Reader, opts *CompileOptions) (ValidationReport, error) {
	var config CompileOptions
	if opts != nil {
		config = *opts
	}
	if config.Context == nil {
		config.Context = context.Background()
	}
	report := ValidationReport{Version: "1.0", Diagnostics: []ValidationDiagnostic{}}
	config.CheckSourceWarnings = true
	config.Context = WithWarningHandler(config.Context, func(w d2ast.Error) {
		report.Diagnostics = append(report.Diagnostics, diagnostic("warning", w))
		report.WarningCount++
	})
	_, _, err := Compile(path, r, &config)
	if ctxErr := config.Context.Err(); ctxErr != nil {
		return ValidationReport{}, ctxErr
	}
	report.Valid = err == nil
	if err != nil {
		var sourceErrors *d2parser.ParseError
		var sourceError d2ast.Error
		switch {
		case errors.As(err, &sourceErrors):
			for _, e := range sourceErrors.Errors {
				report.Diagnostics = append(report.Diagnostics, diagnostic("error", e))
			}
		case errors.As(err, &sourceError):
			report.Diagnostics = append(report.Diagnostics, diagnostic("error", sourceError))
		default:
			return ValidationReport{}, err
		}
		report.ErrorCount = len(report.Diagnostics) - report.WarningCount
	}
	xsort.SharedStableFunc(report.Diagnostics, func(a, b ValidationDiagnostic) int {
		return cmp.Or(cmp.Compare(a.File, b.File), cmp.Compare(a.Line, b.Line), cmp.Compare(a.Column, b.Column), cmp.Compare(a.Code, b.Code))
	})
	return report, nil
}
