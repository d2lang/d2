package d2cli

import (
	"bytes"
	"encoding/base64"
	"encoding/xml"
	"errors"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/d2lang/d2/d2compiler"
	"github.com/d2lang/d2/d2renderers/d2svg"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/localfile"
)

func TestTrackedFSHonorsLocalFilePolicy(t *testing.T) {
	root := t.TempDir()
	inside := filepath.Join(root, "inside.d2")
	if err := os.WriteFile(inside, []byte("inside"), 0o600); err != nil {
		t.Fatal(err)
	}
	outsideRoot := t.TempDir()
	outside := filepath.Join(outsideRoot, "outside.d2")
	if err := os.WriteFile(outside, []byte("outside"), 0o600); err != nil {
		t.Fatal(err)
	}

	rooted, err := localfile.Rooted(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = rooted.Close() })
	tracked := trackedFS{localFiles: rooted}
	file, err := tracked.Open(inside)
	if err != nil {
		t.Fatalf("open rooted regular file: %v", err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	if len(tracked.opened) != 1 || tracked.opened[0] != inside {
		t.Fatalf("tracked opens = %q, want [%q]", tracked.opened, inside)
	}

	if _, err := tracked.Open(outside); !errors.Is(err, localfile.ErrDenied) {
		t.Fatalf("outside-root Open error = %v, want localfile.ErrDenied", err)
	}
	if _, err := tracked.Open(root); err == nil {
		t.Fatal("trackedFS accepted a directory")
	}
	if len(tracked.opened) != 1 {
		t.Fatalf("failed opens were tracked: %q", tracked.opened)
	}

	var denied trackedFS
	if _, err := denied.Open(inside); !errors.Is(err, localfile.ErrDenied) {
		t.Fatalf("zero-policy Open error = %v, want localfile.ErrDenied", err)
	}

	trusted := trackedFS{localFiles: localfile.Unrestricted()}
	file, err = trusted.Open(outside)
	if err != nil {
		t.Fatalf("trusted CLI Open error = %v", err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	if len(trusted.opened) != 1 || trusted.opened[0] != outside {
		t.Fatalf("trusted tracked opens = %q, want [%q]", trusted.opened, outside)
	}
}

func TestWatchResolvesImportsRelativeToEntryFile(t *testing.T) {
	root := t.TempDir()
	entry := filepath.Join(root, "diagrams", "main.d2")
	dep := filepath.Join(root, "shared", "library.d2")
	if err := os.Mkdir(filepath.Dir(dep), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dep, []byte("database"), 0600); err != nil {
		t.Fatal(err)
	}
	fs := &trackedFS{localFiles: localfile.Unrestricted()}
	_, _, err := d2compiler.Compile(entry, strings.NewReader("...@../shared/library"), &d2compiler.CompileOptions{FS: fs})
	if err != nil {
		t.Fatal(err)
	}
	if len(fs.opened) != 1 || fs.opened[0] != dep {
		t.Fatalf("watched imports = %v, want %v", fs.opened, dep)
	}
}

func TestVideoWatchPreviewUsesFirstFrame(t *testing.T) {
	var preview []byte
	var sent int
	scale := 2.
	emit := withVideoWatchPreview(t.Context(), &scale, "#320000ff", &preview, func(_ image.Image, repeats int) error {
		sent += repeats
		return nil
	})
	frame := image.NewNRGBA(image.Rect(0, 0, 4, 2))
	frame.SetNRGBA(0, 0, color.NRGBA{R: 50, A: 255})
	if err := emit(frame, 2); err != nil {
		t.Fatal(err)
	}
	frame.SetNRGBA(0, 0, color.NRGBA{B: 100, A: 255})
	if err := emit(frame, 3); err != nil {
		t.Fatal(err)
	}
	var document struct {
		Inner struct {
			Class  string `xml:"class,attr"`
			Width  int    `xml:"width,attr"`
			Height int    `xml:"height,attr"`
			Rect   struct {
				Fill string `xml:"fill,attr"`
			} `xml:"rect"`
			Image struct {
				Href string `xml:"href,attr"`
			} `xml:"image"`
		} `xml:"svg"`
	}
	if err := xml.Unmarshal(preview, &document); err != nil {
		t.Fatal(err)
	}
	if sent != 5 || document.Inner.Class != "d2-svg" || document.Inner.Width != 2 || document.Inner.Height != 1 || document.Inner.Rect.Fill != "#320000ff" {
		t.Fatalf("sent %d frames with watch preview %+v", sent, document.Inner)
	}
	packed, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(document.Inner.Image.Href, "data:image/png;base64,"))
	if err != nil {
		t.Fatal(err)
	}
	picture, err := png.Decode(bytes.NewReader(packed))
	if err != nil {
		t.Fatal(err)
	}
	if pixel := color.NRGBAModel.Convert(picture.At(0, 0)); pixel != (color.NRGBA{R: 50, A: 255}) {
		t.Fatalf("watch preview pixel = %v", pixel)
	}
}

// The page around the preview takes this color, as it takes the color of the
// background in an SVG.
func TestVideoWatchPreviewFill(t *testing.T) {
	theme, override := int64(200), "#123"
	for _, tc := range []struct {
		fill, want string
		opts       d2svg.RenderOpts
	}{
		{fill: d2target.BG_COLOR, want: "#ffffffff"},
		{fill: d2target.BG_COLOR, opts: d2svg.RenderOpts{ThemeID: &theme}, want: "#1e1e2eff"},
		{fill: d2target.BG_COLOR, opts: d2svg.RenderOpts{ThemeOverrides: &d2target.ThemeOverrides{N7: &override}}, want: "#112233ff"},
		{fill: "navy", want: "#000080ff"},
		{fill: "rgba(255, 0, 0, 0.5)", want: "#ff000080"},
		{fill: "transparent", want: "#00000000"},
		{fill: "linear-gradient(#f00, #00f)", want: "none"},
	} {
		// The folder has no picture of its own, so the first step is the preview.
		root, step := simpleRasterDiagramWithSize(11, 11), simpleRasterDiagramWithSize(11, 11)
		root.IsFolderOnly, root.Root.Fill, step.Root.Fill = true, "lime", tc.fill
		root.Steps = []*d2target.Diagram{step}
		plan, err := planVideo(root, 1000, gifLayerOptions{}, 0)
		if err != nil {
			t.Fatal(err)
		}
		if got := plan.previewFill(tc.opts); got != tc.want {
			t.Errorf("preview fill for %q = %s, want %s", tc.fill, got, tc.want)
		}
	}
}
