// Package canvas draws the pages the Frame makes itself, such as the
// Forecast and the Radar: anti-aliased shapes, lines and text on a gray
// picture, finished in the panel's 16 gray levels.
package canvas

import (
	"image"
	"image/draw"
	"math"

	"golang.org/x/image/vector"
)

// Gray levels the panel shows well, darkest first. Anything between is
// snapped to the panel's 16 levels by Finish.
const (
	Black uint8 = 0
	Dark  uint8 = 68  // 4 of 15
	Mid   uint8 = 136 // 8 of 15
	Light uint8 = 204 // 12 of 15
	Pale  uint8 = 238 // 14 of 15
	White uint8 = 255
)

// Pt is a point in pixels; y grows downwards.
type Pt struct{ X, Y float64 }

// Canvas is a gray picture being drawn on.
type Canvas struct {
	Img     *image.Gray
	rast    vector.Rasterizer
	maskPix []uint8
}

// New returns a w×h Canvas filled with gray bg.
func New(w, h int, bg uint8) *Canvas {
	c := &Canvas{Img: image.NewGray(image.Rect(0, 0, w, h))}
	for i := range c.Img.Pix {
		c.Img.Pix[i] = bg
	}
	// Size the rasterizer's buffers once: it uses fixed-point math up to
	// 512 pixels and floating point beyond.
	c.rast.Reset(512, 512)
	c.rast.Reset(w, h)
	return c
}

// Bounds is the Canvas's rectangle.
func (c *Canvas) Bounds() image.Rectangle { return c.Img.Bounds() }

// Rect fills r with gray g, without anti-aliasing.
func (c *Canvas) Rect(r image.Rectangle, g uint8) {
	r = r.Intersect(c.Img.Bounds())
	for y := r.Min.Y; y < r.Max.Y; y++ {
		row := c.Img.Pix[c.Img.PixOffset(r.Min.X, y):c.Img.PixOffset(r.Max.X, y)]
		for i := range row {
			row[i] = g
		}
	}
}

// Pattern fills r with whatever gray at gives each pixel.
func (c *Canvas) Pattern(r image.Rectangle, at func(x, y int) uint8) {
	r = r.Intersect(c.Img.Bounds())
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			c.Img.Pix[c.Img.PixOffset(x, y)] = at(x, y)
		}
	}
}

// Path is a set of outlines filled together, so overlapping shapes such as
// the segments of a thick line merge without seams.
type Path struct {
	pts  []Pt  // every outline's points, one after the other
	ends []int // where each outline ends in pts
}

// rings calls fn with each outline.
func (p *Path) rings(fn func([]Pt)) {
	start := 0
	for _, end := range p.ends {
		fn(p.pts[start:end:end])
		start = end
	}
}

// Ring adds an outline as given. Holes must wind the other way from the
// rings they cut into; use it for polygons with holes.
func (p *Path) Ring(pts []Pt) {
	if len(pts) >= 3 {
		p.pts = append(p.pts, pts...)
		p.ends = append(p.ends, len(p.pts))
	}
}

// Shape adds an outline that is filled whichever way it winds, merging with
// every other Shape of the Path.
func (p *Path) Shape(pts []Pt) {
	if len(pts) < 3 {
		return
	}
	start := len(p.pts)
	p.pts = append(p.pts, pts...)
	p.end(start)
}

// end closes the outline that began at start, turning it to wind the way
// Shapes do.
func (p *Path) end(start int) {
	ring := p.pts[start:]
	if area(ring) < 0 {
		for i, j := 0, len(ring)-1; i < j; i, j = i+1, j-1 {
			ring[i], ring[j] = ring[j], ring[i]
		}
	}
	p.ends = append(p.ends, len(p.pts))
}

// Circle adds a disc.
func (p *Path) Circle(c Pt, r float64) {
	n := max(8, min(96, int(r*1.5)))
	start := len(p.pts)
	for i := range n {
		sin, cos := math.Sincos(2 * math.Pi * float64(i) / float64(n))
		p.pts = append(p.pts, Pt{c.X + r*cos, c.Y + r*sin})
	}
	p.end(start)
}

// Box adds a rectangle.
func (p *Path) Box(x0, y0, x1, y1 float64) {
	p.Shape([]Pt{{x0, y0}, {x1, y0}, {x1, y1}, {x0, y1}})
}

// Line adds a line w pixels wide through pts, with round ends and joins.
func (p *Path) Line(w float64, pts ...Pt) {
	h := w / 2
	// Joins round off the corners; where the line hardly turns, or is thin,
	// the gap they would fill is too small to see.
	const straight = 0.94 // cosine of the sharpest turn left without a join
	var lx, ly float64    // direction of the last segment
	for i := 1; i < len(pts); i++ {
		a, b := pts[i-1], pts[i]
		dx, dy := b.X-a.X, b.Y-a.Y
		l := math.Hypot(dx, dy)
		if l == 0 {
			continue
		}
		dx, dy = dx/l, dy/l
		nx, ny := -dy*h, dx*h
		start := len(p.pts)
		p.pts = append(p.pts, Pt{a.X + nx, a.Y + ny}, Pt{b.X + nx, b.Y + ny}, Pt{b.X - nx, b.Y - ny}, Pt{a.X - nx, a.Y - ny})
		p.end(start)
		if w >= 2.5 && (lx != 0 || ly != 0) && dx*lx+dy*ly < straight {
			p.Circle(a, h)
		}
		lx, ly = dx, dy
	}
	if w >= 2.5 && len(pts) > 0 {
		p.Circle(pts[0], h)
		p.Circle(pts[len(pts)-1], h)
	}
}

// Dashes adds a dashed line w pixels wide through pts: on pixels drawn,
// off pixels left out, in turn.
func (p *Path) Dashes(w, on, off float64, pts ...Pt) {
	var dash []Pt
	pos, drawing := 0.0, true // pos is how far into the current dash or gap
	for i := 1; i < len(pts); i++ {
		a, b := pts[i-1], pts[i]
		l := math.Hypot(b.X-a.X, b.Y-a.Y)
		at := 0.0
		if drawing && len(dash) == 0 {
			dash = append(dash, a)
		}
		for at < l {
			span := on
			if !drawing {
				span = off
			}
			step := min(span-pos, l-at)
			at += step
			pos += step
			q := Pt{a.X + (b.X-a.X)*at/l, a.Y + (b.Y-a.Y)*at/l}
			if drawing {
				dash = append(dash, q)
			}
			if pos >= span {
				if drawing {
					p.Line(w, dash...)
					dash = dash[:0]
				} else {
					dash = append(dash[:0], q)
				}
				drawing, pos = !drawing, 0
			}
		}
	}
	if drawing && len(dash) > 1 {
		p.Line(w, dash...)
	}
}

// Fill paints the Path in gray g, anti-aliased.
func (c *Canvas) Fill(p *Path, g uint8) {
	b := c.Img.Bounds()
	clip := [4]float64{float64(b.Min.X - 2), float64(b.Min.Y - 2), float64(b.Max.X + 2), float64(b.Max.Y + 2)}
	var rings [][]Pt
	box := image.Rectangle{}
	p.rings(func(r []Pt) {
		r, rb := clipRing(r, clip)
		if len(r) < 3 {
			return
		}
		rings = append(rings, r)
		box = box.Union(rb)
	})
	box = box.Intersect(b)
	if box.Empty() {
		return
	}
	w, h := box.Dx(), box.Dy()
	c.rast.Reset(w, h)
	ox, oy := float64(box.Min.X), float64(box.Min.Y)
	for _, r := range rings {
		c.rast.MoveTo(float32(r[0].X-ox), float32(r[0].Y-oy))
		for _, q := range r[1:] {
			c.rast.LineTo(float32(q.X-ox), float32(q.Y-oy))
		}
		c.rast.ClosePath()
	}
	// The rasterizer writes rows w pixels apart, whatever the Stride.
	if cap(c.maskPix) < w*h {
		c.maskPix = make([]uint8, w*h)
	}
	m := &image.Alpha{Pix: c.maskPix[:w*h], Stride: w, Rect: image.Rect(0, 0, w, h)}
	clear(m.Pix)
	c.rast.DrawOp = draw.Src
	c.rast.Draw(m, m.Rect, image.Opaque, image.Point{})
	c.blend(box, m, g)
}

// blend paints gray g through mask m onto area r of the Canvas.
func (c *Canvas) blend(r image.Rectangle, m *image.Alpha, g uint8) {
	gi := int(g)
	for y := 0; y < r.Dy(); y++ {
		mrow := m.Pix[y*m.Stride : y*m.Stride+r.Dx()]
		off := c.Img.PixOffset(r.Min.X, r.Min.Y+y)
		row := c.Img.Pix[off : off+r.Dx()]
		for x, a := range mrow {
			switch a {
			case 0:
			case 0xFF:
				row[x] = g
			default:
				row[x] = uint8((int(row[x])*(255-int(a)) + gi*int(a) + 127) / 255)
			}
		}
	}
}

// Finish snaps the Canvas to the panel's 16 gray levels and returns it.
func (c *Canvas) Finish() *image.Gray {
	for i, v := range c.Img.Pix {
		c.Img.Pix[i] = uint8((int(v) + 8) / 17 * 17)
	}
	return c.Img
}

// area is twice the signed area of the ring.
func area(pts []Pt) float64 {
	var s float64
	for i, a := range pts {
		b := pts[(i+1)%len(pts)]
		s += a.X*b.Y - b.X*a.Y
	}
	return s
}

func ringBounds(pts []Pt) image.Rectangle {
	x0, y0, x1, y1 := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	for _, q := range pts {
		x0, y0, x1, y1 = min(x0, q.X), min(y0, q.Y), max(x1, q.X), max(y1, q.Y)
	}
	return image.Rect(int(math.Floor(x0)), int(math.Floor(y0)), int(math.Ceil(x1))+1, int(math.Ceil(y1))+1)
}

// clipRing cuts a closed ring to the rectangle clip (x0, y0, x1, y1), by
// Sutherland–Hodgman, keeping its winding, and returns it with its bounds.
func clipRing(pts []Pt, clip [4]float64) ([]Pt, image.Rectangle) {
	b := ringBounds(pts)
	switch {
	case float64(b.Max.X) < clip[0] || float64(b.Max.Y) < clip[1] || float64(b.Min.X) > clip[2] || float64(b.Min.Y) > clip[3]:
		return nil, image.Rectangle{} // wholly outside
	case float64(b.Min.X) >= clip[0] && float64(b.Min.Y) >= clip[1] && float64(b.Max.X-1) <= clip[2] && float64(b.Max.Y-1) <= clip[3]:
		return pts, b // wholly inside
	}
	out := pts
	bufs := [2][]Pt{make([]Pt, 0, len(pts)+8), make([]Pt, 0, len(pts)+8)}
	for edge := range 4 {
		in := out
		out = bufs[edge%2][:0]
		if len(in) == 0 {
			break
		}
		keep := func(q Pt) bool {
			switch edge {
			case 0:
				return q.X >= clip[0]
			case 1:
				return q.Y >= clip[1]
			case 2:
				return q.X <= clip[2]
			default:
				return q.Y <= clip[3]
			}
		}
		cross := func(a, b Pt) Pt {
			var t float64
			switch edge {
			case 0:
				t = (clip[0] - a.X) / (b.X - a.X)
			case 1:
				t = (clip[1] - a.Y) / (b.Y - a.Y)
			case 2:
				t = (clip[2] - a.X) / (b.X - a.X)
			default:
				t = (clip[3] - a.Y) / (b.Y - a.Y)
			}
			return Pt{a.X + (b.X-a.X)*t, a.Y + (b.Y-a.Y)*t}
		}
		prev := in[len(in)-1]
		for _, q := range in {
			switch {
			case keep(q) && keep(prev):
				out = append(out, q)
			case keep(q):
				out = append(out, cross(prev, q), q)
			case keep(prev):
				out = append(out, cross(prev, q))
			}
			prev = q
		}
	}
	if len(out) < 3 {
		return nil, image.Rectangle{}
	}
	return out, ringBounds(out)
}
