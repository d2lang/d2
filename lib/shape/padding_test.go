package shape

import (
	"testing"

	"github.com/d2lang/d2/lib/geo"
	"github.com/d2lang/d2/lib/label"
)

func TestDefaultPaddingFitsInsideLabelsForAllShapes(t *testing.T) {
	t.Parallel()

	const innerLabelPadding = 5.0
	const minMargin = 2 * label.PADDING // 5px on each side required by PlaceLabels

	shapes := []string{
		SQUARE_TYPE,
		REAL_SQUARE_TYPE,
		CIRCLE_TYPE,
		OVAL_TYPE,
		DIAMOND_TYPE,
		HEXAGON_TYPE,
		CYLINDER_TYPE,
		QUEUE_TYPE,
		CALLOUT_TYPE,
		CLOUD_TYPE,
		DOCUMENT_TYPE,
		PACKAGE_TYPE,
		PAGE_TYPE,
		PARALLELOGRAM_TYPE,
		STORED_DATA_TYPE,
		STEP_TYPE,
		PERSON_TYPE,
		C4_PERSON_TYPE,
	}

	labels := []struct {
		name string
		w, h float64
	}{
		{"short", 20, 19},
		{"medium", 95, 19},
		{"wide", 220, 19},
		{"multiline", 120, 56},
		{"tall", 36, 90},
	}

	for _, typ := range shapes {
		for _, lbl := range labels {
			t.Run(typ+"/"+lbl.name, func(t *testing.T) {
				contentW := lbl.w + innerLabelPadding
				contentH := lbl.h + innerLabelPadding
				probe := NewShape(typ, geo.NewBox(geo.NewPoint(0, 0), contentW, contentH))
				px, py := probe.GetDefaultPadding()
				if px < minMargin || py < minMargin {
					t.Fatalf("%s default padding (%v, %v) is below minimum inside margin %v", typ, px, py, minMargin)
				}

				w, h := probe.GetDimensionsToFit(contentW, contentH, px, py)
				if typ == PERSON_TYPE {
					// d2graph.Object.SizeToContent sizes non-grid person to content+padding
					// before applying LimitAR; verify its direct dimensions too.
					w, h = LimitAR(contentW+px, contentH+py, PERSON_AR_LIMIT)
				}
				fitted := NewShape(typ, geo.NewBox(geo.NewPoint(0, 0), w, h))
				if typ == CLOUD_TYPE {
					ib := probe.GetInnerBoxForContent(contentW, contentH)
					fitted.SetInnerBoxAspectRatio(ib.Width / ib.Height)
				}
				inner := fitted.GetInnerBox()
				if typ == PERSON_TYPE {
					// Person labels default outside-bottom; only verify padding itself above.
					return
				}
				if inner.Width+1e-6 < lbl.w+minMargin || inner.Height+1e-6 < lbl.h+minMargin {
					t.Fatalf("%s (%vx%v) inner box %.2fx%.2f cannot fit label %.0fx%.0f with %v padding",
						typ, w, h, inner.Width, inner.Height, lbl.w, lbl.h, minMargin)
				}
			})
		}
	}
}

func TestClassicAspectRatioShapesPreservePadding(t *testing.T) {
	t.Parallel()

	cyl := NewShape(CYLINDER_TYPE, geo.NewBox(geo.NewPoint(0, 0), 100, 100))
	if px, py := cyl.GetDefaultPadding(); px != 40 || py != 20 {
		t.Fatalf("cylinder default padding = (%v, %v), want (40, 20)", px, py)
	}
	q := NewShape(QUEUE_TYPE, geo.NewBox(geo.NewPoint(0, 0), 100, 100))
	if px, py := q.GetDefaultPadding(); px != 20 || py != 40 {
		t.Fatalf("queue default padding = (%v, %v), want (20, 40)", px, py)
	}
	p := NewShape(PERSON_TYPE, geo.NewBox(geo.NewPoint(0, 0), 100, 100))
	if px, py := p.GetDefaultPadding(); px != 10 || py != 40 {
		t.Fatalf("person default padding = (%v, %v), want (10, 40)", px, py)
	}
}
