package d2cli

import (
	"bytes"
	"testing"
)

func TestSequencePadding(t *testing.T) {
	const seq = "shape: sequence-diagram\na -> b: Example"
	render := func(ext, src string, env []string, flags ...string) []byte {
		t.Helper()
		out, err := imageCLIWithEnv(t, t.TempDir(), src, env, append(flags, "--stdout-format="+ext, "-")...)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	for _, ext := range []string{"svg", "png"} {
		t.Run(ext, func(t *testing.T) {
			if !bytes.Equal(render(ext, seq, nil), render(ext, seq, nil, "--pad=24")) {
				t.Fatal("expected 24px default")
			}
			zero := render(ext, seq, nil, "--pad=0")
			wide := render(ext, seq, nil, "--pad=100")
			if bytes.Equal(zero, wide) {
				t.Fatal("explicit pad was ignored")
			}
			if !bytes.Equal(zero, render(ext, "vars.d2-config.pad: 0\n"+seq, nil)) {
				t.Fatal("source padding was ignored")
			}
			if !bytes.Equal(wide, render(ext, seq, []string{"D2_PAD=100"})) {
				t.Fatal("environment padding was ignored")
			}
		})
	}
}
