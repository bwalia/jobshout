package blog

import (
	"bytes"
	"errors"
	"fmt"
	"hash/fnv"
	"image/color"
	"image/png"
	"math"
	"math/rand"
	"strconv"
	"strings"

	"github.com/fogleman/gg"
	"golang.org/x/image/font"
)

// Poster covers (CoverStylePoster) draw the article's scene as one familiar
// object in flat, printed colours: steps are stations on a tube map, hidden
// causes are a carrot under the soil, a failure spreading is a row of
// dominoes. The diagram and the card share one dark ground and one type
// layout, so a listing of them reads as the same picture over and over; here
// the object, the palette and the ground all change from post to post.
//
// Like them it needs no image model, and every word on it is a label the
// article supplied, set as type.

// posterPalette is one poster's inks. a, b and c are its three colours; the
// object is mostly a, and c marks the thing the cover is about.
type posterPalette struct{ bg, paper, ink, a, b, c rgb }

var posterPalettes = []posterPalette{
	{bg: rgb{0xd6, 0x45, 0x2b}, paper: rgb{0xfb, 0xf3, 0xe0}, ink: rgb{0x1d, 0x1a, 0x17}, a: rgb{0xf2, 0xb7, 0x2e}, b: rgb{0x2c, 0x5f, 0x8e}, c: rgb{0x1f, 0x7a, 0x5c}},
	{bg: rgb{0xe4, 0xe6, 0xd8}, paper: rgb{0xff, 0xff, 0xff}, ink: rgb{0x1b, 0x26, 0x2c}, a: rgb{0x2f, 0x6f, 0x8f}, b: rgb{0xe9, 0xa2, 0x3b}, c: rgb{0xd9, 0x4f, 0x30}},
	{bg: rgb{0xf0, 0xb4, 0x2d}, paper: rgb{0xfd, 0xf6, 0xe3}, ink: rgb{0x19, 0x15, 0x10}, a: rgb{0x1f, 0x4e, 0x79}, b: rgb{0xfb, 0xf1, 0xd2}, c: rgb{0xc7, 0x28, 0x1f}},
	{bg: rgb{0x1e, 0x6b, 0x5e}, paper: rgb{0xfa, 0xf4, 0xe6}, ink: rgb{0x12, 0x1e, 0x1b}, a: rgb{0xf3, 0xc2, 0x4b}, b: rgb{0x9c, 0xcf, 0xc0}, c: rgb{0xe8, 0x5d, 0x3d}},
	{bg: rgb{0xf6, 0xcf, 0xc6}, paper: rgb{0xff, 0xfa, 0xf3}, ink: rgb{0x2a, 0x16, 0x20}, a: rgb{0xb9, 0x2b, 0x4f}, b: rgb{0x2b, 0x6d, 0x77}, c: rgb{0xe5, 0x8a, 0x1f}},
	{bg: rgb{0x2a, 0x5c, 0x9a}, paper: rgb{0xfb, 0xf5, 0xe6}, ink: rgb{0x10, 0x1b, 0x2b}, a: rgb{0xf4, 0xd3, 0x5e}, b: rgb{0xa9, 0xcb, 0xe8}, c: rgb{0xee, 0x64, 0x4b}},
	{bg: rgb{0xcf, 0xe3, 0xea}, paper: rgb{0xff, 0xff, 0xfb}, ink: rgb{0x17, 0x20, 0x33}, a: rgb{0xe0, 0x6c, 0x2b}, b: rgb{0x3a, 0x7d, 0x5a}, c: rgb{0x23, 0x45, 0x8b}},
	{bg: rgb{0xee, 0xdf, 0xc2}, paper: rgb{0xff, 0xfc, 0xf2}, ink: rgb{0x22, 0x1c, 0x14}, a: rgb{0x6b, 0x8f, 0x3c}, b: rgb{0x8c, 0x4a, 0x2a}, c: rgb{0xd1, 0x3b, 0x3b}},
}

func (c rgb) luma() float64 {
	return 0.299*float64(c.r) + 0.587*float64(c.g) + 0.114*float64(c.b)
}

// poster draws one cover.
type poster struct {
	*pen
	posterPalette
}

// on is the ink that reads on a ground of colour c.
func (p *poster) on(c rgb) rgb {
	if c.luma() < 130 {
		return p.paper
	}
	return p.ink
}

// posterObjects are the objects each layout can be drawn as. The ones with a
// second object are the layouts writers choose most.
var posterObjects = map[coverLayout][]struct {
	name string
	draw func(*poster, coverScene)
}{
	layoutFlow:      {{"tube-map", (*poster).tubeMap}, {"notebook", (*poster).notebook}},
	layoutHub:       {{"switchboard", (*poster).switchboard}, {"sardine-tin", (*poster).tin}},
	layoutLoop:      {{"dial", (*poster).dial}},
	layoutBars:      {{"pencils", (*poster).pencils}},
	layoutVersus:    {{"signpost", (*poster).signpost}},
	layoutRipple:    {{"dominoes", (*poster).dominoes}},
	layoutTree:      {{"plant", (*poster).plant}},
	layoutIceberg:   {{"carrot", (*poster).carrot}},
	layoutHierarchy: {{"mobile", (*poster).mobile}},
	layoutThreshold: {{"gauge", (*poster).gauge}},
}

// drawPoster renders scene as a designW × designH PNG and names the object it
// drew. seed (the slug) fixes the object, palette and ground, so drawing the
// same article again gives the same picture.
//
// A scene with fewer than two labels is refused: its object would be empty,
// and the caller has the card for an article with nothing to label.
func drawPoster(scene coverScene, seed string) ([]byte, string, error) {
	if len(scene.Labels) < 2 {
		return nil, "", errors.New("poster: the scene has fewer than two labels")
	}
	if err := coverFonts(); err != nil {
		return nil, "", fmt.Errorf("cover fonts: %w", err)
	}
	h := fnv.New64a()
	_, _ = h.Write([]byte(seed))
	rnd := rand.New(rand.NewSource(int64(h.Sum64())))
	dc := gg.NewContext(int(designW), int(designH))
	p := &poster{
		pen:           &pen{dc: dc, faces: map[string]font.Face{}, rnd: rnd},
		posterPalette: posterPalettes[rnd.Intn(len(posterPalettes))],
	}
	if err := cardFonts(); err == nil && hasGlyphs(cardBold, strings.Join(scene.Labels, "")+scene.Stat) {
		p.bold, p.medium = cardBold, cardMedium
	}
	dc.SetLineJoin(gg.LineJoinRound)
	objects, ok := posterObjects[scene.Layout]
	if !ok {
		objects = posterObjects[layoutFlow]
	}
	o := objects[rnd.Intn(len(objects))]
	p.posterGround()
	o.draw(p, scene)

	var buf bytes.Buffer
	if err := png.Encode(&buf, dc.Image()); err != nil {
		return nil, "", err
	}
	return buf.Bytes(), o.name, nil
}

// posterGround is the flat ground, plain or with a quiet printed pattern.
func (p *poster) posterGround() {
	dc := p.dc
	dc.DrawRectangle(0, 0, designW, designH)
	p.fill(p.bg.a(1))
	shade := p.bg.mix(p.on(p.bg), 0.07).a(1)
	switch p.rnd.Intn(4) {
	case 0: // wide diagonal stripes
		for x := -designH; x < designW; x += 160 {
			p.poly(shade, x, designH, x+80, designH, x+80+designH, 0, x+designH, 0)
		}
	case 1: // printed dots
		for j, y := 0, 24.0; y < designH; j, y = j+1, y+48 {
			for x := 24.0 + float64(j%2)*24; x < designW; x += 48 {
				dc.DrawCircle(x, y, 6)
			}
		}
		p.fill(shade)
	case 2: // rays
		for i := 0; i < 24; i += 2 {
			a, b := float64(i)*math.Pi/12, float64(i+1)*math.Pi/12
			const r = 1400
			p.poly(shade, 800, 450, 800+r*math.Cos(a), 450+r*math.Sin(a), 800+r*math.Cos(b), 450+r*math.Sin(b))
		}
	}
}

// poly fills the polygon through the x, y pairs.
func (p *poster) poly(c color.Color, xy ...float64) {
	for i := 0; i+1 < len(xy); i += 2 {
		p.dc.LineTo(xy[i], xy[i+1])
	}
	p.dc.ClosePath()
	p.fill(c)
}

// rect fills a rectangle with slightly rounded corners and an ink outline.
func (p *poster) rect(x, y, w, h, r float64, c rgb) {
	p.box(x, y, w, h, r, c.a(1), p.ink.a(1), 6)
}

// shadow is the flat drop shadow printed under an object.
func (p *poster) shadow(x, y, w, h, r float64) {
	p.dc.DrawRoundedRectangle(x+16, y+18, w, h, r)
	p.fill(p.ink.a(0.22))
}

// centred sets s centred on (x, y) in width w, as large as fits from max to
// min on n lines.
func (p *poster) centred(s string, x, y, w, max, min float64, n int, c rgb) {
	p.set(s, x, y, w, max, min, n, c, 0.5)
}

// left sets s from x, its block centred on y.
func (p *poster) left(s string, x, y, w, max, min float64, n int, c rgb) {
	p.set(s, x, y, w, max, min, n, c, 0)
}

func (p *poster) set(s string, x, y, w, max, min float64, n int, c rgb, ax float64) {
	size, ls := p.fitLines(s, w, max, min, n, true)
	p.face(true, size)
	p.dc.SetColor(c.a(1))
	lead := size * 1.12
	top := y - lead*float64(len(ls)-1)/2
	for i, l := range ls {
		p.str(l, x, top+lead*float64(i), ax, 0.35)
	}
}

// posterLabels is the scene's labels, at most n.
func posterLabels(s coverScene, n int) []string {
	if len(s.Labels) > n {
		return s.Labels[:n]
	}
	return s.Labels
}

// tubeMap draws steps as stations on a line, the last one the interchange.
func (p *poster) tubeMap(s coverScene) {
	labels := posterLabels(s, 5)
	n := len(labels)
	line := func(c rgb, xy ...float64) {
		p.dc.SetLineCap(gg.LineCapRound)
		for i := 0; i+1 < len(xy); i += 2 {
			p.dc.LineTo(xy[i], xy[i+1])
		}
		p.stroke(c.a(1), 34)
	}
	line(p.b, -40, 760, 520, 760, 700, 940)
	line(p.c, 760, 940, 1000, 700, 1640, 700)
	main := p.a
	line(main, -40, 560, 640, 560, 760, 440, 1640, 440)
	at := func(x float64) float64 {
		switch {
		case x < 640:
			return 560
		case x < 760:
			return 560 - (x - 640)
		}
		return 440
	}
	gap := 0.0
	if n > 1 {
		gap = 1240 / float64(n-1)
	}
	for i, l := range labels {
		x := 180 + gap*float64(i)
		if n == 1 {
			x = 800
		}
		y, r, c := at(x), 34.0, p.paper
		if i == n-1 {
			r, c = 56, p.c
		}
		p.disc(x, y, r, c.a(1), p.ink.a(1), 12)
		if i == n-1 {
			p.disc(x, y, 18, p.paper.a(1), p.ink.a(1), 6)
		}
		p.centred(l, x, y-r-82, math.Max(gap-34, 270), 48, 26, 3, p.on(p.bg))
	}
}

// notebook writes the steps down an open page, ticked as they are done.
func (p *poster) notebook(s coverScene) {
	labels := posterLabels(s, 5)
	dc := p.dc
	dc.Push()
	dc.RotateAbout(gg.Radians(-4), 800, 450)
	p.shadow(330, 60, 900, 800, 14)
	p.rect(330, 60, 900, 800, 14, p.paper)
	for y := 180.0; y < 840; y += 62 {
		dc.DrawLine(350, y, 1210, y)
	}
	p.stroke(p.b.a(0.45), 3)
	dc.DrawLine(470, 64, 470, 856)
	p.stroke(p.c.a(0.8), 4)
	for y := 110.0; y < 840; y += 60 {
		p.disc(330, y, 15, p.bg.a(1), p.ink.a(1), 6)
	}
	gap := 620 / float64(max(len(labels), 1))
	for i, l := range labels {
		y := 150 + gap*(float64(i)+0.5)
		dc.DrawRectangle(386, y-26, 52, 52)
		p.stroke(p.ink.a(1), 6)
		if i < len(labels)-1 {
			p.check(414, y-4, 30, p.c.a(1))
		}
		p.left(l, 510, y, 620, 64, 34, 1, p.ink)
	}
	dc.Pop()
	p.pencil(1290, 640, -52, 460, 62, p.a)
}

// pencil draws a pencil with its tip at (x, y), lying away from it at deg.
func (p *poster) pencil(x, y, deg, length, w float64, c rgb) {
	dc := p.dc
	dc.Push()
	dc.Translate(x, y)
	dc.Rotate(gg.Radians(deg))
	const tip = 90
	dc.DrawRectangle(tip, -w/2, length, w)
	p.fill(c.a(1))
	dc.DrawRectangle(tip, -w/6, length, w/3)
	p.fill(c.mix(p.paper, 0.35).a(1))
	p.poly(p.paper.mix(rgb{0xd9, 0xa8, 0x6c}, 0.55).a(1), 0, 0, tip, -w/2, tip, w/2)
	p.poly(p.ink.a(1), 0, 0, tip*0.34, -w*0.17, tip*0.34, w*0.17)
	dc.LineTo(0, 0)
	dc.LineTo(tip, -w/2)
	dc.LineTo(tip+length, -w/2)
	dc.LineTo(tip+length, w/2)
	dc.LineTo(tip, w/2)
	dc.ClosePath()
	p.stroke(p.ink.a(1), 6)
	dc.Pop()
}

// switchboard plugs one core into the things it joins.
func (p *poster) switchboard(s coverScene) {
	labels := posterLabels(s, 6)
	core, things := labels[0], labels[1:]
	p.shadow(110, 230, 430, 440, 26)
	p.rect(110, 230, 430, 440, 26, p.a)
	p.centred(core, 325, 440, 370, 70, 34, 4, p.on(p.a))
	n := len(things)
	gap := 760 / float64(max(n, 1))
	cables := []rgb{p.c, p.b, p.paper, p.c, p.b}
	for i, l := range things {
		y := 70 + gap*(float64(i)+0.5)
		y0 := 450 + (float64(i)-float64(n-1)/2)*66
		h := math.Min(gap-34, 122)
		p.shadow(960, y-h/2, 540, h, 14)
		p.rect(960, y-h/2, 540, h, 14, p.paper)
		for _, w := range []struct {
			c rgb
			w float64
		}{{p.ink, 34}, {cables[i%len(cables)], 22}} {
			p.dc.SetLineCap(gg.LineCapRound)
			p.dc.MoveTo(550, y0)
			p.dc.CubicTo(800, y0, 700, y, 950, y)
			p.stroke(w.c.a(1), w.w)
		}
		p.disc(540, y0, 24, p.ink.a(1), p.ink.a(1), 1)
		p.disc(976, y, 30, p.ink.a(1), p.paper.a(1), 6)
		p.left(l, 1034, y, 440, 50, 26, 2, p.ink)
	}
}

// tin packs the parts side by side in one sardine tin named for the core.
func (p *poster) tin(s coverScene) {
	labels := posterLabels(s, 6)
	core, things := labels[0], labels[1:]
	dc := p.dc
	p.shadow(90, 220, 1420, 640, 110)
	p.rect(90, 220, 1420, 640, 110, p.b)
	p.rect(140, 268, 1320, 544, 80, p.a)
	// The rolled-back lid, with the name on it.
	p.shadow(330, 46, 940, 150, 75)
	p.rect(330, 46, 940, 150, 75, p.paper)
	p.centred(core, 800, 121, 800, 74, 36, 1, p.ink)
	n := float64(max(len(things), 1))
	gap := 500 / n
	for i, l := range things {
		y, h := 290+gap*(float64(i)+0.5), math.Min(gap*0.84, 128)
		dir := 1.0
		if i%2 == 1 {
			dir = -1
		}
		x := func(v float64) float64 { return 800 + dir*v }
		body := p.paper.mix(p.b, 0.12*float64(i%3))
		// Tail, then body, eye and gill.
		dc.MoveTo(x(-440), y)
		dc.LineTo(x(-590), y-h*0.46)
		dc.LineTo(x(-550), y)
		dc.LineTo(x(-590), y+h*0.46)
		dc.ClosePath()
		dc.SetColor(body.a(1))
		dc.FillPreserve()
		p.stroke(p.ink.a(1), 6)
		dc.MoveTo(x(-470), y)
		dc.CubicTo(x(-300), y-h*0.68, x(420), y-h*0.68, x(590), y)
		dc.CubicTo(x(420), y+h*0.68, x(-300), y+h*0.68, x(-470), y)
		dc.ClosePath()
		dc.SetColor(body.a(1))
		dc.FillPreserve()
		p.stroke(p.ink.a(1), 6)
		p.disc(x(510), y-h*0.07, 11, p.ink.a(1), p.ink.a(1), 1)
		dc.MoveTo(x(440), y-h*0.32)
		dc.QuadraticTo(x(405), y, x(440), y+h*0.32)
		p.stroke(p.ink.a(1), 5)
		p.centred(l, x(0), y, 720, math.Min(58, h*0.56), 24, 1, p.ink)
	}
}

// dial is a knob with the stages round it.
func (p *poster) dial(s coverScene) {
	labels := posterLabels(s, 4)
	n := len(labels)
	dc := p.dc
	const cx, cy, r = 800.0, 450.0, 290.0
	angles := []float64{-145, -35, 35, 145}
	if n == 3 {
		angles = []float64{-145, -35, 35}
	}
	p.dc.DrawCircle(cx+18, cy+22, r)
	p.fill(p.ink.a(0.22))
	p.disc(cx, cy, r, p.paper.a(1), p.ink.a(1), 10)
	for i := 0; i < 60; i++ {
		a := float64(i) * math.Pi / 30
		r0 := r - 34
		if i%5 == 0 {
			r0 = r - 56
		}
		dc.DrawLine(cx+r0*math.Cos(a), cy+r0*math.Sin(a), cx+(r-18)*math.Cos(a), cy+(r-18)*math.Sin(a))
	}
	p.stroke(p.ink.a(0.7), 5)
	p.disc(cx, cy, 190, p.a.a(1), p.ink.a(1), 8)
	last := n - 1
	dc.Push()
	dc.RotateAbout(gg.Radians(angles[last]), cx, cy)
	p.rect(cx-150, cy-34, 380, 68, 34, p.c)
	p.disc(cx+190, cy, 14, p.paper.a(1), p.paper.a(1), 1)
	dc.Pop()
	for i, l := range labels {
		a := gg.Radians(angles[i])
		x0, y0 := cx+(r+10)*math.Cos(a), cy+(r+10)*math.Sin(a)
		side := 1.0
		if math.Cos(a) < 0 {
			side = -1
		}
		tx, ty := cx+side*550, cy+math.Sin(a)*470
		c := p.on(p.bg)
		dc.MoveTo(x0, y0)
		dc.LineTo(tx-side*205, ty)
		p.stroke(c.a(1), 6)
		fill := p.paper
		if i == last {
			fill = p.c
		}
		p.shadow(tx-215, ty-86, 430, 172, 16)
		p.rect(tx-215, ty-86, 430, 172, 16, fill)
		p.centred(strconv.Itoa(i+1)+". "+l, tx, ty, 380, 52, 28, 2, p.on(fill))
	}
}

// pencils stands the steps of a rising or falling number side by side.
func (p *poster) pencils(s coverScene) {
	labels := posterLabels(s, 5)
	n := len(labels)
	names, values, known := make([]string, n), make([]float64, n), true
	top := 0.0
	for i, l := range labels {
		names[i] = l
		m := labelValue.FindStringSubmatch(l)
		if m == nil {
			known = false
			continue
		}
		names[i] = m[1]
		values[i], _ = strconv.ParseFloat(m[2], 64)
		top = math.Max(top, values[i])
	}
	// Without numbers the pencils only show the direction the article gives,
	// falling when it gives none, as the diagram's bars do.
	falling := !strings.HasPrefix(s.Stat, "+")
	if len(s.Trend) > 1 {
		falling = s.Trend[len(s.Trend)-1] < s.Trend[0]
	}
	colours := []rgb{p.a, p.b, p.c}
	gap := 1400 / float64(n)
	w := math.Min(gap*0.52, 170)
	for i := range labels {
		share := float64(i+1) / float64(n)
		if falling {
			share = float64(n-i) / float64(n)
		}
		if known && top > 0 {
			share = values[i] / top
		}
		x := 100 + gap*(float64(i)+0.5)
		c := colours[i%len(colours)]
		if c.luma() > p.bg.luma()-18 && c.luma() < p.bg.luma()+18 {
			c = p.paper
		}
		length := 60 + 430*share
		p.pencil(x, 720-length-90, 90, length, w, c)
		if known {
			p.centred(strconv.FormatFloat(values[i], 'f', -1, 64), x, 720-length-140, gap-20, 60, 34, 1, p.on(p.bg))
		}
	}
	p.dc.DrawRectangle(0, 700, designW, 200)
	p.fill(p.paper.a(1))
	p.dc.DrawRectangle(0, 700, designW, 8)
	p.fill(p.ink.a(1))
	for i, l := range names {
		p.centred(l, 100+gap*(float64(i)+0.5), 800, gap-26, 46, 24, 3, p.ink)
	}
}

// signpost points the two sides of a choice opposite ways.
func (p *poster) signpost(s coverScene) {
	dc := p.dc
	dc.DrawEllipse(300, 980, 900, 260)
	p.fill(p.b.a(1))
	dc.DrawEllipse(1300, 1010, 900, 240)
	p.fill(p.b.mix(p.ink, 0.18).a(1))
	p.rect(768, 90, 64, 760, 8, p.paper.mix(rgb{0x9a, 0x6b, 0x3f}, 0.7))
	arm := func(l string, y, dir float64, c rgb) {
		const h = 190.0
		x := func(v float64) float64 { return 800 + dir*v }
		path := func(dx, dy float64) {
			dc.MoveTo(x(-170)+dx, y+dy)
			dc.LineTo(x(560)+dx, y+dy)
			dc.LineTo(x(690)+dx, y+h/2+dy)
			dc.LineTo(x(560)+dx, y+h+dy)
			dc.LineTo(x(-170)+dx, y+h+dy)
			dc.ClosePath()
		}
		path(16, 18)
		p.fill(p.ink.a(0.22))
		path(0, 0)
		dc.SetColor(c.a(1))
		dc.FillPreserve()
		p.stroke(p.ink.a(1), 8)
		p.centred(l, x(215), y+h/2+6, 660, 74, 36, 2, p.on(c))
	}
	arm(label(s.Labels, 0, ""), 170, 1, p.paper)
	arm(label(s.Labels, 1, ""), 430, -1, p.c)
}

// dominoes topples a row of tiles towards the last one, each named on the
// shelf under it.
func (p *poster) dominoes(s coverScene) {
	labels := posterLabels(s, 5)
	n := len(labels)
	dc := p.dc
	const shelf, w, h = 640.0, 96.0, 430.0
	gap := 1400 / float64(n)
	for i := range labels {
		x := 100 + gap*(float64(i)+0.5)
		// The first has fallen furthest; the last still stands.
		lean := 46 * float64(n-1-i) / float64(max(n-1, 1))
		c := p.paper
		if i == n-1 {
			c = p.c
		} else if i%2 == 1 {
			c = p.a
		}
		dc.Push()
		dc.RotateAbout(gg.Radians(lean), x+w/2, shelf)
		p.shadow(x-w/2, shelf-h, w, h, 14)
		p.rect(x-w/2, shelf-h, w, h, 14, c)
		dot := p.on(c).a(1)
		dc.DrawLine(x-w/2+14, shelf-h/2, x+w/2-14, shelf-h/2)
		p.stroke(dot, 6)
		for _, at := range []struct{ base, pips float64 }{{shelf - h*0.75, float64(i%3 + 1)}, {shelf - h*0.25, float64((i+1)%3 + 1)}} {
			for d := 0.0; d < at.pips; d++ {
				p.disc(x, at.base+(d-(at.pips-1)/2)*46, 13, dot, dot, 1)
			}
		}
		dc.Pop()
	}
	dc.DrawRectangle(0, shelf, designW, designH-shelf)
	p.fill(p.paper.a(1))
	dc.DrawRectangle(0, shelf, designW, 10)
	p.fill(p.ink.a(1))
	for i, l := range labels {
		p.centred(l, 100+gap*(float64(i)+0.5), 770, gap-26, 50, 26, 3, p.ink)
	}
}

// plant keeps the strong stems and cuts the weak ones back.
func (p *poster) plant(s coverScene) {
	dc := p.dc
	green := rgb{0x3c, 0x7a, 0x4a}
	if p.bg.luma() < 120 {
		green = rgb{0x9b, 0xcb, 0x7a}
	}
	const cx, soil = 620.0, 620.0
	tips := []struct {
		x, y float64
		kept bool
	}{{230, 430, false}, {400, 330, false}, {650, 130, true}, {850, 360, false}, {930, 470, false}}
	for _, t := range tips {
		dc.SetLineCap(gg.LineCapRound)
		dc.MoveTo(cx, soil)
		dc.QuadraticTo(cx+(t.x-cx)*0.25, t.y+120, t.x, t.y)
		c := green
		if !t.kept {
			c = green.mix(p.bg, 0.45)
		}
		p.stroke(c.a(1), 20)
		if !t.kept {
			p.disc(t.x, t.y, 17, p.paper.a(1), p.ink.a(1), 5)
			continue
		}
		for i := 0; i < 4; i++ {
			y := t.y + 110 + float64(i)*84
			side := 1 - 2*float64(i%2)
			dc.Push()
			dc.RotateAbout(gg.Radians(-28*side), t.x, y)
			dc.DrawEllipse(t.x+side*72, y, 70, 28)
			p.fill(green.a(1))
			dc.Pop()
		}
		for i := 0; i < 8; i++ {
			a := float64(i) * math.Pi / 4
			p.disc(t.x+62*math.Cos(a), t.y+62*math.Sin(a), 36, p.c.a(1), p.c.mix(p.ink, 0.25).a(1), 4)
		}
		p.disc(t.x, t.y, 40, p.a.a(1), p.ink.a(1), 5)
	}
	p.poly(p.b.a(1), 370, 620, 870, 620, 810, 870, 430, 870)
	p.rect(340, 590, 560, 70, 10, p.b)
	pot := label(s.Labels, len(s.Labels)-1, "")
	p.centred(pot, cx, 765, 370, 50, 26, 2, p.on(p.b))
	// The tag on the stem that was kept.
	if len(s.Labels) > 1 {
		p.dc.DrawLine(752, 150, 1010, 150)
		p.stroke(p.on(p.bg).a(1), 5)
		p.shadow(1000, 90, 500, 200, 16)
		p.rect(1000, 90, 500, 200, 16, p.paper)
		p.disc(1032, 150, 10, p.ink.a(1), p.ink.a(1), 1)
		p.centred(s.Labels[0], 1262, 190, 420, 60, 30, 2, p.ink)
	}
	for i, l := range s.Labels {
		if i == 0 || i == len(s.Labels)-1 || i > 3 {
			continue
		}
		p.left(l, 1040, 330+float64(i)*84, 480, 46, 26, 1, p.on(p.bg))
		p.disc(1012, 330+float64(i)*84, 9, p.c.a(1), p.c.a(1), 1)
	}
}

// carrot puts what shows above the soil and what matters under it.
func (p *poster) carrot(s coverScene) {
	dc := p.dc
	const ground, cx = 320.0, 800.0
	earth := rgb{0x5a, 0x3b, 0x28}
	dc.DrawRectangle(0, ground, designW, designH-ground)
	p.fill(earth.a(1))
	for i := 0; i < 70; i++ {
		dc.DrawEllipse(p.rnd.Float64()*designW, ground+30+p.rnd.Float64()*540, 6+p.rnd.Float64()*9, 5)
	}
	p.fill(earth.mix(p.paper, 0.2).a(1))
	dc.DrawRectangle(0, ground, designW, 16)
	p.fill(rgb{0x4f, 0x86, 0x3f}.a(1))
	leaf := rgb{0x3f, 0x8a, 0x4b}
	if p.bg.luma() < 120 {
		leaf = rgb{0x8f, 0xc9, 0x6e}
	}
	for _, d := range []float64{-58, -34, -12, 12, 34, 58} {
		dc.Push()
		dc.RotateAbout(gg.Radians(d), cx, ground+10)
		dc.DrawEllipse(cx, ground-128, 26, 132)
		dc.SetColor(leaf.a(1))
		dc.FillPreserve()
		p.stroke(p.ink.a(1), 5)
		dc.Pop()
	}
	orange := rgb{0xee, 0x7b, 0x26}
	dc.MoveTo(cx-130, ground+6)
	dc.CubicTo(cx-130, ground+250, cx-40, ground+470, cx, ground+560)
	dc.CubicTo(cx+40, ground+470, cx+130, ground+250, cx+130, ground+6)
	dc.ClosePath()
	dc.SetColor(orange.a(1))
	dc.FillPreserve()
	p.stroke(p.ink.a(1), 8)
	for i, y := range []float64{90, 180, 270, 360} {
		half := 78 - float64(i)*15
		x := cx - 96 + float64(i)*17
		if i%2 == 1 {
			x = cx + 96 - float64(i)*17 - half
		}
		dc.DrawLine(x, ground+y, x+half, ground+y+8)
	}
	p.stroke(orange.mix(p.ink, 0.4).a(1), 6)
	// What shows, on a sign; what is under it, beside the root.
	p.rect(1196, 200, 22, 130, 4, p.paper)
	p.shadow(980, 56, 460, 160, 12)
	p.rect(980, 56, 460, 160, 12, p.paper)
	p.centred(label(s.Labels, 0, ""), 1210, 136, 410, 54, 28, 2, p.ink)
	hidden := s.Labels
	if len(hidden) > 0 {
		hidden = hidden[1:]
	}
	if len(hidden) > 5 {
		hidden = hidden[:5]
	}
	for i, l := range hidden {
		y := ground + 96 + float64(i)*92
		side := 1 - 2*float64(i%2)
		edge := cx + side*(122-float64(i)*18)
		dc.DrawLine(edge, y, cx+side*240, y)
		p.stroke(p.paper.a(1), 5)
		if side > 0 {
			p.left(l, cx+262, y, 500, 54, 28, 2, p.paper)
			continue
		}
		p.set(l, cx-262, y, 500, 54, 28, 2, p.paper, 1)
	}
}

// mobile hangs the units from the one rule that holds them.
func (p *poster) mobile(s coverScene) {
	dc := p.dc
	str := p.on(p.bg).a(1)
	dc.DrawLine(800, 0, 800, 90)
	p.stroke(str, 6)
	units := s.Labels
	if len(units) > 0 {
		units = units[1:]
	}
	if len(units) > 3 {
		units = units[:3]
	}
	drops := []float64{600, 690, 560}
	xs := []float64{300, 800, 1300}
	if len(units) == 2 {
		xs = []float64{420, 1180}
	}
	colours := []rgb{p.a, p.c, p.paper}
	for i, l := range units {
		x, y := xs[i], drops[i]
		dc.DrawLine(x, 210, x, y-140)
		p.stroke(str, 6)
		c := colours[i]
		switch i {
		case 0:
			dc.DrawCircle(x+14, y+16, 165)
			p.fill(p.ink.a(0.22))
			p.disc(x, y, 165, c.a(1), p.ink.a(1), 8)
		case 1:
			p.shadow(x-165, y-140, 330, 280, 14)
			p.rect(x-165, y-140, 330, 280, 14, c)
		default:
			dc.DrawRegularPolygon(6, x+14, y+16, 180, 0)
			p.fill(p.ink.a(0.22))
			dc.DrawRegularPolygon(6, x, y, 180, 0)
			dc.SetColor(c.a(1))
			dc.FillPreserve()
			p.stroke(p.ink.a(1), 8)
		}
		p.centred(l, x, y, 264, 48, 26, 3, p.on(c))
	}
	p.shadow(170, 84, 1260, 136, 20)
	p.rect(170, 84, 1260, 136, 20, p.paper)
	p.centred(label(s.Labels, 0, ""), 800, 152, 1160, 72, 38, 1, p.ink)
}

// gauge swings a needle past the line.
func (p *poster) gauge(s coverScene) {
	dc := p.dc
	const cx, cy, r = 800.0, 640.0, 400.0
	// Past the line is red whatever the palette: green there reads as good.
	danger := rgb{0xc9, 0x2a, 0x20}
	dc.DrawCircle(cx+16, cy+18, r+50)
	p.fill(p.ink.a(0.18))
	p.disc(cx, cy, r+50, p.paper.a(1), p.ink.a(1), 10)
	arc := func(from, to float64, c rgb) {
		dc.SetLineCap(gg.LineCapButt)
		dc.DrawArc(cx, cy, r-40, gg.Radians(from), gg.Radians(to))
		p.stroke(c.a(1), 90)
	}
	arc(180, 250, p.b)
	arc(252, 306, p.a)
	arc(308, 360, danger)
	for a := 180.0; a <= 360; a += 18 {
		t := gg.Radians(a)
		dc.DrawLine(cx+(r-130)*math.Cos(t), cy+(r-130)*math.Sin(t), cx+(r-96)*math.Cos(t), cy+(r-96)*math.Sin(t))
	}
	p.stroke(p.ink.a(1), 6)
	dc.Push()
	dc.RotateAbout(gg.Radians(-24), cx, cy)
	p.poly(p.ink.a(1), cx-60, cy-16, cx+r-60, cy, cx-60, cy+16)
	dc.Pop()
	p.disc(cx, cy, 44, p.ink.a(1), p.paper.a(1), 8)
	dc.DrawRectangle(0, 740, designW, 160)
	p.fill(p.ink.a(1))
	p.centred(label(s.Labels, 1, label(s.Labels, 0, "")), cx, 820, 900, 72, 36, 1, p.paper)
	plate := func(x, y float64, l string, c rgb) {
		if l == "" {
			return
		}
		p.shadow(x-165, y-75, 330, 150, 14)
		p.rect(x-165, y-75, 330, 150, 14, c)
		p.centred(l, x, y, 290, 46, 26, 2, p.on(c))
	}
	if len(s.Labels) > 1 {
		plate(190, 330, s.Labels[0], p.paper)
	}
	plate(1410, 330, label(s.Labels, 2, ""), danger)
	plate(1410, 560, label(s.Labels, 3, ""), p.paper)
}
