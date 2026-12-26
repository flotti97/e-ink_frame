package radar

import (
	"fmt"
	"image"
	"math"
	"time"

	"github.com/flotti97/e-ink_frame/canvas"
)

// Gray is how Precipitation of intensity p looks on the panel: darker the
// heavier. Water is canvas.Pale, lighter than any.
func Gray(p Precipitation) uint8 {
	switch p.Intensity() {
	case Light:
		return canvas.Light
	case Moderate:
		return 153
	case Heavy:
		return 102
	case Intense:
		return 51
	case Extreme:
		return canvas.Black
	}
	return canvas.White
}

// snowGap reports whether pixel x, y is in one of the white stripes that
// set snow apart from rain.
func snowGap(x, y int) bool { return (x+y)%9 < 3 }

// Draw draws the Radar for e: the map with the precipitation, name for the
// place at its centre, and when the radar saw it, as of now.
func Draw(e *Echo, name string, now time.Time) *image.Gray {
	v := e.View
	c := canvas.New(v.Size.X, v.Size.Y, canvas.White)

	// The base map, a little beyond the edges so lines run off the panel.
	area := v.box()
	pad := (area.E - area.W) * 0.02
	area = box{area.W - pad, area.S - pad, area.E + pad, area.N + pad}
	var water, coast, lakeLines, countries, states canvas.Path
	var towns []town
	ring := []canvas.Pt{}
	err := walk(area, func(layer int, pts []lonLat) {
		ring = ring[:0]
		for _, p := range pts {
			x, y := v.at(p)
			ring = append(ring, canvas.Pt{X: x, Y: y})
		}
		switch layer {
		case layerOcean, layerLakes:
			water.Ring(ring) // a fill needs the whole ring, however far it reaches
			ring = append(ring, ring[0])
		}
		for _, run := range onPanel(ring, v.Size) {
			switch layer {
			case layerOcean:
				coast.Line(2.5, run...)
			case layerLakes:
				lakeLines.Line(1.6, run...)
			case layerCountries:
				countries.Line(4, run...)
			case layerStates:
				states.Dashes(1.8, 10, 7, run...)
			}
		}
	}, func(t town) { towns = append(towns, t) })
	if err != nil {
		// The precipitation still shows where it is around the place.
		towns = nil
	}
	c.Fill(&water, canvas.Pale)

	// The precipitation, under the lines.
	for y := 0; y < v.Size.Y; y++ {
		for x := 0; x < v.Size.X; x++ {
			p := e.At(x, y)
			if p == None {
				continue
			}
			g := Gray(p)
			if p.IsSnow() && snowGap(x, y) {
				g = canvas.White
			}
			c.Img.Pix[c.Img.PixOffset(x, y)] = g
		}
	}

	c.Fill(&states, canvas.Dark)
	c.Fill(&lakeLines, canvas.Dark)
	c.Fill(&coast, canvas.Dark)
	c.Fill(&countries, canvas.Black)

	// Boxes the map labels keep clear of.
	title := drawTitle(c, name, e.Time, now)
	legend := drawLegend(c)
	scale := drawScale(c, v)
	centre := image.Pt(v.Size.X/2, v.Size.Y/2)
	taken := []image.Rectangle{title, legend, scale, image.Rectangle{centre, centre}.Inset(-40)}
	drawTowns(c, v, towns, taken)
	drawMarker(c, centre)
	return c.Finish()
}

// onPanel cuts a line to the runs of it that cross a panel of this size,
// so lines reaching far off it, such as a sea's coast, cost nothing there.
// The runs share pts' memory.
func onPanel(pts []canvas.Pt, size image.Point) [][]canvas.Pt {
	const out = 20 // pixels past the edge still drawn, for line ends
	x0, y0, x1, y1 := float64(-out), float64(-out), float64(size.X+out), float64(size.Y+out)
	var runs [][]canvas.Pt
	start := -1
	for i := 1; i < len(pts); i++ {
		a, b := pts[i-1], pts[i]
		in := max(a.X, b.X) >= x0 && min(a.X, b.X) <= x1 && max(a.Y, b.Y) >= y0 && min(a.Y, b.Y) <= y1
		switch {
		case in && start < 0:
			start = i - 1
		case !in && start >= 0:
			runs = append(runs, pts[start:i])
			start = -1
		}
	}
	if start >= 0 {
		runs = append(runs, pts[start:])
	}
	return runs
}

const margin = 40

// panel draws a white box with a dark edge and returns it.
func panel(c *canvas.Canvas, r image.Rectangle) image.Rectangle {
	c.Rect(r, canvas.Dark)
	c.Rect(r.Inset(3), canvas.White)
	return r
}

func drawTitle(c *canvas.Canvas, name string, seen, now time.Time) image.Rectangle {
	head := canvas.Text{Font: canvas.Serif, Size: 72, Gray: canvas.Black}
	sub := canvas.Text{Font: canvas.Medium, Size: 34, Gray: canvas.Dark}
	when := "Rain and snow at " + seen.In(now.Location()).Format("15:04")
	if age := now.Sub(seen); age > 30*time.Minute {
		when = fmt.Sprintf("Rain and snow at %s, %s ago", seen.In(now.Location()).Format("15:04"), age.Round(time.Minute))
	}
	w := max(head.Width(name), sub.Width(when)) + 2*36
	r := panel(c, image.Rect(margin, margin, margin+w, margin+170))
	c.Draw(head, r.Min.X+36, r.Min.Y+84, name)
	c.Draw(sub, r.Min.X+36, r.Min.Y+138, when)
	return r
}

func drawLegend(c *canvas.Canvas) image.Rectangle {
	label := canvas.Text{Font: canvas.Regular, Size: 28, Gray: canvas.Black}
	keys := []struct {
		p    Precipitation
		name string
	}{
		{Light, "light"}, {Moderate, "moderate"}, {Heavy, "heavy"},
		{Intense, "intense"}, {Extreme, "extreme"}, {Moderate | Snow, "snow"},
	}
	const sw, gap = 44, 18
	width := 36
	for _, k := range keys {
		width += sw + 12 + label.Width(k.name) + gap
	}
	width += 36 - gap
	b := c.Bounds()
	r := panel(c, image.Rect(margin, b.Max.Y-margin-96, margin+width, b.Max.Y-margin))
	x, y := r.Min.X+36, r.Min.Y+26
	for _, k := range keys {
		sq := image.Rect(x, y, x+sw, y+sw)
		c.Pattern(sq, func(px, py int) uint8 {
			if k.p.IsSnow() && snowGap(px, py) {
				return canvas.White
			}
			return Gray(k.p)
		})
		outline(c, sq)
		c.Draw(label, x+sw+12, y+sw-10, k.name)
		x += sw + 12 + label.Width(k.name) + gap
	}
	return r
}

// outline draws a thin dark edge round r.
func outline(c *canvas.Canvas, r image.Rectangle) {
	c.Rect(image.Rect(r.Min.X, r.Min.Y, r.Max.X, r.Min.Y+2), canvas.Dark)
	c.Rect(image.Rect(r.Min.X, r.Max.Y-2, r.Max.X, r.Max.Y), canvas.Dark)
	c.Rect(image.Rect(r.Min.X, r.Min.Y, r.Min.X+2, r.Max.Y), canvas.Dark)
	c.Rect(image.Rect(r.Max.X-2, r.Min.Y, r.Max.X, r.Max.Y), canvas.Dark)
}

// drawScale draws a bar of a round number of kilometres, and the sources,
// in the bottom-right corner.
func drawScale(c *canvas.Canvas, v View) image.Rectangle {
	mid := unproject(float64(v.Origin.X+v.Size.X/2), float64(v.Origin.Y+v.Size.Y/2))
	mPerPx := 40075016.686 * math.Cos(mid.Lat*math.Pi/180) / world
	km := 10.0
	for _, k := range []float64{10, 20, 50, 100, 200, 500} {
		if k*1000/mPerPx <= 320 {
			km = k
		}
	}
	px := int(km * 1000 / mPerPx)
	small := canvas.Text{Font: canvas.Regular, Size: 22, Gray: canvas.Dark, Align: canvas.Right, Halo: 3, Back: canvas.White}
	label := canvas.Text{Font: canvas.Medium, Size: 28, Gray: canvas.Black, Halo: 3, Back: canvas.White}
	b := c.Bounds()
	x1, y := b.Max.X-margin, b.Max.Y-margin-44
	x0 := x1 - px
	ends := []canvas.Pt{{X: float64(x0), Y: float64(y - 14)}, {X: float64(x0), Y: float64(y)},
		{X: float64(x1), Y: float64(y)}, {X: float64(x1), Y: float64(y - 14)}}
	var halo, bar canvas.Path
	halo.Line(11, ends...)
	bar.Line(5, ends...)
	c.Fill(&halo, canvas.White)
	c.Fill(&bar, canvas.Black)
	l := c.Draw(label, x0+12, y-14, fmt.Sprintf("%.0f km", km))
	s := c.Draw(small, x1, b.Max.Y-margin, "Radar: RainViewer · Map: Natural Earth")
	return image.Rect(min(x0, s.Min.X), l.Min.Y, x1, b.Max.Y-margin).Inset(-12)
}

// drawTowns names the biggest towns on the map that fit without crowding.
func drawTowns(c *canvas.Canvas, v View, towns []town, taken []image.Rectangle) {
	label := canvas.Text{Font: canvas.Medium, Size: 30, Gray: canvas.Black, Halo: 4, Back: canvas.White}
	const maxTowns = 24
	shown := 0
	for _, t := range towns {
		if shown == maxTowns {
			break
		}
		fx, fy := v.at(t.At)
		x, y := int(math.Round(fx)), int(math.Round(fy))
		w, h := label.Width(t.Name), label.Ascent()
		r := image.Rect(x-8, y-h/2-8, x+18+w+8, y+h/2+8)
		if !r.In(c.Bounds().Inset(margin / 2)) {
			continue
		}
		clear := true
		for _, o := range taken {
			if r.Overlaps(o) {
				clear = false
				break
			}
		}
		if !clear {
			continue
		}
		var dot canvas.Path
		dot.Circle(canvas.Pt{X: fx, Y: fy}, 9)
		c.Fill(&dot, canvas.White)
		dot = canvas.Path{}
		dot.Circle(canvas.Pt{X: fx, Y: fy}, 6)
		c.Fill(&dot, canvas.Black)
		c.Draw(label, x+18, y+h/2, t.Name)
		taken = append(taken, r.Inset(-14))
		shown++
	}
}

// drawMarker marks the place the Radar is for.
func drawMarker(c *canvas.Canvas, at image.Point) {
	p := canvas.Pt{X: float64(at.X), Y: float64(at.Y)}
	var m canvas.Path
	m.Circle(p, 30)
	c.Fill(&m, canvas.White)
	m = canvas.Path{}
	m.Circle(p, 25)
	c.Fill(&m, canvas.Black)
	m = canvas.Path{}
	m.Circle(p, 18)
	c.Fill(&m, canvas.White)
	m = canvas.Path{}
	m.Circle(p, 9)
	c.Fill(&m, canvas.Black)
}
