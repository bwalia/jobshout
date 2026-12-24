package imagegen

import (
	"bytes"
	"fmt"
	"image/color"
	"math"
	"strconv"
	"strings"
	"sync"

	"github.com/fogleman/gg"
	"github.com/golang/freetype/truetype"
	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/gofont/goregular"
)

var (
	drawFontsOnce         sync.Once
	drawRegular, drawBold *truetype.Font
	drawFontsErr          error
)

func drawFonts() error {
	drawFontsOnce.Do(func() {
		if drawRegular, drawFontsErr = truetype.Parse(goregular.TTF); drawFontsErr != nil {
			return
		}
		drawBold, drawFontsErr = truetype.Parse(gobold.TTF)
	})
	return drawFontsErr
}

// renderDrawing draws d on a w x h canvas and encodes it as PNG.
func renderDrawing(d *drawing, w, h int) ([]byte, error) {
	if err := drawFonts(); err != nil {
		return nil, fmt.Errorf("imagegen: load fonts: %w", err)
	}
	dc := gg.NewContext(w, h)
	dc.SetColor(parseColor(d.Background, color.White, 1))
	dc.Clear()

	for _, e := range d.Elements {
		alpha := 1.0
		if e.Opacity != nil {
			alpha = clamp(float64(*e.Opacity), 0, 1)
		}
		switch strings.ToLower(strings.TrimSpace(e.Type)) {
		case "rect", "rectangle":
			if r := float64(e.Radius); r > 0 {
				dc.DrawRoundedRectangle(float64(e.X), float64(e.Y), float64(e.W), float64(e.H), r)
			} else {
				dc.DrawRectangle(float64(e.X), float64(e.Y), float64(e.W), float64(e.H))
			}
			fillStroke(dc, e, alpha)
		case "ellipse", "circle":
			rx, ry := float64(e.RX), float64(e.RY)
			if ry == 0 {
				ry = rx
			}
			if rx == 0 {
				rx = ry
			}
			dc.DrawEllipse(float64(e.CX), float64(e.CY), rx, ry)
			fillStroke(dc, e, alpha)
		case "polygon", "path":
			if len(e.Points) < 2 {
				continue
			}
			for i, p := range e.Points {
				if len(p) < 2 {
					continue
				}
				if i == 0 {
					dc.MoveTo(float64(p[0]), float64(p[1]))
				} else {
					dc.LineTo(float64(p[0]), float64(p[1]))
				}
			}
			if len(e.Points) > 2 {
				dc.ClosePath()
			}
			fillStroke(dc, e, alpha)
		case "line", "arrow":
			drawLine(dc, e, alpha, e.Arrow || strings.EqualFold(e.Type, "arrow"))
		case "text":
			drawText(dc, e, alpha)
		}
	}

	var buf bytes.Buffer
	if err := dc.EncodePNG(&buf); err != nil {
		return nil, fmt.Errorf("imagegen: encode PNG: %w", err)
	}
	return buf.Bytes(), nil
}

// fillStroke fills and/or strokes the current path, then clears it.
func fillStroke(dc *gg.Context, e element, alpha float64) {
	fill := strings.TrimSpace(e.Fill)
	stroke := strings.TrimSpace(e.Stroke)
	sw := float64(e.StrokeWidth)
	hasFill := fill != "" && !strings.EqualFold(fill, "none") && !strings.EqualFold(fill, "transparent")
	hasStroke := stroke != "" && !strings.EqualFold(stroke, "none") && sw > 0
	switch {
	case hasFill && hasStroke:
		dc.SetColor(parseColor(fill, color.Black, alpha))
		dc.FillPreserve()
		dc.SetColor(parseColor(stroke, color.Black, alpha))
		dc.SetLineWidth(sw)
		dc.Stroke()
	case hasFill:
		dc.SetColor(parseColor(fill, color.Black, alpha))
		dc.Fill()
	case hasStroke:
		dc.SetColor(parseColor(stroke, color.Black, alpha))
		dc.SetLineWidth(sw)
		dc.Stroke()
	default:
		dc.ClearPath()
	}
}

func drawLine(dc *gg.Context, e element, alpha float64, arrow bool) {
	x1, y1, x2, y2 := float64(e.X1), float64(e.Y1), float64(e.X2), float64(e.Y2)
	sw := float64(e.StrokeWidth)
	if sw <= 0 {
		sw = 2
	}
	stroke := e.Stroke
	if strings.TrimSpace(stroke) == "" {
		stroke = e.Color
	}
	dc.SetColor(parseColor(stroke, color.Black, alpha))
	dc.SetLineWidth(sw)
	if e.Dash {
		dc.SetDash(sw*3, sw*2)
	}
	dc.DrawLine(x1, y1, x2, y2)
	dc.Stroke()
	dc.SetDash()
	if !arrow {
		return
	}
	// A filled head at (x2, y2), sized to the line.
	ang := math.Atan2(y2-y1, x2-x1)
	size := math.Max(8, sw*4)
	dc.MoveTo(x2, y2)
	dc.LineTo(x2-size*math.Cos(ang-math.Pi/7), y2-size*math.Sin(ang-math.Pi/7))
	dc.LineTo(x2-size*math.Cos(ang+math.Pi/7), y2-size*math.Sin(ang+math.Pi/7))
	dc.ClosePath()
	dc.Fill()
}

func drawText(dc *gg.Context, e element, alpha float64) {
	text := strings.TrimSpace(e.Text)
	if text == "" {
		return
	}
	size := float64(e.Size)
	if size <= 0 {
		size = 24
	}
	size = clamp(size, 6, 400)
	f := drawRegular
	if w := strings.ToLower(e.Weight); w == "bold" || w == "700" || w == "800" || w == "900" {
		f = drawBold
	}
	// A face per call: a font.Face is not safe for concurrent use, and
	// several pictures can be drawn at once. It caches one glyph: the default
	// 512 are allocated up front, hundreds of MB at the largest sizes.
	dc.SetFontFace(truetype.NewFace(f, &truetype.Options{Size: size, GlyphCacheEntries: 1}))
	dc.SetColor(parseColor(firstNonEmpty(e.Color, e.Fill), color.Black, alpha))

	ax := 0.0
	switch strings.ToLower(e.Align) {
	case "center", "centre", "middle":
		ax = 0.5
	case "right", "end":
		ax = 1
	}
	if mw := float64(e.MaxWidth); mw > 0 {
		lines := dc.WordWrap(text, mw)
		// Centre the wrapped block vertically on y, as for a single line.
		lineH := size * 1.25
		top := float64(e.Y) - lineH*float64(len(lines)-1)/2
		for i, l := range lines {
			dc.DrawStringAnchored(l, float64(e.X), top+lineH*float64(i), ax, 0.35)
		}
		return
	}
	dc.DrawStringAnchored(text, float64(e.X), float64(e.Y), ax, 0.35)
}

// namedColors covers the names a model reaches for most.
var namedColors = map[string]string{
	"white": "#ffffff", "black": "#000000", "red": "#e53935", "green": "#43a047", "blue": "#1e88e5",
	"yellow": "#fdd835", "orange": "#fb8c00", "purple": "#8e24aa", "gray": "#9e9e9e", "grey": "#9e9e9e",
	"navy": "#1a237e", "teal": "#00897b", "gold": "#c9a227",
}

// parseColor reads #rgb, #rrggbb, #rrggbbaa or a common name; anything else
// is fallback. alpha multiplies the colour's own alpha.
func parseColor(s string, fallback color.Color, alpha float64) color.Color {
	s = strings.ToLower(strings.TrimSpace(s))
	if hex, ok := namedColors[s]; ok {
		s = hex
	}
	s = strings.TrimPrefix(s, "#")
	if len(s) == 3 {
		s = string([]byte{s[0], s[0], s[1], s[1], s[2], s[2]})
	}
	if len(s) != 6 && len(s) != 8 {
		return withAlpha(fallback, alpha)
	}
	v, err := strconv.ParseUint(s, 16, 32)
	if err != nil {
		return withAlpha(fallback, alpha)
	}
	a := uint8(255)
	if len(s) == 8 {
		a = uint8(v)
		v >>= 8
	}
	c := color.NRGBA{R: uint8(v >> 16), G: uint8(v >> 8), B: uint8(v), A: a}
	return withAlpha(c, alpha)
}

func withAlpha(c color.Color, alpha float64) color.Color {
	n := color.NRGBAModel.Convert(c).(color.NRGBA)
	n.A = uint8(float64(n.A) * clamp(alpha, 0, 1))
	return n
}

func clamp(v, lo, hi float64) float64 { return math.Max(lo, math.Min(hi, v)) }

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
