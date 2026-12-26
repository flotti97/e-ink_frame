package forecast

import (
	"math"

	"github.com/flotti97/e-ink_frame/canvas"
)

// icon is a picture of the weather.
type icon int

const (
	iconClear icon = iota
	iconMostlyClear
	iconPartly
	iconOvercast
	iconFog
	iconDrizzle
	iconRain
	iconHeavyRain
	iconSleet
	iconSnow
	iconHeavySnow
	iconShowers
	iconSnowShowers
	iconThunder
)

// Describe names WMO weather code and gives its icon.
func describe(code int) (string, icon) {
	switch code {
	case 0:
		return "Clear sky", iconClear
	case 1:
		return "Mostly clear", iconMostlyClear
	case 2:
		return "Partly cloudy", iconPartly
	case 3:
		return "Overcast", iconOvercast
	case 45:
		return "Fog", iconFog
	case 48:
		return "Freezing fog", iconFog
	case 51:
		return "Light drizzle", iconDrizzle
	case 53:
		return "Drizzle", iconDrizzle
	case 55:
		return "Heavy drizzle", iconDrizzle
	case 56, 57:
		return "Freezing drizzle", iconSleet
	case 61:
		return "Light rain", iconRain
	case 63:
		return "Rain", iconRain
	case 65:
		return "Heavy rain", iconHeavyRain
	case 66, 67:
		return "Freezing rain", iconSleet
	case 71:
		return "Light snow", iconSnow
	case 73:
		return "Snow", iconSnow
	case 75:
		return "Heavy snow", iconHeavySnow
	case 77:
		return "Snow grains", iconSnow
	case 80:
		return "Light showers", iconShowers
	case 81:
		return "Showers", iconShowers
	case 82:
		return "Heavy showers", iconShowers
	case 85:
		return "Snow showers", iconSnowShowers
	case 86:
		return "Heavy snow showers", iconSnowShowers
	case 95:
		return "Thunderstorm", iconThunder
	case 96, 99:
		return "Thunderstorm, hail", iconThunder
	}
	return "Unknown", iconOvercast
}

// pen draws an icon in a box size pixels wide centred on cx, cy, in units
// of a hundredth of the box.
type pen struct {
	c      *canvas.Canvas
	cx, cy float64
	u      float64 // pixels per unit
	w      float64 // stroke width, pixels
}

func (p pen) pt(x, y float64) canvas.Pt { return canvas.Pt{X: p.cx + x*p.u, Y: p.cy + y*p.u} }

func (p pen) line(g uint8, pts ...[2]float64) {
	var path canvas.Path
	ps := make([]canvas.Pt, len(pts))
	for i, q := range pts {
		ps[i] = p.pt(q[0], q[1])
	}
	path.Line(p.w, ps...)
	p.c.Fill(&path, g)
}

func (p pen) disc(g uint8, x, y, r float64) {
	var path canvas.Path
	path.Circle(p.pt(x, y), r*p.u)
	p.c.Fill(&path, g)
}

// sun is a black disc with rays, of radius r units.
func (p pen) sun(x, y, r float64) {
	p.disc(canvas.Black, x, y, r*0.55)
	var rays canvas.Path
	for i := range 8 {
		a := float64(i) * math.Pi / 4
		rays.Line(p.w, p.pt(x+math.Cos(a)*r*0.78, y+math.Sin(a)*r*0.78), p.pt(x+math.Cos(a)*r, y+math.Sin(a)*r))
	}
	p.c.Fill(&rays, canvas.Black)
}

// moon is a black crescent of radius r units.
func (p pen) moon(x, y, r float64, bg uint8) {
	p.disc(canvas.Black, x, y, r*0.62)
	p.disc(bg, x+r*0.32, y-r*0.22, r*0.5)
}

// cloud is a white cloud with a black edge, s times the full size, its
// middle at x, y.
func (p pen) cloud(x, y, s float64) {
	shape := func(grow float64, g uint8) {
		var path canvas.Path
		for _, c := range [][3]float64{{-19, 4, 15}, {2, -8, 21}, {23, 5, 14}} {
			path.Circle(p.pt(x+c[0]*s, y+c[1]*s), max(0, c[2]*s*p.u+grow))
		}
		path.Box(p.cx+(x-19*s)*p.u, p.cy+(y+4*s)*p.u-grow, p.cx+(x+23*s)*p.u, p.cy+(y+19*s)*p.u+grow)
		p.c.Fill(&path, g)
	}
	shape(p.w/2, canvas.Black)
	shape(-p.w/2, canvas.White)
}

// drops draws n slanted rain streaks under a cloud.
func (p pen) drops(n int, long float64) {
	for i := range n {
		x := -18 + 36*float64(i)/float64(max(1, n-1))
		p.line(canvas.Black, [2]float64{x + 4, 27}, [2]float64{x - 3, 27 + long})
	}
}

// flake is a six-armed snowflake of radius r units.
func (p pen) flake(x, y, r float64) {
	var path canvas.Path
	for i := range 3 {
		a := float64(i)*math.Pi/3 + math.Pi/2
		path.Line(p.w*0.8, p.pt(x+math.Cos(a)*r, y+math.Sin(a)*r), p.pt(x-math.Cos(a)*r, y-math.Sin(a)*r))
	}
	p.c.Fill(&path, canvas.Black)
}

// drawIcon draws ic in a box size pixels wide centred on cx, cy; at night
// the sun is a moon. bg is the gray behind it.
func drawIcon(c *canvas.Canvas, ic icon, night bool, cx, cy, size float64, bg uint8) {
	p := pen{c: c, cx: cx, cy: cy, u: size / 100, w: max(3, size/100*5)}
	sky := func(x, y, r float64) {
		if night {
			p.moon(x, y, r, bg)
		} else {
			p.sun(x, y, r)
		}
	}
	switch ic {
	case iconClear:
		sky(0, 0, 40)
	case iconMostlyClear:
		sky(-6, -6, 36)
		p.cloud(16, 16, 0.75)
	case iconPartly:
		sky(-14, -14, 30)
		p.cloud(6, 8, 0.95)
	case iconOvercast:
		p.cloud(-12, -10, 0.7)
		p.cloud(4, 2, 1.05)
	case iconFog:
		for i, l := range [][2]float64{{-36, 30}, {-30, 36}, {-38, 26}, {-24, 34}} {
			y := -24 + float64(i)*16
			p.line(canvas.Black, [2]float64{l[0], y}, [2]float64{l[1], y})
		}
	case iconDrizzle:
		p.cloud(0, -12, 1)
		for i, x := range []float64{-16, 0, 16, -8, 8} {
			y := 30.0
			if i >= 3 {
				y = 42
			}
			p.disc(canvas.Black, x, y, p.w/p.u*0.7)
		}
	case iconRain:
		p.cloud(0, -12, 1)
		p.drops(3, 16)
	case iconHeavyRain:
		p.cloud(0, -12, 1)
		p.drops(4, 22)
	case iconSleet:
		p.cloud(0, -12, 1)
		p.line(canvas.Black, [2]float64{-12, 27}, [2]float64{-18, 42})
		p.flake(6, 35, 8)
		p.line(canvas.Black, [2]float64{22, 27}, [2]float64{16, 42})
	case iconSnow:
		p.cloud(0, -12, 1)
		p.flake(-16, 34, 7)
		p.flake(16, 34, 7)
	case iconHeavySnow:
		p.cloud(0, -12, 1)
		p.flake(-20, 32, 7)
		p.flake(0, 40, 7)
		p.flake(20, 32, 7)
	case iconShowers:
		sky(-18, -20, 24)
		p.cloud(6, -6, 0.9)
		p.drops(3, 16)
	case iconSnowShowers:
		sky(-18, -20, 24)
		p.cloud(6, -6, 0.9)
		p.flake(-12, 35, 7)
		p.flake(16, 35, 7)
	case iconThunder:
		p.cloud(0, -14, 1)
		var bolt canvas.Path
		var pts []canvas.Pt
		for _, q := range [][2]float64{{4, 16}, {-10, 34}, {-1, 34}, {-7, 50}, {11, 28}, {2, 28}, {9, 16}} {
			pts = append(pts, p.pt(q[0], q[1]))
		}
		bolt.Shape(pts)
		p.c.Fill(&bolt, canvas.Black)
	}
}
