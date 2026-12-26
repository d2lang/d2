package geo

import "math"

func EuclideanDistance(x1, y1, x2, y2 float64) float64 {
	if x1 == x2 {
		return math.Abs(y1 - y2)
	} else if y1 == y2 {
		return math.Abs(x1 - x2)
	} else {
		// Round each square before adding them. A fused operation on
		// arm64 can change a diagonal's length enough to round a label
		// to a different pixel than on WebAssembly.
		dx, dy := x1-x2, y1-y2
		return math.Sqrt(float64(dx*dx) + float64(dy*dy))
	}
}

// Hypot is math.Hypot with the square rounded before the addition. The
// standard library fuses the two on arm64 but not on amd64, which moves
// the last bit of a route or a label position between machines.
func Hypot(x, y float64) float64 {
	x, y = math.Abs(x), math.Abs(y)
	lo, hi := min(x, y), max(x, y)
	if hi == 0 || math.IsInf(hi, 1) {
		return hi
	}
	lo /= hi
	return hi * math.Sqrt(1+float64(lo*lo))
}

// compare a and b and consider them equal if
// difference is less than precision e (e.g. e=0.001)
func PrecisionCompare(a, b, e float64) int {
	if math.Abs(a-b) < e {
		return 0
	}
	if a < b {
		return -1
	}
	return 1
}

// A float32 has 24 bits of precision. At 2^14 the spacing between
// coordinates reaches 1/512, wider than the thousandth used by routes.
const singlePrecisionLimit = 1 << 14

// TruncateDecimals discards sub-thousandth noise. Use a fixed-width
// integer for the scaled coordinate. TinyGo's 32-bit int overflows at
// 2,147,484 pixels, well inside the supported grid extent.
func TruncateDecimals(v float64) float64 {
	return float64(int64(v*1000)) / 1000
}

// RoundToPixel snaps labels and outlines to the same integer pixel.
// At large offsets, normalize to four decimal places in double precision
// so rounding a coordinate cannot erase a gap or distort a shape.
func RoundToPixel(v float64) float64 {
	if math.Abs(v) < singlePrecisionLimit {
		v = float64(float32(v*10000)) / 10000
	} else {
		v = math.Round(v*10000) / 10000
	}
	if n := math.Round(v); n != 0 {
		return n
	}
	return 0 // Canonicalize negative zero.
}

func Sign(i float64) int {
	if i < 0 {
		return -1
	}
	if i > 0 {
		return 1
	}
	return 0
}
