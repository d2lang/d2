package sequencediagram_test

import (
	"math"
	"testing"

	"github.com/d2lang/d2/d2exporter"
	"github.com/d2lang/d2/d2target"
	"github.com/d2lang/d2/lib/label"
)

func TestStandaloneMessageIcon(t *testing.T) {
	for _, msg := range []string{
		"App -> Vault: {icon: ./logo.svg; icon.near: outside-top-left}",
		"App -> Vault: {icon: ./logo.svg; icon.near: outside-bottom-center}",
		"Vault -> App: {icon: ./logo.svg; icon.near: outside-top-right}",
		"App <- Vault: {icon: ./logo.svg; icon.near: outside-bottom-center; height: 40}",
		"App -> Vault: {icon: ./logo.svg; source-arrowhead: key}",
		"App -- App: {icon: ./logo.svg; icon.near: outside-bottom-center}",
		"App -> App: {icon: ./logo.svg; icon.near: outside-top-left}",
		"App <- App: {icon: ./logo.svg; icon.near: outside-bottom-left}",
	} {
		t.Run(msg, func(t *testing.T) {
			const actors = "layout.numbered: false\nApp; Vault\n"
			g := compile(t, actors+msg+"\nVault -> App: Signed")
			finiteBounds(t, g)
			es := messages(g)
			c := d2exporter.ToConnection(es[0], nil)
			icon, size := c.GetIconPosition(), float64(c.IconSize())
			header := obj(t, g, "App")
			next := d2exporter.ToConnection(es[1], nil)
			if c.HasLabel() || icon.Y < header.TopLeft.Y+header.Height+12 || icon.Y+size+12 > next.GetLabelTopLeft().Y+.5 {
				t.Fatalf("icon at %v needs clearance from header %v and next caption %v", icon, header.Box, next.GetLabelTopLeft())
			}
			framed := compile(t, actors+"f: {shape: edge-group; "+msg+"}")
			frame := obj(t, framed, "f")
			c = d2exporter.ToConnection(messages(framed)[0], nil)
			p := c.GetIconPosition()
			if p.Y < frame.TopLeft.Y+10 || p.Y+size > frame.TopLeft.Y+frame.Height-10 ||
				p.X < frame.TopLeft.X+10 || p.X+size > frame.TopLeft.X+frame.Width-10 {
				t.Fatalf("icon at %v must fit inside %v with its inset", p, frame.Box)
			}
		})
	}
}

func TestLocalWaitIcon(t *testing.T) {
	for _, style := range []string{"icon: ./logo.svg", "icon.shape: diamond"} {
		g := compile(t, "Web -> Jobs: Submit\nJobs -- Jobs: Retry in 5s {"+style+"}\nJobs -> Web: Done")
		es := messages(g)
		c := d2exporter.ToConnection(es[1], nil)
		icon, text := c.GetIconPosition(), c.GetLabelTopLeft()
		left, right := icon.X, text.X+float64(c.LabelWidth)
		size := float64(c.IconSize())
		if math.Abs(text.X-left-size-d2target.CONNECTION_ICON_LABEL_GAP) > .5 ||
			math.Abs((left+right)/2-obj(t, g, "Jobs").Center().X) > .5 ||
			math.Abs(left-c.Route[0].X-24) > .5 || math.Abs(c.Route[1].X-right-24) > .5 {
			t.Errorf("wait at %g..%g is off center on %v", left, right, c.Route)
		}
		next := d2exporter.ToConnection(es[2], nil)
		if c.SequenceNumber != 0 || next.SequenceNumber != 2 || icon.Y+size+12 > next.GetLabelTopLeft().Y+.5 {
			t.Errorf("wait icon at %v must clear the second message at %v", icon, next.GetLabelTopLeft())
		}
	}
	g := compile(t, "Jobs -- Jobs: Retry {icon: ./logo.svg; label.near: center-right}")
	c := d2exporter.ToConnection(messages(g)[0], nil)
	if c.LabelPosition != label.InsideMiddleRight.String() {
		t.Errorf("explicit wait position changed to %v", c.LabelPosition)
	}
}
