package xapng

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
	"testing"
)

type decodedFrame struct {
	img   *image.RGBA // Composited canvas after this frame.
	delay float64     // Seconds.
}

// decode is a minimal APNG reader for frames using dispose NONE. It also verifies chunk CRCs and sequence numbers.
func decode(t *testing.T, data []byte) (frames []decodedFrame, plays uint32) {
	t.Helper()
	if !bytes.HasPrefix(data, pngSignature) {
		t.Fatal("missing PNG signature")
	}
	// The default image must still decode as an ordinary PNG.
	if _, err := png.Decode(bytes.NewReader(data)); err != nil {
		t.Fatalf("static fallback: %v", err)
	}
	b := data[len(pngSignature):]
	var ihdr []byte
	var canvas *image.RGBA
	var numFrames uint32
	var seq uint32
	type pending struct {
		rect  image.Rectangle
		delay float64
		op    draw.Op
		data  []byte
	}
	var cur *pending
	flush := func() {
		if cur == nil {
			return
		}
		h := bytes.Clone(ihdr)
		binary.BigEndian.PutUint32(h[0:], uint32(cur.rect.Dx()))
		binary.BigEndian.PutUint32(h[4:], uint32(cur.rect.Dy()))
		var buf bytes.Buffer
		buf.Write(pngSignature)
		writeChunk(&buf, "IHDR", h)
		writeChunk(&buf, "IDAT", cur.data)
		writeChunk(&buf, "IEND", nil)
		img, err := png.Decode(&buf)
		if err != nil {
			t.Fatalf("frame %d: %v", len(frames), err)
		}
		draw.Draw(canvas, cur.rect, img, image.Point{}, cur.op)
		frames = append(frames, decodedFrame{img: clone(canvas), delay: cur.delay})
		cur = nil
	}
	for len(b) > 0 {
		n := binary.BigEndian.Uint32(b)
		typ := string(b[4:8])
		body := b[8 : 8+n]
		if crc32.ChecksumIEEE(b[4:8+n]) != binary.BigEndian.Uint32(b[8+n:]) {
			t.Fatalf("%s: bad CRC", typ)
		}
		b = b[12+n:]
		switch typ {
		case "IHDR":
			ihdr = bytes.Clone(body)
			canvas = image.NewRGBA(image.Rect(0, 0, int(binary.BigEndian.Uint32(body)), int(binary.BigEndian.Uint32(body[4:]))))
		case "acTL":
			numFrames = binary.BigEndian.Uint32(body)
			plays = binary.BigEndian.Uint32(body[4:])
		case "fcTL":
			flush()
			if got := binary.BigEndian.Uint32(body); got != seq {
				t.Fatalf("fcTL sequence %d, want %d", got, seq)
			}
			seq++
			w, h := int(binary.BigEndian.Uint32(body[4:])), int(binary.BigEndian.Uint32(body[8:]))
			x, y := int(binary.BigEndian.Uint32(body[12:])), int(binary.BigEndian.Uint32(body[16:]))
			num, den := binary.BigEndian.Uint16(body[20:]), binary.BigEndian.Uint16(body[22:])
			if body[24] != 0 || body[25] > 1 {
				t.Fatalf("unexpected dispose/blend ops %d/%d", body[24], body[25])
			}
			op := draw.Src
			if body[25] == 1 {
				op = draw.Over
			}
			r := image.Rect(x, y, x+w, y+h)
			if !r.In(canvas.Rect) || r.Empty() {
				t.Fatalf("frame region %v outside canvas %v", r, canvas.Rect)
			}
			cur = &pending{rect: r, delay: float64(num) / float64(den), op: op}
		case "IDAT":
			if cur == nil || len(frames) != 0 {
				t.Fatal("IDAT must belong to the first frame")
			}
			cur.data = append(cur.data, body...)
		case "fdAT":
			if got := binary.BigEndian.Uint32(body); got != seq {
				t.Fatalf("fdAT sequence %d, want %d", got, seq)
			}
			seq++
			cur.data = append(cur.data, body[4:]...)
		case "IEND":
			flush()
		}
	}
	if int(numFrames) != len(frames) {
		t.Fatalf("acTL declares %d frames, found %d", numFrames, len(frames))
	}
	return frames, plays
}

func clone(m *image.RGBA) *image.RGBA {
	c := image.NewRGBA(m.Rect)
	copy(c.Pix, m.Pix)
	return c
}

func solid(w, h int, c color.RGBA) *image.RGBA {
	m := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(m, m.Rect, image.NewUniform(c), image.Point{}, draw.Src)
	return m
}

func samePixels(a, b image.Image) error {
	if a.Bounds() != b.Bounds() {
		return fmt.Errorf("bounds %v != %v", a.Bounds(), b.Bounds())
	}
	r := a.Bounds()
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			ar, ag, ab, _ := a.At(x, y).RGBA()
			br, bg, bb, _ := b.At(x, y).RGBA()
			if ar>>8 != br>>8 || ag>>8 != bg>>8 || ab>>8 != bb>>8 {
				return fmt.Errorf("pixel (%d,%d) differs: %v vs %v", x, y, a.At(x, y), b.At(x, y))
			}
		}
	}
	return nil
}

func TestRoundTrip(t *testing.T) {
	const w, h = 40, 30
	white := color.RGBA{255, 255, 255, 255}
	var inputs []image.Image
	var ticks []int
	// A gradient exceeds any 256-color palette, so lossless output matters.
	gradient := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			gradient.Set(x, y, color.NRGBA{uint8(x * 6), uint8(y * 8), uint8(x*y) % 251, 255})
		}
	}
	inputs = append(inputs, gradient)
	ticks = append(ticks, 3)
	moved := image.NewRGBA(gradient.Rect)
	draw.Draw(moved, moved.Rect, gradient, image.Point{}, draw.Src)
	draw.Draw(moved, image.Rect(10, 12, 14, 15), image.NewUniform(white), image.Point{}, draw.Src)
	inputs = append(inputs, moved, moved) // The repeat merges into one hold.
	ticks = append(ticks, 2, 5)
	// Two distant changes leave unchanged pixels inside the frame rectangle.
	sparse := clone(moved)
	sparse.Set(1, 2, color.RGBA{9, 9, 9, 255})
	sparse.Set(35, 27, color.RGBA{200, 0, 0, 255})
	inputs = append(inputs, sparse, solid(w, h, color.RGBA{1, 2, 3, 255}))
	ticks = append(ticks, 4, 1)

	e, err := NewEncoder(context.Background(), w, h, 60, 0)
	if err != nil {
		t.Fatal(err)
	}
	for i, img := range inputs {
		if err := e.WriteFrame(img, ticks[i]); err != nil {
			t.Fatal(err)
		}
	}
	data, err := e.Finish()
	if err != nil {
		t.Fatal(err)
	}
	frames, plays := decode(t, data)
	if plays != 0 {
		t.Errorf("plays = %d, want infinite", plays)
	}
	if len(frames) != 4 {
		t.Fatalf("got %d frames, want 4", len(frames))
	}
	want := []struct {
		img   image.Image
		delay float64
	}{{gradient, 3.0 / 60}, {moved, 7.0 / 60}, {sparse, 4.0 / 60}, {inputs[4], 1.0 / 60}}
	for i, f := range frames {
		if err := samePixels(f.img, want[i].img); err != nil {
			t.Errorf("frame %d: %v", i, err)
		}
		if math.Abs(f.delay-want[i].delay) > 1e-9 {
			t.Errorf("frame %d delay %g, want %g", i, f.delay, want[i].delay)
		}
	}
	// The second frame only stores the changed rectangle.
	if !bytes.Contains(data, []byte("fdAT")) {
		t.Error("expected fdAT chunks")
	}
}

func TestLongHoldSplitsDelay(t *testing.T) {
	e, err := NewEncoder(context.Background(), 3, 2, 60, 0)
	if err != nil {
		t.Fatal(err)
	}
	a := solid(3, 2, color.RGBA{10, 20, 30, 255})
	b := solid(3, 2, color.RGBA{40, 50, 60, 255})
	if err := e.WriteFrame(a, math.MaxUint16*2+7); err != nil {
		t.Fatal(err)
	}
	if err := e.WriteFrame(b, 4); err != nil {
		t.Fatal(err)
	}
	data, err := e.Finish()
	if err != nil {
		t.Fatal(err)
	}
	frames, _ := decode(t, data)
	total := 0.0
	for i, f := range frames[:3] {
		if err := samePixels(f.img, a); err != nil {
			t.Fatalf("hold frame %d: %v", i, err)
		}
		total += f.delay
	}
	if want := float64(math.MaxUint16*2+7) / 60; math.Abs(total-want) > 1e-6 {
		t.Errorf("hold lasts %gs, want %gs", total, want)
	}
	if len(frames) != 4 || samePixels(frames[3].img, b) != nil {
		t.Errorf("final frame missing or wrong")
	}
}

func TestRejectsMismatchedFrame(t *testing.T) {
	e, err := NewEncoder(context.Background(), 4, 4, 60, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.WriteFrame(solid(5, 4, color.RGBA{A: 255}), 1); err == nil {
		t.Error("expected size error")
	}
	if err := e.WriteFrame(solid(4, 4, color.RGBA{A: 255}), 0); err == nil {
		t.Error("expected duration error")
	}
	if _, err := e.Finish(); err == nil {
		t.Error("expected empty animation error")
	}
}

func TestOutputLimit(t *testing.T) {
	e, err := NewEncoder(context.Background(), 64, 64, 60, 64)
	if err != nil {
		t.Fatal(err)
	}
	noise := image.NewRGBA(image.Rect(0, 0, 64, 64))
	for i := range noise.Pix {
		noise.Pix[i] = uint8(i * 7919 % 256)
	}
	if err := e.WriteFrame(noise, 1); err == nil {
		t.Error("expected output limit error")
	}
}

func TestOutputLimitCountsReusedHolds(t *testing.T) {
	img := solid(2, 2, color.RGBA{A: 255})
	encode := func(limit int64) ([]byte, error) {
		e, err := NewEncoder(context.Background(), 2, 2, 3000, limit)
		if err != nil {
			t.Fatal(err)
		}
		if err := e.WriteFrame(img, math.MaxUint16*3+1); err != nil {
			return nil, err
		}
		return e.Finish()
	}
	full, err := encode(0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := encode(int64(len(full) - 1)); err == nil {
		t.Error("cached hold frames escaped the output limit")
	}
	if _, err := encode(int64(len(full))); err != nil {
		t.Fatal(err)
	}
}
