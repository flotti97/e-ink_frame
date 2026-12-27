// Command inkart draws the upload page's artwork, as if by hand with a pen:
// the machine, the frames, lines and switches, and the paper they are on.
//
//	go run ./cmd/inkart web/static/ink
//
// The same strokes come out every time.
package main

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"log"
	"math"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
)

const (
	ink   = "#17161d"
	paper = "#dddbd2" // the white of an e-paper panel; page.css has it too
)

func main() {
	if len(os.Args) != 2 {
		log.Fatal("usage: inkart <dir>")
	}
	dir := os.Args[1]
	files := map[string][]byte{
		"machine.svg":    machine(),
		"frame.svg":      frame(5, 1),
		"frame-bold.svg": frame(11, 2),
		"blob.svg":       blob(),
		"line.svg":       line(),
		"circled.svg":    circled(),
		"lever-off.svg":  lever(false),
		"lever-on.svg":   lever(true),
		"chevron.svg":    chevron(),
		"paper.png":      paperPNG(),
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		log.Fatal(err)
	}
	for name, data := range files {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
			log.Fatal(err)
		}
	}
}

type pt struct{ x, y float64 }

// pen draws strokes into an SVG.
type pen struct {
	strings.Builder
	rnd    *rand.Rand
	w, h   float64
	wobble float64 // how far the hand strays, in pixels
}

func newPen(w, h float64, seed uint64) *pen {
	return &pen{rnd: rand.New(rand.NewPCG(seed, 7)), w: w, h: h, wobble: 1.6}
}

func (p *pen) svg() []byte {
	return fmt.Appendf(nil, "<svg xmlns=\"http://www.w3.org/2000/svg\" width=\"%g\" height=\"%g\" viewBox=\"0 0 %g %g\">\n%s</svg>\n", p.w, p.h, p.w, p.h, p.String())
}

// noise returns a smooth random function in -1..1 that changes over about
// scale.
func (p *pen) noise(scale float64) func(float64) float64 {
	var v [64]float64
	for i := range v {
		v[i] = p.rnd.Float64()*2 - 1
	}
	return func(t float64) float64 {
		t = math.Abs(t / scale)
		i := int(t)
		f := t - float64(i)
		f = f * f * (3 - 2*f)
		return v[i%64]*(1-f) + v[(i+1)%64]*f
	}
}

// resample puts points along the path at an even distance.
func resample(path []pt, step float64) []pt {
	out := []pt{path[0]}
	left := step
	for i := 1; i < len(path); i++ {
		a, b := path[i-1], path[i]
		d := math.Hypot(b.x-a.x, b.y-a.y)
		for at := left; at <= d; at += step {
			out = append(out, pt{a.x + (b.x-a.x)*at/d, a.y + (b.y-a.y)*at/d})
			left = at + step
		}
		left -= d
		if left <= 0 {
			left = step
		}
	}
	return append(out, path[len(path)-1])
}

func polygon(pts []pt, fill string) string {
	var b strings.Builder
	b.WriteString(`<path fill="` + fill + `" d="M`)
	for i, q := range pts {
		if i > 0 {
			b.WriteByte(' ')
		}
		fmt.Fprintf(&b, "%.1f,%.1f", q.x, q.y)
	}
	b.WriteString("Z\"/>\n")
	return b.String()
}

// stroke draws a line of about this width along the path: it strays a
// little, swells and thins, and tapers off at both ends.
func (p *pen) stroke(width float64, path ...pt) {
	pts := resample(path, 4)
	dx, dy, dw := p.noise(45), p.noise(45), p.noise(30)
	n := len(pts)
	left, right := make([]pt, n), make([]pt, n)
	for i := range pts {
		a, b := pts[max(i-1, 0)], pts[min(i+1, n-1)]
		l := math.Hypot(b.x-a.x, b.y-a.y)
		if l == 0 {
			l = 1
		}
		nx, ny := -(b.y-a.y)/l, (b.x-a.x)/l
		t := float64(i) * 4
		hw := width / 2 * (1 + .35*dw(t))
		hw *= min(1, .45+min(t, float64(n-1-i)*4)/(width*3))
		x, y := pts[i].x+p.wobble*dx(t), pts[i].y+p.wobble*dy(t)
		left[i] = pt{x + nx*hw, y + ny*hw}
		right[n-1-i] = pt{x - nx*hw, y - ny*hw}
	}
	p.WriteString(polygon(append(left, right...), ink))
}

func (p *pen) fill(color string, path []pt) { p.WriteString(polygon(path, color)) }

// shape fills a closed path with paper or ink and draws its outline, which
// runs a little past where it began.
func (p *pen) shape(width float64, fill string, path []pt) {
	if fill != "" {
		p.fill(fill, path)
	}
	p.stroke(width, append(path, path[:min(3, len(path))]...)...)
}

func ellipse(cx, cy, rx, ry, from, to float64) []pt {
	n := max(12, int(math.Max(rx, ry)*math.Abs(to-from)/4))
	out := make([]pt, n+1)
	for i := range out {
		a := from + (to-from)*float64(i)/float64(n)
		out[i] = pt{cx + rx*math.Cos(a), cy + ry*math.Sin(a)}
	}
	return out
}

func circle(cx, cy, r float64) []pt { return ellipse(cx, cy, r, r, -1.9, -1.9+2*math.Pi) }

// super is a rounded box with bulging sides, like a picture tube.
func super(cx, cy, rx, ry, power float64) []pt {
	out := make([]pt, 121)
	for i := range out {
		a := -2.2 + 2*math.Pi*float64(i)/120
		c, s := math.Cos(a), math.Sin(a)
		out[i] = pt{
			cx + rx*math.Copysign(math.Pow(math.Abs(c), 2/power), c),
			cy + ry*math.Copysign(math.Pow(math.Abs(s), 2/power), s),
		}
	}
	return out
}

func box(x, y, w, h, r float64) []pt {
	var out []pt
	for i, c := range []pt{{x + r, y + r}, {x + w - r, y + r}, {x + w - r, y + h - r}, {x + r, y + h - r}} {
		a := math.Pi + float64(i)*math.Pi/2
		out = append(out, ellipse(c.x, c.y, r, r, a, a+math.Pi/2)...)
	}
	return append(out, out[0])
}

// curve is a smooth line (Catmull-Rom) through the points.
func curve(q ...pt) []pt {
	var out []pt
	at := func(i int) pt { return q[max(0, min(i, len(q)-1))] }
	for i := 0; i < len(q)-1; i++ {
		a, b, c, d := at(i-1), at(i), at(i+1), at(i+2)
		for k := range 16 {
			t := float64(k) / 16
			f := func(a, b, c, d float64) float64 {
				return .5 * (2*b + (c-a)*t + (2*a-5*b+4*c-d)*t*t + (3*b-a-3*c+d)*t*t*t)
			}
			out = append(out, pt{f(a.x, b.x, c.x, d.x), f(a.y, b.y, c.y, d.y)})
		}
	}
	return append(out, q[len(q)-1])
}

// drop is a circle of radius r with straight sides up to its tip.
func drop(cx, cy, r float64) []pt {
	const tip = 2.1
	a := math.Asin(1 / tip) // where the sides touch the circle
	out := append([]pt{{cx, cy - tip*r}}, ellipse(cx, cy, r, r, -a, math.Pi+a)...)
	return append(out, out[0])
}

// star is an atomic-age starburst with long and short rays.
func (p *pen) star(cx, cy, r float64) {
	for i := range 8 {
		a, l := float64(i)*math.Pi/4, r
		if i%2 == 1 {
			l = r * .5
		}
		p.stroke(3.5, pt{cx + r*.14*math.Cos(a), cy + r*.14*math.Sin(a)}, pt{cx + l*math.Cos(a), cy + l*math.Sin(a)})
	}
}

func (p *pen) gauge(cx, cy, r, needle float64) {
	p.shape(5, paper, circle(cx, cy, r))
	for i := range 7 {
		a := math.Pi*.85 + float64(i)*math.Pi*1.3/6
		p.stroke(3, pt{cx + r*.68*math.Cos(a), cy + r*.68*math.Sin(a)}, pt{cx + r*.86*math.Cos(a), cy + r*.86*math.Sin(a)})
	}
	p.stroke(4.5, pt{cx, cy}, pt{cx + r*.66*math.Cos(needle), cy + r*.66*math.Sin(needle)})
	p.fill(ink, circle(cx, cy, r*.13))
}

// machine draws the Ink Machine. The page lays the Slide on the panel over
// its screen, so page.css knows where that is: 498×376 at 281,132 of 1000×640.
func machine() []byte {
	p := newPen(1000, 640, 11)

	// The aerial: a ringed planet on a mast, with whiskers.
	p.stroke(6, pt{530, 92}, pt{530, 56})
	p.stroke(4, pt{500, 92}, pt{432, 26})
	p.stroke(4, pt{560, 92}, pt{628, 26})
	p.fill(ink, circle(430, 24, 8))
	p.fill(ink, circle(630, 24, 8))
	p.shape(5, paper, circle(530, 36, 21))
	p.stroke(4, ellipse(530, 36, 42, 10, -.45, math.Pi+.45)...)

	// Splayed legs, behind the cabinet.
	for _, l := range [][2]float64{{330, 288}, {730, 772}} {
		p.shape(5, ink, []pt{{l[0] - 14, 580}, {l[0] + 14, 580}, {l[1] + 5, 628}, {l[1] - 5, 628}, {l[0] - 14, 580}})
	}

	// The ink tank, its pipe into the cabinet, and a drop on its way in.
	p.stroke(5, curve(pt{128, 452}, pt{130, 505}, pt{165, 532}, pt{248, 530})...)
	p.stroke(5, curve(pt{102, 452}, pt{104, 520}, pt{150, 558}, pt{248, 556})...)
	p.shape(5, paper, box(84, 432, 62, 24, 6))
	p.fill(paper, circle(115, 340, 96))
	level := ellipse(115, 340, 90, 90, .12, math.Pi-.12)
	surface := curve(level[len(level)-1], pt{70, 342}, pt{112, 356}, pt{160, 343}, level[0])
	p.fill(ink, append(level, surface...))
	p.shape(6, "", circle(115, 340, 96))
	p.stroke(4, ellipse(115, 340, 76, 76, math.Pi*1.1, math.Pi*1.35)...)
	for _, b := range []struct{ x, y, r float64 }{{84, 384, 9}, {136, 398, 6}, {112, 372, 4.5}, {150, 376, 4}} {
		p.fill(paper, circle(b.x, b.y, b.r))
	}
	p.shape(5, paper, []pt{{92, 246}, {138, 246}, {134, 222}, {168, 182}, {62, 182}, {96, 222}, {92, 246}})
	p.fill(ink, drop(115, 146, 15))
	p.fill(ink, drop(115, 90, 9))

	// The cabinet and the picture tube.
	p.shape(8, paper, super(530, 336, 294, 250, 7))
	p.stroke(3, super(530, 336, 279, 236, 7)...)
	p.fill(ink, super(530, 320, 262, 200, 9))
	p.fill(paper, super(530, 320, 249, 188, 10))
	// What it shows with nothing on: a drop and its ripples.
	p.stroke(3, ellipse(530, 395, 150, 34, .2, 2*math.Pi)...)
	p.stroke(3, ellipse(530, 395, 92, 20, 2.2, 2*math.Pi+2)...)
	p.fill(ink, drop(530, 330, 44))
	p.WriteString(polygon(curve(pt{505, 326}, pt{508, 344}, pt{522, 357}, pt{514, 342}, pt{505, 326}), paper))

	// Speaker slots and knobs under it.
	for i := range 9 {
		x := 300 + float64(i)*17
		p.stroke(5, pt{x, 538}, pt{x, 564})
	}
	for i, a := range []float64{-2.2, -.7, -1.4} {
		x := 610 + float64(i)*56
		p.shape(5, paper, circle(x, 550, 17))
		p.stroke(5, pt{x, 550}, pt{x + 12*math.Cos(a), 550 + 12*math.Sin(a)})
	}
	p.fill(ink, circle(500, 551, 8))
	p.fill(ink, circle(530, 551, 8))
	p.shape(3.5, "", circle(560, 551, 8))

	// On the right: a gauge on a pipe, a coil and a crank.
	p.stroke(5, curve(pt{824, 262}, pt{858, 262}, pt{876, 244}, pt{878, 214})...)
	p.stroke(5, curve(pt{824, 286}, pt{872, 286}, pt{900, 258}, pt{902, 214})...)
	p.gauge(890, 156, 60, -.75)
	var coil []pt
	for i := range 150 {
		t := float64(i) / 149
		a := t * 2 * math.Pi * 5
		coil = append(coil, pt{832 + 80*t + 11*math.Cos(a), 372 - 22*math.Sin(a)})
	}
	p.stroke(4.5, coil...)
	p.shape(5, ink, circle(934, 372, 14))
	p.shape(6, paper, box(822, 452, 34, 36, 6))
	p.stroke(9, pt{856, 470}, pt{908, 470}, pt{926, 520})
	p.shape(5, paper, box(918, 510, 50, 26, 11))

	p.star(730, 42, 32)
	p.star(944, 58, 18)
	p.star(200, 200, 18)
	p.star(40, 560, 26)
	p.star(952, 596, 20)
	p.star(226, 60, 15)
	p.fill(ink, circle(300, 52, 4))
	p.fill(ink, circle(804, 78, 4))
	p.fill(ink, circle(30, 210, 4))
	p.fill(ink, circle(870, 590, 4))
	return p.svg()
}

// frame is a pen-drawn box for a CSS border-image, sliced 40 from each side.
// Its lines cross at the corners, as a draughtsman's do.
func frame(width float64, seed uint64) []byte {
	p := newPen(300, 300, seed)
	p.wobble = 2.6
	const a, b = 12, 288
	p.stroke(width, pt{3, a}, pt{297, a + 1})
	p.stroke(width, pt{b, 4}, pt{b - 1, 297})
	p.stroke(width, pt{298, b}, pt{4, b - 1})
	p.stroke(width, pt{a, 296}, pt{a + 1, 3})
	return p.svg()
}

// blob is a patch of ink for a CSS border-image, sliced 40 from each side.
func blob() []byte {
	p := newPen(300, 120, 5)
	pts := resample(box(5, 5, 290, 110, 26), 4)
	dx, dy := p.noise(40), p.noise(40)
	for i := range pts {
		pts[i].x += 3 * dx(float64(i)*4)
		pts[i].y += 3 * dy(float64(i)*4)
	}
	p.fill(ink, pts)
	return p.svg()
}

func line() []byte {
	p := newPen(600, 8, 9)
	p.stroke(2.6, pt{1, 4}, pt{599, 4})
	return stretch(p)
}

// circled is the loop drawn around a word.
func circled() []byte {
	p := newPen(200, 80, 4)
	var loop []pt
	for i := range 101 {
		t := float64(i) / 100
		a := -2.4 + t*2*math.Pi*1.08
		loop = append(loop, pt{100 + (92-7*t)*math.Cos(a), 40 + (32-5*t)*math.Sin(a)})
	}
	p.stroke(4, loop...)
	return stretch(p)
}

// stretch lets an SVG used as a CSS background fill its box.
func stretch(p *pen) []byte {
	return bytes.Replace(p.svg(), []byte("<svg "), []byte(`<svg preserveAspectRatio="none" `), 1)
}

// lever is a toggle switch on its plate, thrown left for off, right for on.
func lever(on bool) []byte {
	p := newPen(120, 72, 3)
	p.wobble = 1
	fill, x := paper, 28.0
	if on {
		fill, x = ink, 92
	}
	p.shape(4.5, fill, box(14, 40, 92, 26, 13))
	p.stroke(8, pt{60, 50}, pt{x, 18})
	if on {
		p.WriteString(polygon(circle(60, 53, 5), paper))
	} else {
		p.fill(ink, circle(60, 53, 5))
	}
	p.shape(4.5, fill, circle(x, 17, 13))
	return p.svg()
}

func chevron() []byte {
	p := newPen(40, 28, 6)
	p.wobble = 1
	p.stroke(5, pt{5, 6}, pt{20, 21}, pt{35, 5})
	return p.svg()
}

// paperPNG is a tile of paper: fine grain, soft clouds and a few fibres.
func paperPNG() []byte {
	const n = 320
	rnd := rand.New(rand.NewPCG(1, 2))
	var v [n * n]float64
	// Noise blurred over the tile's edges, so tiles join without a seam.
	for _, l := range []struct {
		r    int
		gain float64
	}{{1, 2.2}, {3, 2}, {24, 1.6}} {
		var a [n * n]float64
		for i := range a {
			a[i] = rnd.NormFloat64()
		}
		for range 2 {
			a = blur(a, n, l.r)
		}
		var sum float64
		for _, x := range a {
			sum += x * x
		}
		sd := math.Sqrt(sum / (n * n))
		for i := range v {
			v[i] += a[i] / sd * l.gain
		}
	}
	for i := range 46 {
		x, y, a := rnd.Float64()*n, rnd.Float64()*n, rnd.Float64()*2*math.Pi
		bend, depth := rnd.NormFloat64()*.03, -9.0
		if i%2 == 0 {
			depth = 7
		}
		for range 14 + rnd.IntN(28) {
			v[(int(y)+4*n)%n*n+(int(x)+4*n)%n] += depth
			x, y, a = x+math.Cos(a), y+math.Sin(a), a+bend
		}
	}
	pal := make(color.Palette, 32)
	for i := range pal {
		d := (i - 16) * 2
		pal[i] = color.RGBA{uint8(min(255, 0xdd+d)), uint8(min(255, 0xdb+d)), uint8(min(255, 0xd2+d)), 255}
	}
	img := image.NewPaletted(image.Rect(0, 0, n, n), pal)
	for i, x := range v {
		img.Pix[i] = uint8(max(0, min(31, 16+math.Round(x/2))))
	}
	var b bytes.Buffer
	if err := (&png.Encoder{CompressionLevel: png.BestCompression}).Encode(&b, img); err != nil {
		log.Fatal(err)
	}
	return b.Bytes()
}

func blur(a [320 * 320]float64, n, r int) (out [320 * 320]float64) {
	var mid [320 * 320]float64
	for y := range n {
		for x := range n {
			for d := -r; d <= r; d++ {
				mid[y*n+x] += a[y*n+(x+d+n)%n]
			}
		}
	}
	for y := range n {
		for x := range n {
			for d := -r; d <= r; d++ {
				out[y*n+x] += mid[(y+d+n)%n*n+x]
			}
		}
	}
	return out
}
