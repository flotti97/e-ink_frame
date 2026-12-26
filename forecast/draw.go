package forecast

import (
	"fmt"
	"image"
	"math"
	"strings"
	"time"

	"github.com/flotti97/e-ink_frame/canvas"
)

// ChartHours is how far ahead the chart looks.
const ChartHours = 48

const mx = 80 // side margins

// temp writes a temperature with a real minus sign.
func temp(t float64) string {
	v := int(math.Round(t))
	if v < 0 {
		return fmt.Sprintf("−%d°", -v)
	}
	return fmt.Sprintf("%d°", v)
}

// compass names the direction wind blows from.
func compass(deg float64) string {
	names := []string{"N", "NE", "E", "SE", "S", "SW", "W", "NW"}
	return names[int(math.Round(math.Mod(deg+360, 360)/45))%8]
}

// Draw draws the Forecast f on a w×h page, as of now.
func Draw(f *Forecast, w, h int, now time.Time) *image.Gray {
	c := canvas.New(w, h, canvas.White)
	drawHeader(c, f, now)
	drawNow(c, f, image.Rect(mx, 270, w-mx, 690))
	drawChart(c, f, image.Rect(mx+70, 770, w-mx-70, 1030))
	drawDays(c, f, image.Rect(mx, 1090, w-mx, h-24))
	return c.Finish()
}

func drawHeader(c *canvas.Canvas, f *Forecast, now time.Time) {
	w := c.Bounds().Dx()
	name := canvas.Text{Font: canvas.Serif, Size: 104, Gray: canvas.Black}
	sub := canvas.Text{Font: canvas.Regular, Size: 34, Gray: canvas.Dark}
	c.Draw(name, mx, 150, f.Place.Name)
	var where []string
	if f.Place.Region != "" {
		where = append(where, f.Place.Region)
	}
	where = append(where, fmt.Sprintf("%.0f m", f.Elevation))
	c.Draw(sub, mx, 210, strings.Join(where, " · "))

	date := canvas.Text{Font: canvas.Medium, Size: 46, Gray: canvas.Black, Align: canvas.Right}
	small := canvas.Text{Font: canvas.Regular, Size: 30, Gray: canvas.Dark, Align: canvas.Right}
	local := now.In(f.Now.Time.Location())
	c.Draw(date, w-mx, 128, local.Format("Monday, 2 January"))
	c.Draw(small, w-mx, 182, "Updated "+local.Format("15:04")+" · Open-Meteo")
	c.Rect(image.Rect(mx, 244, w-mx, 247), canvas.Light)
}

func drawNow(c *canvas.Canvas, f *Forecast, r image.Rectangle) {
	desc, ic := describe(f.Now.Code)
	size := 330.0
	drawIcon(c, ic, !f.Now.Day, float64(r.Min.X)+size/2, float64(r.Min.Y)+size/2+30, size, canvas.White)

	big := canvas.Text{Font: canvas.Bold, Size: 290, Gray: canvas.Black}
	tx := r.Min.X + int(size) + 50
	t := c.Draw(big, tx, r.Min.Y+300, temp(f.Now.Temp))

	x := max(t.Max.X+90, r.Min.X+1060)
	head := canvas.Text{Font: canvas.Medium, Size: 62, Gray: canvas.Black}
	line := canvas.Text{Font: canvas.Regular, Size: 40, Gray: canvas.Black}
	c.Draw(head, x, r.Min.Y+90, desc)
	lines := []string{"Feels like " + temp(f.Now.Feels)}
	wind := fmt.Sprintf("Wind %.0f km/h %s", f.Now.Wind, compass(f.Now.WindFrom))
	if f.Now.Gusts >= f.Now.Wind+15 {
		wind += fmt.Sprintf(", gusts %.0f", f.Now.Gusts)
	}
	lines = append(lines, wind)
	if f.Now.SnowDepth >= 1 {
		lines = append(lines, fmt.Sprintf("Snow depth %.0f cm", f.Now.SnowDepth))
	}
	if fl := f.Now.Freezing; !math.IsNaN(fl) && fl < 4000 {
		lines = append(lines, fmt.Sprintf("Freezing level %s m", thousands(fl)))
	}
	if d := f.Days[0]; !d.Sunrise.IsZero() {
		lines = append(lines, fmt.Sprintf("Sunrise %s · sunset %s", d.Sunrise.Format("15:04"), d.Sunset.Format("15:04")))
	}
	for i, l := range lines {
		c.Draw(line, x, r.Min.Y+165+i*58, l)
	}
}

// thousands rounds metres to the nearest 50 and groups thousands.
func thousands(m float64) string {
	v := int(math.Round(m/50) * 50)
	if v < 1000 {
		return fmt.Sprint(v)
	}
	return fmt.Sprintf("%d %03d", v/1000, v%1000)
}

// isSnow reports whether an hour's precipitation falls mostly as snow:
// Open-Meteo counts 0.7 cm of snow for every millimetre of water.
func isSnow(h Hour) bool { return h.Snowfall > 0 && h.Snowfall/0.7 >= h.Precip*0.5 }

// hatch is the pattern snow is drawn in: dark diagonal stripes on white.
func hatch(x, y int) uint8 {
	if (x+y)%10 < 4 {
		return canvas.Dark
	}
	return canvas.White
}

func drawChart(c *canvas.Canvas, f *Forecast, r image.Rectangle) {
	hours := f.Hours[:min(len(f.Hours), ChartHours)]
	n := len(hours)
	step := float64(r.Dx()) / float64(n)
	xAt := func(i float64) float64 { return float64(r.Min.X) + i*step }
	small := canvas.Text{Font: canvas.Regular, Size: 28, Gray: canvas.Dark, Align: canvas.Center}
	dayName := canvas.Text{Font: canvas.Medium, Size: 32, Gray: canvas.Black}

	// Nights shaded.
	for i, h := range hours {
		if !h.Day {
			c.Rect(image.Rect(int(xAt(float64(i))), r.Min.Y, int(math.Ceil(xAt(float64(i+1)))), r.Max.Y), canvas.Pale)
		}
	}

	// Temperature scale with round steps, a few lines tall.
	lo, hi := math.Inf(1), math.Inf(-1)
	for _, h := range hours {
		lo, hi = min(lo, h.Temp), max(hi, h.Temp)
	}
	span := max(hi-lo, 6)
	gridStep := 2.0
	for _, s := range []float64{2, 5, 10} {
		if span/s <= 5 {
			gridStep = s
			break
		}
	}
	lo = math.Floor((lo-span*0.15)/gridStep) * gridStep
	hi = math.Ceil((hi+span*0.35)/gridStep) * gridStep // room for the labels
	yAt := func(t float64) float64 { return float64(r.Max.Y) - (t-lo)/(hi-lo)*float64(r.Dy()) }
	axis := canvas.Text{Font: canvas.Regular, Size: 28, Gray: canvas.Dark, Align: canvas.Right}
	for t := lo; t <= hi; t += gridStep {
		y := yAt(t)
		var grid canvas.Path
		if t == 0 {
			grid.Dashes(3, 14, 8, canvas.Pt{X: float64(r.Min.X), Y: y}, canvas.Pt{X: float64(r.Max.X), Y: y})
			c.Fill(&grid, canvas.Dark)
		} else {
			grid.Dashes(1.5, 4, 8, canvas.Pt{X: float64(r.Min.X), Y: y}, canvas.Pt{X: float64(r.Max.X), Y: y})
			c.Fill(&grid, canvas.Light)
		}
		c.Draw(axis, r.Min.X-14, int(y)+10, temp(t))
	}

	// Precipitation, along the bottom, on its own scale.
	pmax := 2.0
	for _, h := range hours {
		pmax = max(pmax, h.Precip)
	}
	barTop := float64(r.Dy()) * 0.55
	for i, h := range hours {
		if h.Precip < 0.05 {
			continue
		}
		bh := h.Precip / pmax * barTop
		bar := image.Rect(int(xAt(float64(i))+2), int(float64(r.Max.Y)-bh), int(xAt(float64(i+1))-2), r.Max.Y)
		if isSnow(h) {
			c.Pattern(bar, hatch)
			c.Rect(image.Rect(bar.Min.X, bar.Min.Y, bar.Max.X, bar.Min.Y+3), canvas.Dark)
		} else {
			c.Rect(bar, canvas.Mid)
		}
	}
	mm := canvas.Text{Font: canvas.Regular, Size: 26, Gray: canvas.Dark}
	c.Draw(mm, r.Max.X+12, int(float64(r.Max.Y)-barTop)+10, fmt.Sprintf("%.0f mm", pmax))
	c.Draw(mm, r.Max.X+12, r.Max.Y, "0")

	// Days and hours.
	for i, h := range hours {
		x := xAt(float64(i))
		switch hr := h.Time.Hour(); {
		case hr == 0:
			c.Rect(image.Rect(int(x)-1, r.Min.Y-50, int(x)+2, r.Max.Y), canvas.Mid)
			c.Draw(dayName, int(x)+12, r.Min.Y-16, h.Time.Format("Monday"))
		case hr%6 == 0:
			c.Rect(image.Rect(int(x)-1, r.Max.Y, int(x)+1, r.Max.Y+10), canvas.Dark)
			c.Draw(small, int(x), r.Max.Y+44, fmt.Sprintf("%02d", hr))
		}
	}
	if hours[0].Time.Hour() != 0 {
		c.Draw(dayName, r.Min.X, r.Min.Y-16, "Now")
	}
	c.Rect(image.Rect(r.Min.X, r.Max.Y, r.Max.X, r.Max.Y+3), canvas.Black)

	// The temperature, labelled where it is highest and lowest.
	pts := make([]canvas.Pt, n)
	hiAt, loAt := 0, 0
	for i, h := range hours {
		pts[i] = canvas.Pt{X: xAt(float64(i) + 0.5), Y: yAt(h.Temp)}
		if h.Temp > hours[hiAt].Temp {
			hiAt = i
		}
		if h.Temp < hours[loAt].Temp {
			loAt = i
		}
	}
	var halo, curve canvas.Path
	halo.Line(14, pts...)
	curve.Line(6, pts...)
	c.Fill(&halo, canvas.White)
	c.Fill(&curve, canvas.Black)
	label := canvas.Text{Font: canvas.Bold, Size: 34, Gray: canvas.Black, Align: canvas.Center, Halo: 4, Back: canvas.White}
	c.Draw(label, int(pts[hiAt].X), int(pts[hiAt].Y)-22, temp(hours[hiAt].Temp))
	if loAt != hiAt {
		y := int(pts[loAt].Y) + 50
		if y > r.Max.Y-8 { // no room above the axis: above the curve instead
			y = int(pts[loAt].Y) - 22
		}
		c.Draw(label, int(pts[loAt].X), y, temp(hours[loAt].Temp))
	}
}

func drawDays(c *canvas.Canvas, f *Forecast, r image.Rectangle) {
	days := f.Days[:min(len(f.Days), 7)]
	colW := float64(r.Dx()) / float64(len(days))
	name := canvas.Text{Font: canvas.Medium, Size: 36, Gray: canvas.Black, Align: canvas.Center}
	hiT := canvas.Text{Font: canvas.Bold, Size: 42, Gray: canvas.Black}
	loT := canvas.Text{Font: canvas.Regular, Size: 42, Gray: canvas.Dark}
	amount := canvas.Text{Font: canvas.Regular, Size: 30, Gray: canvas.Dark, Align: canvas.Center}
	for i, d := range days {
		cx := float64(r.Min.X) + colW*(float64(i)+0.5)
		if i > 0 {
			x := int(float64(r.Min.X) + colW*float64(i))
			c.Rect(image.Rect(x-1, r.Min.Y+10, x+1, r.Max.Y-10), canvas.Light)
		}
		label := d.Date.Format("Mon")
		if i == 0 {
			label = "Today"
		}
		c.Draw(name, int(cx), r.Min.Y+40, label)
		_, ic := describe(d.Code)
		drawIcon(c, ic, false, cx, float64(r.Min.Y)+125, 128, canvas.White)

		hi, lo := temp(d.Max), " / "+temp(d.Min)
		wHi, wLo := hiT.Width(hi), loT.Width(lo)
		x0 := int(cx) - (wHi+wLo)/2
		c.Draw(hiT, x0, r.Min.Y+238, hi)
		c.Draw(loT, x0+wHi, r.Min.Y+238, lo)

		snow := d.Snowfall >= 0.5
		var what string
		switch {
		case snow:
			what = fmt.Sprintf("%.0f cm", d.Snowfall)
		case d.Precip >= 0.5:
			what = fmt.Sprintf("%.0f mm", d.Precip)
		case d.Precip >= 0.1:
			what = "< 1 mm"
		default:
			what = "dry"
		}
		if d.Chance > 0 && what != "dry" {
			what += fmt.Sprintf(" · %d%%", d.Chance)
		}
		x := int(cx)
		if snow { // a snowflake leads the amount
			x += 20
			wd := amount.Width(what)
			p := pen{c: c, cx: float64(x - wd/2 - 24), cy: float64(r.Min.Y + 276), u: 1, w: 3.2}
			p.flake(0, 0, 13)
		}
		c.Draw(amount, x, r.Min.Y+286, what)
	}
}
