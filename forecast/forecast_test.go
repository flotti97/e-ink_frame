package forecast

import (
	"context"
	"errors"
	"image"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

var saalbach = Place{Name: "Saalbach", Region: "State of Salzburg, Austria", Lat: 47.3914, Lon: 12.6364, Elevation: 1003}

// serve answers every request with the file at path and records the query.
func serve(t *testing.T, path string, query *string) *httptest.Server {
	t.Helper()
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if query != nil {
			*query = r.URL.RawQuery
		}
		w.Write(body)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func fetchFixture(t *testing.T) *Forecast {
	t.Helper()
	var query string
	srv := serve(t, "testdata/saalbach.json", &query)
	old := URL
	URL = srv.URL
	t.Cleanup(func() { URL = old })
	f, err := Fetch(context.Background(), srv.Client(), saalbach)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(query, "elevation=1003") || !strings.Contains(query, "snow_depth") {
		t.Errorf("asked %s", query)
	}
	return f
}

func TestFetchReadsTheForecast(t *testing.T) {
	f := fetchFixture(t)
	if f.Place != saalbach || f.Elevation != 1003 {
		t.Errorf("place %+v at %.0f m", f.Place, f.Elevation)
	}
	n := f.Now
	if n.Time.Format("2006-01-02 15:04 -0700") != "2026-12-26 13:30 +0100" || n.Temp != 5 || n.Code != 0 || !n.Day {
		t.Errorf("now %+v", n)
	}
	if n.SnowDepth <= 0 || n.SnowDepth > 100 {
		t.Errorf("snow depth %.1f cm, want centimetres", n.SnowDepth)
	}
	if got := f.Hours[0].Time.Hour(); got != 13 {
		t.Errorf("hours start at %d, want the current hour", got)
	}
	if len(f.Hours) < ChartHours || len(f.Days) != 7 {
		t.Errorf("%d hours, %d days", len(f.Hours), len(f.Days))
	}
	if d := f.Days[1]; d.Snowfall < 1 || d.Sunrise.Hour() != 7 || d.Max < d.Min {
		t.Errorf("tomorrow %+v", d)
	}
}

func TestFetchReportsOpenMeteosReason(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		w.Write([]byte(`{"error": true, "reason": "Latitude must be in range of -90 to 90°."}`))
	}))
	defer srv.Close()
	old := URL
	URL = srv.URL
	defer func() { URL = old }()
	_, err := Fetch(context.Background(), srv.Client(), saalbach)
	if err == nil || !strings.Contains(err.Error(), "Latitude must be") {
		t.Errorf("error %v", err)
	}
}

func TestDrawFillsThePanelInItsGrays(t *testing.T) {
	f := fetchFixture(t)
	g := Draw(f, 1872, 1404, f.Now.Time)
	if g.Bounds() != image.Rect(0, 0, 1872, 1404) {
		t.Fatalf("drawn %v", g.Bounds())
	}
	black := 0
	for _, v := range g.Pix {
		if v%17 != 0 {
			t.Fatalf("gray %d is not a panel level", v)
		}
		if v == 0 {
			black++
		}
	}
	if black < 20000 {
		t.Errorf("only %d black pixels: hardly anything drawn", black)
	}
}

func TestDrawCopesWithNightAndEveryWeather(t *testing.T) {
	f := fetchFixture(t)
	for _, code := range []int{0, 1, 2, 3, 45, 51, 56, 61, 65, 66, 71, 75, 77, 80, 85, 95, 99, 42} {
		f.Now.Code, f.Now.Day = code, code%2 == 0
		f.Days[0].Code = code
		Draw(f, 1872, 1404, f.Now.Time)
	}
}

func TestDescribeKnowsTheWMOCodes(t *testing.T) {
	for _, code := range []int{0, 1, 2, 3, 45, 48, 51, 53, 55, 56, 57, 61, 63, 65, 66, 67, 71, 73, 75, 77, 80, 81, 82, 85, 86, 95, 96, 99} {
		if d, _ := describe(code); d == "Unknown" {
			t.Errorf("code %d unknown", code)
		}
	}
}

func TestTempUsesARealMinus(t *testing.T) {
	for v, want := range map[float64]string{-3.4: "−3°", -0.4: "0°", 12.6: "13°"} {
		if got := temp(v); got != want {
			t.Errorf("temp(%v) = %q, want %q", v, got, want)
		}
	}
}

func TestIsSnow(t *testing.T) {
	if !isSnow(Hour{Precip: 1, Snowfall: 0.7}) {
		t.Error("0.7 cm from 1 mm is snow")
	}
	if isSnow(Hour{Precip: 2, Snowfall: 0.1}) {
		t.Error("mostly rain is not snow")
	}
}

func TestSearchFindsThePlace(t *testing.T) {
	var asked string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = r.URL.Query().Get("name")
		if asked == "Atlantis" {
			w.Write([]byte(`{"generationtime_ms": 0.2}`))
			return
		}
		w.Write([]byte(`{"results":[{"name":"Saalbach","latitude":47.3914,"longitude":12.6364,"elevation":1003.0,
			"country":"Austria","admin1":"State of Salzburg"}]}`))
	}))
	defer srv.Close()
	old := GeocodeURL
	GeocodeURL = srv.URL
	defer func() { GeocodeURL = old }()

	p, err := Search(context.Background(), srv.Client(), "  Saalbach ")
	if err != nil || p != saalbach {
		t.Errorf("found %+v, %v", p, err)
	}
	if asked != "Saalbach" {
		t.Errorf("asked for %q, want the name trimmed", asked)
	}
	if _, err := Search(context.Background(), srv.Client(), "Atlantis"); !errors.Is(err, ErrNoSuchPlace) {
		t.Errorf("Atlantis: %v", err)
	}
}

func TestSearchTakesCoordinatesAsTheyAre(t *testing.T) {
	p, err := Search(context.Background(), nil, "47.3914, 12.6364")
	if err != nil || p.Lat != 47.3914 || p.Lon != 12.6364 || p.Name == "" {
		t.Errorf("got %+v, %v", p, err)
	}
	if err := p.Validate(); err != nil {
		t.Error(err)
	}
}

func TestDrawIsQuick(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	f := fetchFixture(t)
	start := time.Now()
	Draw(f, 1872, 1404, f.Now.Time)
	if d := time.Since(start); d > 2*time.Second {
		t.Errorf("drawing took %s on a PC; the Pi Zero is some 20 times slower", d)
	}
}
