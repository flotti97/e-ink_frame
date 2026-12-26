package radar

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/flotti97/e-ink_frame/canvas"
)

const salzburgLat, salzburgLon = 47.8, 13.04

func TestClassifyReadsUniversalBlueBack(t *testing.T) {
	for rgba, want := range map[uint32]Precipitation{
		0x00000000: None,
		0x63615914: None,            // -10 dBZ: clutter and haze
		0x88ddeeff: Light,           // 15 dBZ rain
		0x006295ff: Moderate,        // 28 dBZ rain
		0x006296ff: Moderate,        // a shade off: the nearest
		0xffaa00ff: Intense,         // 40 dBZ rain
		0xffaaffff: Extreme,         // 55 dBZ rain
		0x4f8fffff: Heavy | Snow,    // 30 dBZ snow
		0xbfffffff: Light | Snow,    // 10 dBZ snow
		0x7fbfffff: Moderate | Snow, // 20 dBZ snow
	} {
		if got := classify(rgba); got != want {
			t.Errorf("classify(%08x) = %d, want %d", rgba, got, want)
		}
	}
}

func TestProjectionRoundTrips(t *testing.T) {
	x, y := project(lonLat{salzburgLon, salzburgLat})
	p := unproject(x, y)
	if math.Abs(p.Lon-salzburgLon) > 1e-9 || math.Abs(p.Lat-salzburgLat) > 1e-9 {
		t.Errorf("round trip gave %+v", p)
	}
	v := ViewAt(salzburgLat, salzburgLon, 1872, 1404)
	if cx, cy := v.at(lonLat{salzburgLon, salzburgLat}); math.Abs(cx-936) > 1 || math.Abs(cy-702) > 1 {
		t.Errorf("Salzburg at %.1f, %.1f, want the middle", cx, cy)
	}
	b := v.box()
	if !(b.W < 8 && b.E > 18 && b.S < 46 && b.N > 49.5) {
		t.Errorf("view covers %+v, want about Munich to Vienna", b)
	}
}

func TestBaseMapHasBordersLakesAndTowns(t *testing.T) {
	v := ViewAt(salzburgLat, salzburgLon, 1872, 1404)
	counts := map[int]int{}
	var towns []string
	err := walk(v.box(), func(layer int, pts []lonLat) { counts[layer] += len(pts) }, func(t town) { towns = append(towns, t.Name) })
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range []int{layerOcean, layerLakes, layerCountries, layerStates} {
		if counts[l] == 0 {
			t.Errorf("layer %d empty around Salzburg", l)
		}
	}
	for _, want := range []string{"Salzburg", "Munich", "Vienna", "Innsbruck"} {
		if !slices.Contains(towns, want) {
			t.Errorf("no %s among %d towns", want, len(towns))
		}
	}
	if i, j := slices.Index(towns, "Vienna"), slices.Index(towns, "Salzburg"); i > j {
		t.Error("Vienna should come before Salzburg: towns go most important first")
	}
}

// rainViewer serves a frame list and tiles: the tile with the place in it
// is moderate rain on its left half and moderate snow on its right, the
// rest dry.
func rainViewer(t *testing.T, missing bool) *httptest.Server {
	t.Helper()
	x, y := project(lonLat{salzburgLon, salzburgLat})
	wet := fmt.Sprintf("/512/7/%d/%d/2/1_1.png", int(x)/TileSize, int(y)/TileSize)
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/maps.json":
			fmt.Fprintf(w, `{"host": %q, "radar": {"past": [{"time": 1798287000, "path": "/v2/radar/old"}, {"time": 1798287600, "path": "/v2/radar/new"}], "nowcast": []}}`, srv.URL)
		case strings.HasPrefix(r.URL.Path, "/v2/radar/new/"):
			if missing {
				http.NotFound(w, r)
				return
			}
			img := image.NewNRGBA(image.Rect(0, 0, TileSize, TileSize))
			if strings.HasSuffix(r.URL.Path, wet) {
				for py := range TileSize {
					for px := range TileSize {
						c := color.NRGBA{0x00, 0x62, 0x95, 0xff} // 28 dBZ rain
						if px >= TileSize/2 {
							c = color.NRGBA{0x7f, 0xbf, 0xff, 0xff} // 20 dBZ snow
						}
						img.SetNRGBA(px, py, c)
					}
				}
			}
			var b bytes.Buffer
			png.Encode(&b, img)
			w.Write(b.Bytes())
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestFetchPaintsTheLatestFrame(t *testing.T) {
	srv := rainViewer(t, false)
	src := &Source{URL: srv.URL + "/maps.json", Client: srv.Client()}
	v := ViewAt(salzburgLat, salzburgLon, 1872, 1404)
	e, err := src.Fetch(context.Background(), v)
	if err != nil {
		t.Fatal(err)
	}
	if !e.Time.Equal(time.Unix(1798287600, 0)) {
		t.Errorf("frame of %s, want the latest", e.Time)
	}
	// The tile's corner in the View, and what lies either side of its middle.
	x, y := project(lonLat{salzburgLon, salzburgLat})
	tx := int(x)/TileSize*TileSize - v.Origin.X
	ty := int(y)/TileSize*TileSize - v.Origin.Y
	if got := e.At(tx+10, ty+10); got != Moderate {
		t.Errorf("left half %d, want moderate rain", got)
	}
	if got := e.At(tx+TileSize-10, ty+10); got != Moderate|Snow {
		t.Errorf("right half %d, want moderate snow", got)
	}
	if got := e.At(tx-10, ty+10); tx-10 >= 0 && got != None {
		t.Errorf("next tile %d, want dry", got)
	}
}

func TestFetchFailsOnAMissingTile(t *testing.T) {
	srv := rainViewer(t, true)
	src := &Source{URL: srv.URL + "/maps.json", Client: srv.Client()}
	if _, err := src.Fetch(context.Background(), ViewAt(salzburgLat, salzburgLon, 800, 600)); err == nil {
		t.Error("want an error")
	}
}

func TestDrawShowsRainAndSnowInGrays(t *testing.T) {
	v := ViewAt(salzburgLat, salzburgLon, 1872, 1404)
	e := &Echo{View: v, Time: time.Date(2026, 12, 26, 13, 20, 0, 0, time.UTC), Pix: make([]Precipitation, 1872*1404)}
	// Heavy rain in a block left of the middle, light snow right of it.
	for y := 600; y < 800; y++ {
		for x := 1100; x < 1300; x++ {
			e.Pix[y*1872+x-400] = Heavy
			e.Pix[y*1872+x+200] = Light | Snow
		}
	}
	g := Draw(e, "Salzburg", e.Time.Add(5*time.Minute))
	if g.Bounds() != image.Rect(0, 0, 1872, 1404) {
		t.Fatalf("drawn %v", g.Bounds())
	}
	for _, v := range g.Pix {
		if v%17 != 0 {
			t.Fatalf("gray %d is not a panel level", v)
		}
	}
	// Borders and towns may cross the blocks, so count rather than pick.
	count := func(x0, x1 int) map[uint8]int {
		grays := map[uint8]int{}
		for y := 600; y < 800; y++ {
			for x := x0; x < x1; x++ {
				grays[g.GrayAt(x, y).Y]++
			}
		}
		return grays
	}
	if rain := count(700, 900); rain[Gray(Heavy)] < 200*200*8/10 {
		t.Errorf("heavy rain block grays %v, want mostly %d", rain, Gray(Heavy))
	}
	snow := count(1300, 1500)
	if snow[Gray(Light)] < 200*200/2 || snow[canvas.White] < 200*200/5 {
		t.Errorf("snow block grays %v, want light gray striped with white", snow)
	}
}

func BenchmarkDraw(b *testing.B) {
	v := ViewAt(salzburgLat, salzburgLon, 1872, 1404)
	e := &Echo{View: v, Time: time.Now(), Pix: make([]Precipitation, 1872*1404)}
	for i := range e.Pix {
		if i%7 < 3 {
			e.Pix[i] = Moderate
		}
	}
	for b.Loop() {
		Draw(e, "Salzburg", e.Time)
	}
}
