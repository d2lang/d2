package d2cli

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/d2lang/d2/d2compiler"
	"github.com/d2lang/d2/d2format"
	"github.com/d2lang/d2/d2graph"
	"github.com/d2lang/d2/d2layouts/d2talalayout"
	"github.com/d2lang/d2/d2lib"
	"github.com/d2lang/d2/d2lint"
	"github.com/d2lang/d2/d2parser"
	"github.com/d2lang/d2/internal/log"
	"github.com/d2lang/d2/lib/localfile"
	"github.com/d2lang/d2/lib/textmeasure"
)

func TestOfficialSkillMetadataAndSize(t *testing.T) {
	t.Parallel()

	skillRoot := filepath.Join("..", "..", "skills", "d2")
	raw, err := os.ReadFile(filepath.Join(skillRoot, "SKILL.md"))
	require.NoError(t, err)

	// Keep the always-loaded SKILL.md concise; move deeper reference material to references/.
	const maxSkillBytes = 12 << 10
	require.LessOrEqual(t, len(raw), maxSkillBytes,
		"skills/d2/SKILL.md should stay concise (<= 12KB)")

	content := string(raw)
	require.True(t, strings.HasPrefix(content, "---\n"), "SKILL.md must start with YAML frontmatter")
	frontmatter, body, ok := strings.Cut(strings.TrimPrefix(content, "---\n"), "\n---\n")
	require.True(t, ok, "SKILL.md frontmatter must be closed with ---")
	require.Contains(t, frontmatter, "name: d2")
	require.Contains(t, frontmatter, "description:")
	require.Contains(t, frontmatter, "license: MPL-2.0")

	// Every referenced file under references/ must exist.
	refRe := regexp.MustCompile("`(references/[a-zA-Z0-9._-]+\\.md)`")
	refs := refRe.FindAllStringSubmatch(body, -1)
	require.NotEmpty(t, refs, "SKILL.md should route to at least one reference file")
	for _, m := range refs {
		refPath := filepath.Join(skillRoot, filepath.FromSlash(m[1]))
		info, err := os.Stat(refPath)
		require.NoError(t, err, "referenced file %s must exist", m[1])
		require.False(t, info.IsDir())
	}
}

func TestOfficialSkillExamplesCompileAndLint(t *testing.T) {
	t.Parallel()

	skillRoot := filepath.Join("..", "..", "skills", "d2")
	fenceRe := regexp.MustCompile("(?ms)^```d2\\n(.*?)^```$")

	ruler, err := textmeasure.NewRuler()
	require.NoError(t, err)

	compiled := 0
	motionChecked := 0
	err = filepath.WalkDir(skillRoot, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".md") {
			return err
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for i, match := range fenceRe.FindAllStringSubmatch(string(raw), -1) {
			compiled++
			src := match[1]
			name := fmt.Sprintf("%s#%d.d2", filepath.Base(path), i+1)

			// Validate syntax and opt-in source warnings.
			report, err := d2compiler.Validate(name, strings.NewReader(src), &d2compiler.CompileOptions{
				FS:                   localfile.Policy{},
				WarnUnmatchedGlob:    true,
				WarnOverwrittenStyle: true,
			})
			require.NoError(t, err, "snippet %s validation errored:\n%s", name, src)
			require.True(t, report.Valid, "snippet %s invalid (%+v):\n%s", name, report.Diagnostics, src)
			require.Zero(t, report.ErrorCount, "snippet %s had errors (%+v):\n%s", name, report.Diagnostics, src)
			require.Zero(t, report.WarningCount, "snippet %s had warnings (%+v):\n%s", name, report.Diagnostics, src)

			// Verify formatting matches d2 fmt.
			ast, err := d2parser.Parse(name, strings.NewReader(src), nil)
			require.NoError(t, err, "snippet %s parse failed", name)
			require.Equal(t, d2format.Format(ast), src, "snippet %s is not formatted with d2 fmt", name)

			// Run full motion lint on animated examples.
			if strings.Contains(src, "animate-interval:") {
				motionChecked++
				engine := "tala"
				diagram, graph, err := d2lib.Compile(log.WithDefault(t.Context()), src, &d2lib.CompileOptions{
					InputPath:     name,
					FS:            localfile.Policy{},
					AnimateTweens: new(true),
					Layout:        &engine,
					Ruler:         ruler,
					LayoutResolver: func(string) (d2graph.LayoutGraph, error) {
						return func(ctx context.Context, g *d2graph.Graph) error {
							return d2talalayout.Layout(ctx, g, nil)
						}, nil
					},
				})
				require.NoError(t, err, "animated snippet %s failed layout compile", name)
				interval, err := motionReviewInterval(diagram.Config, nil)
				require.NoError(t, err, "animated snippet %s invalid interval", name)
				findings, err := d2lint.Motion(t.Context(), diagram, graph, interval)
				require.NoError(t, err, "animated snippet %s motion lint errored", name)
				require.Empty(t, findings, "animated snippet %s had motion lint findings: %+v", name, findings)
			}
		}
		return nil
	})
	require.NoError(t, err)
	require.GreaterOrEqual(t, compiled, 8, "expected compiled D2 examples across skills/d2/")
	require.GreaterOrEqual(t, motionChecked, 1, "expected at least one animated example verified with d2lint.Motion")
}
