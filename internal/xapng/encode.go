// Package xapng encodes opaque animations as Animated PNG.
//
// APNG keeps every pixel of every frame lossless and in full color, unlike
// GIF's 256-color palette. Each frame after the first stores only the
// rectangle that changed since the previous frame. Inside that rectangle,
// unchanged pixels are written fully transparent and the frame is composited
// with APNG_BLEND_OP_OVER, so they compress to long runs of zeros.
package xapng

import (
	"bytes"
	"compress/zlib"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"image"
	"image/draw"
	"math"
)

var pngSignature = []byte("\x89PNG\r\n\x1a\n")

const (
	disposeNone = 0
	blendSource = 0
	blendOver   = 1
)

// Encoder accumulates frames of a fixed-size opaque animation. Frame pixels
// are copied, so callers may reuse an image after WriteFrame returns.
type Encoder struct {
	ctx        context.Context
	width      int
	height     int
	tickRate   uint16 // Ticks per second used for every frame delay.
	maxBytes   int64
	canvas     *image.RGBA // The picture shown after the last written frame.
	next       *image.RGBA // Scratch copy of the incoming frame.
	frames     []frame
	encodedLen int64

	// Compression scratch.
	zbuf     bytes.Buffer
	zw       *zlib.Writer
	rows     [2][]byte
	filtered [5][]byte

	hold    []byte // A cached frame repainting the top-left pixel.
	holdRGB [3]uint8
}

type frame struct {
	rect  image.Rectangle
	blend byte
	ticks int
	data  []byte // zlib stream of the frame's filtered scanlines.
}

// NewEncoder returns an encoder for width×height frames whose delays are
// counted in 1/tickRate second units. maxBytes bounds the compressed output;
// zero means unbounded.
func NewEncoder(ctx context.Context, width, height int, tickRate int, maxBytes int64) (*Encoder, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if width <= 0 || height <= 0 || width > math.MaxInt32/4 || height > math.MaxInt32 {
		return nil, fmt.Errorf("APNG canvas %dx%d is invalid", width, height)
	}
	if tickRate <= 0 || tickRate > math.MaxUint16 {
		return nil, fmt.Errorf("APNG tick rate %d is outside 1..%d", tickRate, math.MaxUint16)
	}
	e := &Encoder{
		ctx:      ctx,
		width:    width,
		height:   height,
		tickRate: uint16(tickRate),
		maxBytes: maxBytes,
		canvas:   image.NewRGBA(image.Rect(0, 0, width, height)),
		next:     image.NewRGBA(image.Rect(0, 0, width, height)),
	}
	for i := range e.rows {
		e.rows[i] = make([]byte, 4*width)
	}
	for i := range e.filtered {
		e.filtered[i] = make([]byte, 1+4*width)
	}
	return e, nil
}

// WriteFrame appends img, displayed for ticks units of 1/tickRate seconds.
// img must cover the canvas exactly. Its alpha channel is ignored: frames
// are treated as opaque.
func (e *Encoder) WriteFrame(img image.Image, ticks int) error {
	if err := e.ctx.Err(); err != nil {
		return err
	}
	if ticks <= 0 {
		return fmt.Errorf("APNG frame duration must be positive, got %d ticks", ticks)
	}
	b := img.Bounds()
	if b.Dx() != e.width || b.Dy() != e.height {
		return fmt.Errorf("APNG frame is %dx%d, want %dx%d", b.Dx(), b.Dy(), e.width, e.height)
	}
	if n, ok := img.(*image.NRGBA); ok {
		// Opaque NRGBA and RGBA share their byte layout.
		img = &image.RGBA{Pix: n.Pix, Stride: n.Stride, Rect: n.Rect}
	}
	draw.Draw(e.next, e.next.Rect, img, b.Min, draw.Src)

	if len(e.frames) == 0 {
		copy(e.canvas.Pix, e.next.Pix)
		data, err := e.compress(e.canvas.Rect, false)
		if err != nil {
			return err
		}
		e.frames = append(e.frames, frame{rect: e.canvas.Rect, blend: blendSource, data: data})
		return e.extend(ticks)
	}
	rect := changedRect(e.canvas, e.next)
	if rect.Empty() {
		// A repeated picture only extends the previous delay.
		return e.extend(ticks)
	}
	data, err := e.compress(rect, true)
	if err != nil {
		return err
	}
	for y := rect.Min.Y; y < rect.Max.Y; y++ {
		i := y*e.canvas.Stride + 4*rect.Min.X
		copy(e.canvas.Pix[i:i+4*rect.Dx()], e.next.Pix[i:])
	}
	e.frames = append(e.frames, frame{rect: rect, blend: blendOver, data: data})
	return e.extend(ticks)
}

// extend lengthens the current picture. Each fcTL delay is a 16-bit count of
// ticks, so a longer hold continues on a frame that repaints one unchanged
// pixel.
func (e *Encoder) extend(ticks int) error {
	for {
		last := &e.frames[len(e.frames)-1]
		n := min(ticks, math.MaxUint16-last.ticks)
		last.ticks += n
		ticks -= n
		if ticks == 0 {
			return nil
		}
		if e.hold == nil || !bytes.Equal(e.holdRGB[:], e.canvas.Pix[:3]) {
			copy(e.next.Pix[:4], e.canvas.Pix[:4])
			data, err := e.compress(image.Rect(0, 0, 1, 1), false)
			if err != nil {
				return err
			}
			e.hold = data
			copy(e.holdRGB[:], e.canvas.Pix[:3])
		}
		e.frames = append(e.frames, frame{rect: image.Rect(0, 0, 1, 1), blend: blendSource, data: e.hold})
	}
}

// changedRect returns the bounding box of pixels whose color differs between
// two equally sized images. Alpha is ignored because the output is opaque.
func changedRect(a, b *image.RGBA) image.Rectangle {
	w, h := a.Rect.Dx(), a.Rect.Dy()
	minX, minY, maxX, maxY := w, h, -1, -1
	for y := range h {
		ra := a.Pix[y*a.Stride : y*a.Stride+4*w]
		rb := b.Pix[y*b.Stride : y*b.Stride+4*w]
		first := -1
		for x := 0; x < w; x++ {
			if !sameRGB(ra[4*x:], rb[4*x:]) {
				first = x
				break
			}
		}
		if first < 0 {
			continue
		}
		last := first
		for x := w - 1; x > first; x-- {
			if !sameRGB(ra[4*x:], rb[4*x:]) {
				last = x
				break
			}
		}
		minX, maxX = min(minX, first), max(maxX, last)
		minY, maxY = min(minY, y), y
	}
	if maxY < 0 {
		return image.Rectangle{}
	}
	return image.Rect(minX, minY, maxX+1, maxY+1)
}

func sameRGB(a, b []byte) bool {
	return a[0] == b[0] && a[1] == b[1] && a[2] == b[2]
}

// compress encodes rect of e.next as filtered RGBA scanlines. With
// transparent set, pixels equal to the canvas become transparent black.
func (e *Encoder) compress(rect image.Rectangle, transparent bool) ([]byte, error) {
	if err := e.ctx.Err(); err != nil {
		return nil, err
	}
	e.zbuf.Reset()
	if e.zw == nil {
		e.zw = zlib.NewWriter(&e.zbuf)
	} else {
		e.zw.Reset(&e.zbuf)
	}
	n := 4 * rect.Dx()
	prev, row := e.rows[0][:n], e.rows[1][:n]
	clear(prev)
	for y := rect.Min.Y; y < rect.Max.Y; y++ {
		start := y*e.next.Stride + 4*rect.Min.X
		src := e.next.Pix[start : start+n]
		if transparent {
			old := e.canvas.Pix[start : start+n]
			for i := 0; i < n; i += 4 {
				if sameRGB(src[i:], old[i:]) {
					row[i], row[i+1], row[i+2], row[i+3] = 0, 0, 0, 0
				} else {
					row[i], row[i+1], row[i+2], row[i+3] = src[i], src[i+1], src[i+2], 0xff
				}
			}
		} else {
			for i := 0; i < n; i += 4 {
				row[i], row[i+1], row[i+2], row[i+3] = src[i], src[i+1], src[i+2], 0xff
			}
		}
		if _, err := e.zw.Write(e.filter(row, prev)); err != nil {
			return nil, err
		}
		prev, row = row, prev
	}
	if err := e.zw.Close(); err != nil {
		return nil, err
	}
	e.encodedLen += int64(e.zbuf.Len()) + 64
	if e.maxBytes > 0 && e.encodedLen > e.maxBytes {
		return nil, fmt.Errorf("APNG exceeds the %d MiB output limit; reduce --scale, --video-size or the animation length", e.maxBytes>>20)
	}
	return bytes.Clone(e.zbuf.Bytes()), nil
}

// filter picks the PNG filter with the smallest sum of absolute residuals,
// the heuristic recommended by the PNG specification, and returns the
// filter-type byte followed by the filtered row.
func (e *Encoder) filter(cur, prev []byte) []byte {
	const bpp = 4
	n := len(cur)
	best, bestSum := 0, math.MaxInt
	for ft := range e.filtered {
		out := e.filtered[ft][:1+n]
		out[0] = byte(ft)
		dst := out[1:]
		sum := 0
		for i := range n {
			var a, c byte
			if i >= bpp {
				a, c = cur[i-bpp], prev[i-bpp]
			}
			b := prev[i]
			var p byte
			switch ft {
			case 1:
				p = a
			case 2:
				p = b
			case 3:
				p = byte((int(a) + int(b)) / 2)
			case 4:
				p = paeth(a, b, c)
			}
			v := cur[i] - p
			dst[i] = v
			if v < 128 {
				sum += int(v)
			} else {
				sum += 256 - int(v)
			}
			if sum >= bestSum {
				break
			}
		}
		if sum < bestSum {
			best, bestSum = ft, sum
		}
	}
	return e.filtered[best][:1+n]
}

func paeth(a, b, c byte) byte {
	p := int(a) + int(b) - int(c)
	pa, pb, pc := abs(p-int(a)), abs(p-int(b)), abs(p-int(c))
	if pa <= pb && pa <= pc {
		return a
	}
	if pb <= pc {
		return b
	}
	return c
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// Duration returns the total display time in ticks.
func (e *Encoder) Duration() int {
	total := 0
	for _, f := range e.frames {
		total += f.ticks
	}
	return total
}

// Trim shortens the final frame so the animation lasts at most total ticks.
// A clip sampled on a coarser clock can then loop at its exact period. Trim
// never removes a frame entirely.
func (e *Encoder) Trim(total int) {
	if len(e.frames) == 0 {
		return
	}
	last := &e.frames[len(e.frames)-1]
	if excess := e.Duration() - total; excess > 0 && excess < last.ticks {
		last.ticks -= excess
	}
}

// Finish returns the encoded APNG, which loops forever.
func (e *Encoder) Finish() ([]byte, error) {
	if err := e.ctx.Err(); err != nil {
		return nil, err
	}
	if len(e.frames) == 0 {
		return nil, errors.New("APNG animation has no frames")
	}
	if len(e.frames) > math.MaxUint32/2 {
		return nil, errors.New("APNG animation has too many frames")
	}
	var out bytes.Buffer
	out.Grow(int(min(e.encodedLen+1024, 1<<30)))
	out.Write(pngSignature)
	ihdr := make([]byte, 13)
	binary.BigEndian.PutUint32(ihdr[0:], uint32(e.width))
	binary.BigEndian.PutUint32(ihdr[4:], uint32(e.height))
	ihdr[8] = 8 // Bit depth.
	ihdr[9] = 6 // Truecolor with alpha.
	writeChunk(&out, "IHDR", ihdr)
	actl := make([]byte, 8)
	binary.BigEndian.PutUint32(actl[0:], uint32(len(e.frames)))
	binary.BigEndian.PutUint32(actl[4:], 0) // Loop forever.
	writeChunk(&out, "acTL", actl)
	var seq uint32
	fctl := make([]byte, 26)
	for i, f := range e.frames {
		binary.BigEndian.PutUint32(fctl[0:], seq)
		binary.BigEndian.PutUint32(fctl[4:], uint32(f.rect.Dx()))
		binary.BigEndian.PutUint32(fctl[8:], uint32(f.rect.Dy()))
		binary.BigEndian.PutUint32(fctl[12:], uint32(f.rect.Min.X))
		binary.BigEndian.PutUint32(fctl[16:], uint32(f.rect.Min.Y))
		binary.BigEndian.PutUint16(fctl[20:], uint16(f.ticks))
		binary.BigEndian.PutUint16(fctl[22:], e.tickRate)
		fctl[24] = disposeNone
		fctl[25] = f.blend
		writeChunk(&out, "fcTL", fctl)
		seq++
		if i == 0 {
			// The first frame doubles as the static fallback image.
			writeChunk(&out, "IDAT", f.data)
			continue
		}
		fdat := make([]byte, 4+len(f.data))
		binary.BigEndian.PutUint32(fdat, seq)
		copy(fdat[4:], f.data)
		writeChunk(&out, "fdAT", fdat)
		seq++
	}
	writeChunk(&out, "IEND", nil)
	return out.Bytes(), nil
}

func writeChunk(w *bytes.Buffer, typ string, data []byte) {
	var header [8]byte
	binary.BigEndian.PutUint32(header[:4], uint32(len(data)))
	copy(header[4:], typ)
	w.Write(header[:])
	w.Write(data)
	crc := crc32.NewIEEE()
	crc.Write(header[4:])
	crc.Write(data)
	var sum [4]byte
	binary.BigEndian.PutUint32(sum[:], crc.Sum32())
	w.Write(sum[:])
}
