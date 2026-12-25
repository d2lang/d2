package svgframe

import (
	"fmt"
	"image"
	"math"
	"testing"
)

func TestReadViewBox(t *testing.T) {
	for _, tc := range []struct {
		viewBox string
		want    image.Rectangle
		ok      bool
	}{
		{"0 0 0 0", image.Rectangle{}, true},
		{"-101 -87 1280 720", image.Rect(-101, -87, 1179, 633), true},
		{fmt.Sprintf("%d %d %d 1", math.MinInt, math.MinInt, math.MaxInt), image.Rect(math.MinInt, math.MinInt, -1, math.MinInt+1), true},
		{fmt.Sprintf("1 0 %d 1", math.MaxInt), image.Rectangle{}, false},
		{"0 0 -1 1", image.Rectangle{}, false},
		{"0 0 1 -1", image.Rectangle{}, false},
		{"0 0 1", image.Rectangle{}, false},
		{"0 0 1.5 1", image.Rectangle{}, false},
		{"0,0,1,1", image.Rectangle{}, false},
		{"99999999999999999999 0 1 1", image.Rectangle{}, false},
		{"", image.Rectangle{}, false},
	} {
		frame, ok := Read(fmt.Appendf(nil, `<g class="d2-123 d2-svg" width="1" height="1" viewBox="%s"><svg viewBox="9 9 9 9"/></g>`, tc.viewBox))
		if ok != tc.ok || frame.ViewBox != tc.want || ok && frame.MasterID != "d2-123" {
			t.Errorf("Read of viewBox %q = %+v, %t, want %v, %t", tc.viewBox, frame, ok, tc.want, tc.ok)
		}
		var x, y, w, h int
		if _, err := fmt.Sscanf(tc.viewBox, "%d %d %d %d", &x, &y, &w, &h); ok && (err != nil || frame.ViewBox != image.Rect(x, y, x+w, y+h)) {
			t.Errorf("fmt.Sscanf reads viewBox %q differently: %d %d %d %d, %v", tc.viewBox, x, y, w, h, err)
		}
	}
}
