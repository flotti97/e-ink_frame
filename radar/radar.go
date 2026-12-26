// Package radar draws the Radar: where it rained or snowed around a place
// in the last few minutes, from RainViewer's radar composite, on a map of
// borders, lakes and towns, in the panel's grays.
package radar

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"math"
	"net/http"
	"sync"
	"time"
)

// Zoom and TileSize are the finest radar tiles RainViewer's free API serves:
// about 400 m a pixel in central Europe, so the panel shows some 780 × 590 km.
const (
	Zoom     = 7
	TileSize = 512
	world    = TileSize << Zoom // pixels round the equator
)

// project turns a position into pixels on the whole Web Mercator map.
func project(p lonLat) (x, y float64) {
	lat := max(-85.05, min(85.05, p.Lat)) * math.Pi / 180
	x = (p.Lon + 180) / 360 * world
	y = (1 - math.Log(math.Tan(lat)+1/math.Cos(lat))/math.Pi) / 2 * world
	return x, y
}

// unproject is the position at map pixel x, y.
func unproject(x, y float64) lonLat {
	lon := x/world*360 - 180
	lat := math.Atan(math.Sinh(math.Pi*(1-2*y/world))) * 180 / math.Pi
	return lonLat{lon, lat}
}

// View is the part of the map on the panel: Size pixels with Origin, the
// top-left corner, in whole-map pixels.
type View struct {
	Origin image.Point
	Size   image.Point
}

// ViewAt centres a w×h View on lat, lon.
func ViewAt(lat, lon float64, w, h int) View {
	x, y := project(lonLat{lon, lat})
	return View{image.Pt(int(math.Round(x))-w/2, int(math.Round(y))-h/2), image.Pt(w, h)}
}

// box is the area the View covers, in degrees.
func (v View) box() box {
	nw := unproject(float64(v.Origin.X), float64(v.Origin.Y))
	se := unproject(float64(v.Origin.X+v.Size.X), float64(v.Origin.Y+v.Size.Y))
	return box{nw.Lon, se.Lat, se.Lon, nw.Lat}
}

// at is where p falls in the View, in panel pixels.
func (v View) at(p lonLat) (float64, float64) {
	x, y := project(p)
	return x - float64(v.Origin.X), y - float64(v.Origin.Y)
}

// Precipitation is what the radar saw in a pixel.
type Precipitation uint8

// Intensities, from none to extreme, as reflectivity bands. Snow is the same
// band plus Snow.
const (
	None     Precipitation = iota
	Light                  // 5–20 dBZ, under about 0.6 mm/h
	Moderate               // 20–30 dBZ, up to about 3 mm/h
	Heavy                  // 30–40 dBZ, up to about 12 mm/h
	Intense                // 40–50 dBZ, up to about 50 mm/h
	Extreme                // 50 dBZ and over
	Snow     Precipitation = 8
)

// Intensity is p without the Snow flag.
func (p Precipitation) Intensity() Precipitation { return p &^ Snow }

// IsSnow reports whether p fell as snow.
func (p Precipitation) IsSnow() bool { return p&Snow != 0 }

func band(dBZ int) Precipitation {
	switch {
	case dBZ < 5:
		return None
	case dBZ < 20:
		return Light
	case dBZ < 30:
		return Moderate
	case dBZ < 40:
		return Heavy
	case dBZ < 50:
		return Intense
	}
	return Extreme
}

var (
	shadesOnce sync.Once
	byColor    map[uint32]Precipitation
)

// classify turns a Universal Blue colour back into Precipitation; colours
// not in the scheme get the nearest one.
func classify(rgba uint32) Precipitation {
	if rgba&0xFF == 0 {
		return None
	}
	shadesOnce.Do(func() {
		byColor = map[uint32]Precipitation{}
		for _, s := range rainShades {
			byColor[s.rgba] = band(int(s.dBZ))
		}
		for _, s := range snowShades {
			if b := band(int(s.dBZ)); b != None {
				byColor[s.rgba] = b | Snow
			} else {
				byColor[s.rgba] = None
			}
		}
	})
	if p, ok := byColor[rgba]; ok {
		return p
	}
	best, bestD := None, math.MaxInt
	for _, tbl := range [][]shade{rainShades, snowShades} {
		for _, s := range tbl {
			if d := colorDist(s.rgba, rgba); d < bestD {
				best, bestD = byColor[s.rgba], d
			}
		}
	}
	return best
}

func colorDist(a, b uint32) int {
	d := 0
	for sh := 0; sh < 32; sh += 8 {
		x := int(a>>sh&0xFF) - int(b>>sh&0xFF)
		d += x * x
	}
	return d
}

// Echo is one radar picture of a View: Precipitation per panel pixel, row
// by row, and when the radar saw it.
type Echo struct {
	View View
	Time time.Time
	Pix  []Precipitation
}

// At is the Precipitation at panel pixel x, y.
func (e *Echo) At(x, y int) Precipitation { return e.Pix[y*e.View.Size.X+x] }

// Source fetches radar pictures from RainViewer.
type Source struct {
	URL    string // the frame list; "" means RainViewer's public API
	Client *http.Client
}

const userAgent = "e-ink_frame/1 (github.com/flotti97/e-ink_frame)"

// Fetch gets the latest radar picture of v.
func (s *Source) Fetch(ctx context.Context, v View) (*Echo, error) {
	host, path, at, err := s.latest(ctx)
	if err != nil {
		return nil, err
	}
	e := &Echo{View: v, Time: at, Pix: make([]Precipitation, v.Size.X*v.Size.Y)}
	type tile struct{ x, y int }
	var tiles []tile
	for ty := floorDiv(v.Origin.Y, TileSize); ty*TileSize < v.Origin.Y+v.Size.Y; ty++ {
		for tx := floorDiv(v.Origin.X, TileSize); tx*TileSize < v.Origin.X+v.Size.X; tx++ {
			if ty >= 0 && ty < 1<<Zoom {
				tiles = append(tiles, tile{tx, ty})
			}
		}
	}
	// A few at a time: the Pi Zero has one core, but waits on the network.
	sem := make(chan struct{}, 4)
	errs := make(chan error, len(tiles))
	var wg sync.WaitGroup
	for _, t := range tiles {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			wrapped := ((t.x % (1 << Zoom)) + (1 << Zoom)) % (1 << Zoom)
			url := fmt.Sprintf("%s%s/%d/%d/%d/%d/2/1_1.png", host, path, TileSize, Zoom, wrapped, t.y)
			img, err := s.tile(ctx, url)
			if err != nil {
				errs <- err
				return
			}
			e.paint(img, image.Pt(t.x*TileSize, t.y*TileSize))
		}()
	}
	wg.Wait()
	close(errs)
	if err := <-errs; err != nil {
		return nil, err
	}
	return e, nil
}

// paint classifies the tile at whole-map position at into the Echo. Tiles
// never overlap, so tiles may be painted at the same time.
func (e *Echo) paint(img image.Image, at image.Point) {
	v := e.View
	r := image.Rectangle{at, at.Add(image.Pt(TileSize, TileSize))}.
		Intersect(image.Rectangle{v.Origin, v.Origin.Add(v.Size)})
	cache := map[uint32]Precipitation{}
	set := func(x, y int, rgba uint32) {
		p, ok := cache[rgba]
		if !ok {
			p = classify(rgba)
			cache[rgba] = p
		}
		e.Pix[(y-v.Origin.Y)*v.Size.X+(x-v.Origin.X)] = p
	}
	b := img.Bounds()
	if m, ok := img.(*image.NRGBA); ok { // what RainViewer sends: read it directly
		for y := r.Min.Y; y < r.Max.Y; y++ {
			row := m.Pix[m.PixOffset(b.Min.X+r.Min.X-at.X, b.Min.Y+y-at.Y):]
			for x := r.Min.X; x < r.Max.X; x++ {
				i := (x - r.Min.X) * 4
				if row[i+3] == 0 {
					continue
				}
				set(x, y, uint32(row[i])<<24|uint32(row[i+1])<<16|uint32(row[i+2])<<8|uint32(row[i+3]))
			}
		}
		return
	}
	rgbaAt := colorAt(img)
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			if rgba := rgbaAt(x-at.X, y-at.Y); rgba&0xFF != 0 {
				set(x, y, rgba)
			}
		}
	}
}

// colorAt reads pixels of img, counted from its top-left corner, as
// non-premultiplied 8-bit RGBA, as the colour table has them.
func colorAt(img image.Image) func(x, y int) uint32 {
	b := img.Bounds()
	switch m := img.(type) {
	case *image.Paletted:
		pal := make([]uint32, len(m.Palette))
		for i, c := range m.Palette {
			pal[i] = nrgba(c)
		}
		return func(x, y int) uint32 { return pal[m.Pix[m.PixOffset(b.Min.X+x, b.Min.Y+y)]] }
	}
	return func(x, y int) uint32 { return nrgba(img.At(b.Min.X+x, b.Min.Y+y)) }
}

func nrgba(c color.Color) uint32 {
	n := color.NRGBAModel.Convert(c).(color.NRGBA)
	return uint32(n.R)<<24 | uint32(n.G)<<16 | uint32(n.B)<<8 | uint32(n.A)
}

// latest returns where RainViewer keeps its newest radar picture and when
// it was taken.
func (s *Source) latest(ctx context.Context) (host, path string, at time.Time, err error) {
	url := s.URL
	if url == "" {
		url = "https://api.rainviewer.com/public/weather-maps.json"
	}
	body, err := s.get(ctx, url, 1<<20)
	if err != nil {
		return "", "", time.Time{}, err
	}
	var maps struct {
		Host  string `json:"host"`
		Radar struct {
			Past []struct {
				Time int64  `json:"time"`
				Path string `json:"path"`
			} `json:"past"`
		} `json:"radar"`
	}
	if err := json.Unmarshal(body, &maps); err != nil {
		return "", "", time.Time{}, fmt.Errorf("radar frame list: %w", err)
	}
	past := maps.Radar.Past
	if maps.Host == "" || len(past) == 0 {
		return "", "", time.Time{}, errors.New("radar frame list is empty")
	}
	last := past[len(past)-1]
	return maps.Host, last.Path, time.Unix(last.Time, 0), nil
}

func (s *Source) tile(ctx context.Context, url string) (image.Image, error) {
	body, err := s.get(ctx, url, 4<<20)
	if err != nil {
		return nil, err
	}
	img, err := png.Decode(bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("radar tile: %w", err)
	}
	return img, nil
}

func (s *Source) get(ctx context.Context, url string, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", userAgent)
	client := s.Client
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}
	res, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s answered %s", url, res.Status)
	}
	return io.ReadAll(io.LimitReader(res.Body, limit))
}

func floorDiv(a, b int) int {
	q := a / b
	if a%b != 0 && (a < 0) != (b < 0) {
		q--
	}
	return q
}
