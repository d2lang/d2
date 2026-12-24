//go:build !d2nomcp

package d2cli

import (
	"cmp"
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/d2lang/d2/d2ast"
	"github.com/d2lang/d2/d2compiler"
	"github.com/d2lang/d2/d2format"
	"github.com/d2lang/d2/d2parser"
	"github.com/d2lang/d2/internal/xsort"
)

type checkInfo struct {
	mcpStatus
	Shapes      *int    `json:"shapes,omitempty"`
	Connections *int    `json:"connections,omitempty"`
	Formatted   *string `json:"formatted,omitempty"`
	Changed     *bool   `json:"changed,omitempty"`
}

func (s *mcpServer) check(ctx context.Context, _ *mcp.CallToolRequest, in *checkInput) (*mcp.CallToolResult, any, error) {
	if in.Layout != "" && !isBuiltinLayout(in.Layout) {
		return mcpFailure(layoutNotFound(in.Layout).Error())
	}
	opts := d2compiler.CompileOptions{FS: s.sources, CheckSourceWarnings: true, WarningLayout: strings.ToLower(in.Layout)}
	s.limits.applyCompiler(&opts)
	for _, name := range in.Warn {
		if err := opts.EnableWarning(name); err != nil {
			return mcpFailure(err.Error())
		}
	}
	source, path, msg := s.resolveInput(in.Source, in.Path)
	if msg != "" {
		return mcpFailure(msg)
	}

	info := checkInfo{mcpStatus: mcpStatus{OK: true, Diagnostics: []mcpDiagnostic{}, Warnings: []string{}}}
	if in.Fmt {
		// Formatting uses the original AST even if semantic compilation fails.
		if ast, err := d2parser.ParseContext(ctx, path, strings.NewReader(source), nil); err == nil {
			formatted := d2format.Format(ast)
			info.Formatted, info.Changed = &formatted, new(formatted != source)
		}
	}

	opts.Context = d2compiler.WithWarningHandler(ctx, func(w d2ast.Error) {
		d := mcpSourceDiagnostic(w, "warning")
		info.Diagnostics = append(info.Diagnostics, d)
		info.Warnings = append(info.Warnings, fmt.Sprintf("%s:%d:%d: [%s] %s", filepath.Base(d.File), d.Line, d.Column, d.Code, d.Message))
	})
	g, _, err := d2compiler.Compile(path, strings.NewReader(source), &opts)
	if err != nil {
		result, status := mcpCompileError(err, "check")
		info.OK = false
		info.Diagnostics = append(status.Diagnostics, info.Diagnostics...)
		if len(info.Warnings) > 0 {
			xsort.SharedStableFunc(info.Diagnostics, func(a, b mcpDiagnostic) int {
				return cmp.Or(cmp.Compare(a.File, b.File), cmp.Compare(a.Line, b.Line),
					cmp.Compare(a.Column, b.Column), cmp.Compare(a.Code, b.Code))
			})
			result.Content = append(result.Content, mcpText(strings.Join(info.Warnings, "\n")))
		}
		return result, info, nil
	}
	info.Shapes, info.Connections = new(len(g.Objects)), new(len(g.Edges))
	summary := fmt.Sprintf("No errors. %s, %s.", plural(*info.Shapes, "shape"), plural(*info.Connections, "connection"))
	if len(info.Warnings) > 0 {
		summary += " " + plural(len(info.Warnings), "warning") + ":\n" + strings.Join(info.Warnings, "\n")
	}
	content := []mcp.Content{mcpText(summary)}
	if info.Changed != nil && *info.Changed {
		content = append(content, mcpText(*info.Formatted))
	}
	return &mcp.CallToolResult{Content: content}, info, nil
}
