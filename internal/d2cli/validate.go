package d2cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/d2lang/d2/d2compiler"
	"github.com/d2lang/util-go/xmain"
)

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

	opts.Context = ctx
	opts.FS = localFilesFromContext(ctx)
	report, err := d2compiler.Validate(inputPath, bytes.NewReader(input), &opts)
	if err != nil {
		if !jsonOutput || ctx.Err() != nil {
			return withLargeDiagramHint(ctx, err)
		}
		report = d2compiler.ValidationReport{
			Version: "1.0", ErrorCount: 1,
			Diagnostics: []d2compiler.ValidationDiagnostic{{Severity: "error", File: inputPath, Message: err.Error()}},
		}
	}

	if jsonOutput {
		if err := json.NewEncoder(ms.Stdout).Encode(report); err != nil {
			return err
		}
		if !report.Valid {
			return xmain.ExitError{Code: 1}
		}
	} else {
		var sourceErrors []string
		for _, d := range report.Diagnostics {
			location := fmt.Sprintf("%s:%d:%d", d.File, d.Line, d.Column)
			if d.Severity == "warning" {
				ms.Log.Warn.Printf("%s: [%s] %s", location, d.Code, d.Message)
			} else {
				sourceErrors = append(sourceErrors, location+": "+d.Message)
			}
		}
		if !report.Valid {
			return withLargeDiagramHint(ctx, errors.New(strings.Join(sourceErrors, "\n")))
		}
	}
	if maxWarnings >= 0 && report.WarningCount > maxWarnings {
		return xmain.ExitErrorf(1, "warning count %d exceeds --max-warnings %d", report.WarningCount, maxWarnings)
	}
	if !jsonOutput {
		if inputPath == "-" {
			inputPath = "Input"
		}
		_, err = fmt.Fprintf(ms.Stdout, "Success! [%s] is valid D2.\n", inputPath)
	}
	return err
}
