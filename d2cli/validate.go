package d2cli

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/d2compiler"
	"github.com/d2lang/d2/d2parser"
	"github.com/d2lang/util-go/xmain"
)

type validationDiagnostic struct {
	Severity  string `json:"severity"`
	Code      string `json:"code,omitempty"`
	File      string `json:"file,omitempty"`
	Line      int    `json:"line,omitempty"`
	Column    int    `json:"column,omitempty"`
	EndLine   int    `json:"end_line,omitempty"`
	EndColumn int    `json:"end_column,omitempty"`
	Message   string `json:"message"`
}

type validationReport struct {
	Version      string                 `json:"format_version"`
	Valid        bool                   `json:"valid"`
	ErrorCount   int                    `json:"error_count"`
	WarningCount int                    `json:"warning_count"`
	Diagnostics  []validationDiagnostic `json:"diagnostics"`
}

func diagnostic(severity string, d d2ast.Error) validationDiagnostic {
	return validationDiagnostic{
		Severity: severity, Code: d.Code, File: d.Range.Path,
		Line: d.Range.Start.Line + 1, Column: d.Range.Start.Column + 1,
		EndLine: d.Range.End.Line + 1, EndColumn: d.Range.End.Column + 1,
		Message: strings.TrimPrefix(d.Message, d.Range.String()+": "),
	}
}

func validateCmd(ctx context.Context, ms *xmain.State, jsonOutput bool, maxWarnings int, opts d2compiler.CompileOptions) error {
	args := ms.Opts.Flags.Args()[1:]
	if len(args) != 1 {
		return xmain.UsageErrorf("validate requires one input file or - for stdin")
	}
	inputPath := args[0]
	if inputPath != "-" {
		inputPath = ms.AbsPath(inputPath)
	}
	input, err := ms.ReadPath(inputPath)
	if err != nil {
		return err
	}

	var warnings []d2ast.Error
	ctx = d2compiler.WithWarningHandler(ctx, func(w d2ast.Error) { warnings = append(warnings, w) })
	opts.Context = ctx
	opts.FS = localFilesFromContext(ctx)
	_, _, compileErr := d2compiler.Compile(inputPath, bytes.NewReader(input), &opts)
	if err := ctx.Err(); err != nil {
		return err
	}
	if jsonOutput {
		diagnostics := make([]validationDiagnostic, 0, len(warnings))
		for _, w := range warnings {
			diagnostics = append(diagnostics, diagnostic("warning", w))
		}
		var parseErr *d2parser.ParseError
		if errors.As(compileErr, &parseErr) {
			for _, e := range parseErr.Errors {
				diagnostics = append(diagnostics, diagnostic("error", e))
			}
		} else if compileErr != nil {
			diagnostics = append(diagnostics, validationDiagnostic{Severity: "error", File: inputPath, Message: compileErr.Error()})
		}
		slices.SortStableFunc(diagnostics, func(a, b validationDiagnostic) int {
			return cmp.Or(cmp.Compare(a.File, b.File), cmp.Compare(a.Line, b.Line),
				cmp.Compare(a.Column, b.Column), cmp.Compare(a.Code, b.Code))
		})
		report := validationReport{
			Version: "1.0", Valid: compileErr == nil, ErrorCount: len(diagnostics) - len(warnings),
			WarningCount: len(warnings), Diagnostics: diagnostics,
		}
		if err := json.NewEncoder(ms.Stdout).Encode(report); err != nil {
			return err
		}
		if compileErr != nil {
			return xmain.ExitError{Code: 1}
		}
	} else {
		for _, w := range warnings {
			ms.Log.Warn.Printf("%s: [%s] %s", w.Range, w.Code, w.Message)
		}
		if compileErr != nil {
			return compileErr
		}
	}
	if maxWarnings >= 0 && len(warnings) > maxWarnings {
		return xmain.ExitErrorf(1, "warning count %d exceeds --max-warnings %d", len(warnings), maxWarnings)
	}
	if !jsonOutput {
		if inputPath == "-" {
			inputPath = "Input"
		}
		_, err = fmt.Fprintf(ms.Stdout, "Success! [%s] is valid D2.\n", inputPath)
	}
	return err
}
