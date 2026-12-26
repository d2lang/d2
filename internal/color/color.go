package color

import (
	"fmt"
	"image/color"
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/lucasb-eyer/go-colorful"
	"github.com/mazznoer/csscolorparser"

	"github.com/d2lang/util-go/go2"
)

var themeColorRegex = regexp.MustCompile(`^(N[1-7]|B[1-6]|AA[245]|AB[45])$`)

// ParseRGBA resolves a CSS color literal to sRGB channels.
func ParseRGBA(raw string) (color.NRGBA, bool) {
	parsed, err := csscolorparser.Parse(raw)
	if err != nil {
		return color.NRGBA{}, false
	}
	r, g, b, a := parsed.RGBA255()
	return color.NRGBA{R: r, G: g, B: b, A: a}, true
}

// IsOpaqueLiteral reports whether a CSS color literal has full alpha.
func IsOpaqueLiteral(raw string) bool {
	parsed, err := csscolorparser.Parse(raw)
	return err == nil && parsed.A == 1
}

// InverseContrast returns the RGB inverse of an opaque background, or the
// higher-contrast of black and white if the inverse falls below 3:1.
func InverseContrast(bg color.RGBA) color.RGBA {
	luminance := func(c color.RGBA) float64 {
		srgb := colorful.Color{R: float64(c.R) / 255, G: float64(c.G) / 255, B: float64(c.B) / 255}
		r, g, b := srgb.LinearRgb()
		return 0.2126*r + 0.7152*g + 0.0722*b
	}
	inverse := color.RGBA{R: 255 - bg.R, G: 255 - bg.G, B: 255 - bg.B, A: 255}
	background, ink := luminance(bg)+0.05, luminance(inverse)+0.05
	if max(background, ink) >= 3*min(background, ink) {
		return inverse
	}
	if background/0.05 >= 1.05/background {
		return color.RGBA{A: 255}
	}
	return color.RGBA{R: 255, G: 255, B: 255, A: 255}
}

// InterpolateHex mixes sRGB channels with premultiplied alpha. Fading from transparent to a
// color increases its opacity without darkening it along the way.
func InterpolateHex(from, to color.NRGBA, fraction float64) string {
	alpha := float64(from.A) + (float64(to.A)-float64(from.A))*fraction
	weight := fraction
	if from.A != to.A && alpha > 0 {
		weight = fraction * float64(to.A) / alpha
	}
	channel := func(a, b uint8) uint8 {
		return uint8(math.Round(float64(a) + (float64(b)-float64(a))*weight))
	}
	r, g, b := channel(from.R, to.R), channel(from.G, to.G), channel(from.B, to.B)
	a := uint8(math.Round(alpha))
	if a == 255 {
		return fmt.Sprintf("#%02x%02x%02x", r, g, b)
	}
	return fmt.Sprintf("#%02x%02x%02x%02x", r, g, b, a)
}

func IsThemeColor(colorString string) bool {
	return colorString == NestedFrameFill || themeColorRegex.MatchString(colorString)
}

// PaintVisibleThroughout reports whether a stroke can be visible along its
// entire length. A fade through an isolated transparent stop still qualifies.
// Gradients that hold zero alpha over an interval use plain crossings because
// a route-wide mask could otherwise erase a line beneath invisible paint.
func PaintVisibleThroughout(raw string) bool {
	if raw == "" || strings.EqualFold(raw, None) {
		return false
	}
	if !IsGradient(raw) {
		c, err := csscolorparser.Parse(raw)
		return err != nil || c.A > 0
	}
	gradient, err := ParseGradient(raw)
	if err != nil {
		return true
	}
	previous, previousClear := 0.0, true
	for i, stop := range gradient.ColorStops {
		c, err := csscolorparser.Parse(stop.Color)
		if err != nil {
			return true
		}
		offset, err := stop.Offset(i, len(gradient.ColorStops), previous)
		if err != nil {
			return true
		}
		clear := c.A == 0
		if clear && ((previousClear && offset > previous) || (i == len(gradient.ColorStops)-1 && offset < 1)) {
			return false
		}
		previous, previousClear = offset, clear
	}
	return true
}

func Darken(colorString string) (string, error) {
	if IsThemeColor(colorString) {
		switch {
		case colorString[0] == 'B':
			switch colorString[1] {
			case '1', '2':
				return B1, nil
			case '3':
				return B2, nil
			case '4':
				return B3, nil
			case '5':
				return B4, nil
			case '6':
				return B5, nil
			}

		case colorString[0:2] == "AA":
			switch colorString[2] {
			case '2', '4':
				return AA2, nil
			case '5':
				return AA4, nil
			}

		case colorString[0:2] == "AB":
			switch colorString[2] {
			case '4':
				return AB4, nil
			case '5':
				return AB5, nil
			}

		case colorString[0] == 'N':
			switch colorString[1] {
			case '1', '2':
				return N1, nil
			case '3':
				return N2, nil
			case '4':
				return N3, nil
			case '5':
				return N4, nil
			case '6':
				return N5, nil
			case '7':
				return N6, nil
			}
		}

		return "", fmt.Errorf("invalid color \"%s\"", colorString)
	}

	return darkenCSS(colorString)
}

func darkenCSS(colorString string) (string, error) {
	c, err := csscolorparser.Parse(colorString)
	if err != nil {
		return "", err
	}
	h, s, l := colorful.Color{R: c.R, G: c.G, B: c.B}.Hsl()
	// decrease luminance by 10%
	return colorful.Hsl(h, s, l-.1).Clamped().Hex(), nil
}

func LuminanceCategory(colorString string) (string, error) {
	// check if colorString matches the `url('#grad-<sha1-hash>')` format
	// which is used to refer to a <linearGradient> or <radialGradient> element.
	if IsURLGradientID(colorString) {
		return "normal", nil
	}
	l, err := Luminance(colorString)
	if err != nil {
		return "", err
	}

	switch {
	case l >= .88:
		return "bright", nil
	case l >= .55:
		return "normal", nil
	case l >= .30:
		return "dark", nil
	default:
		return "darker", nil
	}
}

func Luminance(colorString string) (float64, error) {
	c, err := csscolorparser.Parse(colorString)
	if err != nil {
		return 0, err
	}

	// https://stackoverflow.com/a/596243
	l := float64(
		float64(0.299)*float64(c.R) +
			float64(0.587)*float64(c.G) +
			float64(0.114)*float64(c.B),
	)
	return l, nil
}

const (
	N1 = "N1" // foreground color
	N2 = "N2"
	N3 = "N3"
	N4 = "N4"
	N5 = "N5"
	N6 = "N6"
	N7 = "N7" // background color

	// NestedFrameFill uses N5 on a light theme and N7 on a dark theme.
	// It distinguishes a nested group from the outer frame's B6.
	NestedFrameFill = "N5N7"

	// Base Colors: used for containers
	B1 = "B1"
	B2 = "B2"
	B3 = "B3"
	B4 = "B4"
	B5 = "B5"
	B6 = "B6"

	// Alternative colors A
	AA2 = "AA2"
	AA4 = "AA4"
	AA5 = "AA5"

	// Alternative colors B
	AB4 = "AB4"
	AB5 = "AB5"

	// Special
	Empty = ""
	None  = "none"
)

type RGB struct {
	Red   uint8
	Green uint8
	Blue  uint8
}

// https://github.com/go-playground/colors/blob/main/rgb.go#L89
func (c *RGB) IsLight() bool {
	r := float64(c.Red)
	g := float64(c.Green)
	b := float64(c.Blue)

	hsp := math.Sqrt(0.299*math.Pow(r, 2) + 0.587*math.Pow(g, 2) + 0.114*math.Pow(b, 2))

	return hsp > 130
}

// https://gist.github.com/CraigChilds94/6514edbc6a2db5e434a245487c525c75
func Hex2RGB(hex string) (RGB, error) {
	var rgb RGB
	if len(hex) > 3 && hex[0] == '#' {
		hex = hex[1:]
	} else {
		return RGB{}, fmt.Errorf("cannot parse hex color %v", hex)
	}
	values, err := strconv.ParseUint(hex, 16, 32)
	if err != nil {
		return RGB{}, err
	}

	rgb = RGB{
		Red:   uint8(values >> 16),
		Green: uint8((values >> 8) & 0xFF),
		Blue:  uint8(values & 0xFF),
	}

	return rgb, nil
}

func Name2RGB(name string) RGB {
	rgb := csscolorparser.NamedColors[strings.ToLower(name)]
	return RGB{Red: rgb[0], Green: rgb[1], Blue: rgb[2]}
}

var NamedColors = []string{
	"currentcolor",
	"transparent",
	"aliceblue",
	"antiquewhite",
	"aqua",
	"aquamarine",
	"azure",
	"beige",
	"bisque",
	"black",
	"blanchedalmond",
	"blue",
	"blueviolet",
	"brown",
	"burlywood",
	"cadetblue",
	"chartreuse",
	"chocolate",
	"coral",
	"cornflowerblue",
	"cornsilk",
	"crimson",
	"cyan",
	"darkblue",
	"darkcyan",
	"darkgoldenrod",
	"darkgray",
	"darkgrey",
	"darkgreen",
	"darkkhaki",
	"darkmagenta",
	"darkolivegreen",
	"darkorange",
	"darkorchid",
	"darkred",
	"darksalmon",
	"darkseagreen",
	"darkslateblue",
	"darkslategray",
	"darkslategrey",
	"darkturquoise",
	"darkviolet",
	"deeppink",
	"deepskyblue",
	"dimgray",
	"dimgrey",
	"dodgerblue",
	"firebrick",
	"floralwhite",
	"forestgreen",
	"fuchsia",
	"gainsboro",
	"ghostwhite",
	"gold",
	"goldenrod",
	"gray",
	"grey",
	"green",
	"greenyellow",
	"honeydew",
	"hotpink",
	"indianred",
	"indigo",
	"ivory",
	"khaki",
	"lavender",
	"lavenderblush",
	"lawngreen",
	"lemonchiffon",
	"lightblue",
	"lightcoral",
	"lightcyan",
	"lightgoldenrodyellow",
	"lightgray",
	"lightgrey",
	"lightgreen",
	"lightpink",
	"lightsalmon",
	"lightseagreen",
	"lightskyblue",
	"lightslategray",
	"lightslategrey",
	"lightsteelblue",
	"lightyellow",
	"lime",
	"limegreen",
	"linen",
	"magenta",
	"maroon",
	"mediumaquamarine",
	"mediumblue",
	"mediumorchid",
	"mediumpurple",
	"mediumseagreen",
	"mediumslateblue",
	"mediumspringgreen",
	"mediumturquoise",
	"mediumvioletred",
	"midnightblue",
	"mintcream",
	"mistyrose",
	"moccasin",
	"navajowhite",
	"navy",
	"oldlace",
	"olive",
	"olivedrab",
	"orange",
	"orangered",
	"orchid",
	"palegoldenrod",
	"palegreen",
	"paleturquoise",
	"palevioletred",
	"papayawhip",
	"peachpuff",
	"peru",
	"pink",
	"plum",
	"powderblue",
	"purple",
	"rebeccapurple",
	"red",
	"rosybrown",
	"royalblue",
	"saddlebrown",
	"salmon",
	"sandybrown",
	"seagreen",
	"seashell",
	"sienna",
	"silver",
	"skyblue",
	"slateblue",
	"slategray",
	"slategrey",
	"snow",
	"springgreen",
	"steelblue",
	"tan",
	"teal",
	"thistle",
	"tomato",
	"turquoise",
	"violet",
	"wheat",
	"white",
	"whitesmoke",
	"yellow",
	"yellowgreen",
}

var ColorHexRegex = regexp.MustCompile(`^#(([0-9a-fA-F]{2}){3}|([0-9a-fA-F]){3})$`)

func ValidColor(color string) bool {
	if IsGradient(color) {
		gradient, err := ParseGradient(color)
		if err != nil {
			return false
		}
		for _, colorStop := range gradient.ColorStops {
			_, err = csscolorparser.Parse(colorStop.Color)
			if err != nil {
				return false
			}
		}
	} else if !go2.Contains(NamedColors, strings.ToLower(color)) && !ColorHexRegex.MatchString(color) {
		return false
	}

	return true
}
