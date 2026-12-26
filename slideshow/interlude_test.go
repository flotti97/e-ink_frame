package slideshow

import (
	"context"
	"errors"
	"image"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/flotti97/e-ink_frame/forecast"
	"github.com/flotti97/e-ink_frame/interlude"
)

// Interludes are told apart from Slides by their first pixel.
const (
	forecastPix = 250
	radarPix    = 251
)

func drawInterlude(_ context.Context, k interlude.Kind, _ interlude.Settings, _ time.Time) (*image.Gray, error) {
	g := image.NewGray(image.Rect(0, 0, 4, 3))
	g.Pix[0] = map[interlude.Kind]uint8{interlude.Forecast: forecastPix, interlude.Radar: radarPix}[k]
	return g, nil
}

var salzburg = forecast.Place{Name: "Salzburg", Lat: 47.8, Lon: 13.04}

// shownAs is what the panel showed: "s" for a Slide, "F" for the Forecast,
// "R" for the Radar.
func shownAs(panel *recordingPanel) string {
	var b strings.Builder
	for _, p := range panel.shown {
		switch p {
		case forecastPix:
			b.WriteByte('F')
		case radarPix:
			b.WriteByte('R')
		default:
			b.WriteByte('s')
		}
	}
	return b.String()
}

func newInterludeShow(t *testing.T, set interlude.Settings, waits int) (*Slideshow, *recordingPanel, context.Context) {
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	n := 0
	show, panel := newShow(t, 5, func(ctx context.Context, d time.Duration) error {
		n++
		if n > waits {
			cancel()
			return ctx.Err()
		}
		return nil
	})
	show.Interludes, show.DrawInterlude = set, drawInterlude
	return show, panel, ctx
}

func TestInterludesTakeTurnsAfterEveryFewSlides(t *testing.T) {
	set := interlude.Settings{Forecast: true, Radar: true, Every: 2, Place: salzburg}
	show, panel, ctx := newInterludeShow(t, set, 7)
	show.Run(ctx)
	if got, want := shownAs(panel), "ssFRssFR"; got != want {
		t.Errorf("panel showed %s, want %s", got, want)
	}
	if show.Current() != "" {
		t.Errorf("Current() = %q while the Radar is up", show.Current())
	}
}

func TestOnlyTheInterludesThatAreOnAreShown(t *testing.T) {
	set := interlude.Settings{Radar: true, Every: 3, Place: salzburg}
	show, panel, ctx := newInterludeShow(t, set, 8)
	show.Run(ctx)
	if got, want := shownAs(panel), "sssRsssRs"; got != want {
		t.Errorf("panel showed %s, want %s", got, want)
	}
}

func TestAFailedInterludeGivesWayToASlide(t *testing.T) {
	set := interlude.Settings{Forecast: true, Every: 1, Place: salzburg}
	show, panel, ctx := newInterludeShow(t, set, 2)
	var logged strings.Builder
	show.Log.SetOutput(&logged)
	show.DrawInterlude = func(context.Context, interlude.Kind, interlude.Settings, time.Time) (*image.Gray, error) {
		return nil, errors.New("open-meteo unreachable")
	}
	show.Run(ctx)
	if got, want := shownAs(panel), "sss"; got != want {
		t.Errorf("panel showed %s, want %s", got, want)
	}
	if !strings.Contains(logged.String(), "open-meteo unreachable") {
		t.Errorf("log %q does not say why", logged.String())
	}
}

func TestShowInterludePutsItUpAndRestartsTheInterval(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	var show *Slideshow
	var waits int
	show, panel := newShow(t, 3, func(wctx context.Context, d time.Duration) error {
		waits++
		if waits == 1 {
			if err := show.ShowInterlude(interlude.Radar); err != nil {
				t.Error(err)
			}
			<-wctx.Done() // cut short
			return wctx.Err()
		}
		cancel()
		return ctx.Err()
	})
	show.DrawInterlude = drawInterlude
	show.Interludes = interlude.Settings{Every: 4, Place: salzburg} // all off: shown on request only
	show.Run(ctx)
	if got := shownAs(panel); got != "sR" {
		t.Errorf("panel showed %s, want a Slide then the Radar", got)
	}
	if waits != 2 {
		t.Errorf("waited %d times, want the wait started over once", waits)
	}
}

func TestTheClockIsNotWrittenOnAnInterlude(t *testing.T) {
	show, panel := newShow(t, 2, nil)
	show.Clock.On, show.Clock.Step, show.Clock.Style = true, 20, StyleInk
	show.DrawInterlude = drawInterlude
	show.Interludes.Place = salzburg
	if err := show.ShowInterlude(interlude.Forecast); err != nil {
		t.Fatal(err)
	}
	if err := show.Tick(); err != nil {
		t.Fatal(err)
	}
	if len(panel.updates) != 0 {
		t.Errorf("%d partial Refreshes on the Forecast, want none", len(panel.updates))
	}
}

func TestSetInterludesValidatesAndSaves(t *testing.T) {
	show, _ := newShow(t, 1, nil)
	show.ConfigPath = filepath.Join(t.TempDir(), "frame.json")
	if err := show.SetInterludes(interlude.Settings{Forecast: true, Every: 4}); err == nil {
		t.Error("no place: want an error")
	}
	set := interlude.Settings{Forecast: true, Radar: true, Every: 6, Place: salzburg}
	if err := show.SetInterludes(set); err != nil {
		t.Fatal(err)
	}
	if show.InterludeSettings() != set {
		t.Errorf("settings %+v, want %+v", show.InterludeSettings(), set)
	}
	c, err := LoadConfig(show.ConfigPath)
	if err != nil {
		t.Fatal(err)
	}
	if c.Interludes != set {
		t.Errorf("saved %+v, want %+v", c.Interludes, set)
	}
}

func TestConfigReadsInterludes(t *testing.T) {
	c, err := LoadConfig(writeConfig(t, `{"forecast": true, "interlude_every": 3,
		"place": {"name": "Saalbach", "region": "Austria", "lat": 47.39, "lon": 12.64, "elevation": 1900}}`))
	if err != nil {
		t.Fatal(err)
	}
	want := interlude.Settings{Forecast: true, Every: 3, Place: forecast.Place{Name: "Saalbach", Region: "Austria", Lat: 47.39, Lon: 12.64, Elevation: 1900}}
	if c.Interludes != want {
		t.Errorf("interludes %+v, want %+v", c.Interludes, want)
	}
	if _, err := LoadConfig(writeConfig(t, `{"radar": true}`)); err == nil {
		t.Error("radar without a place: want an error")
	}
	d, err := LoadConfig(filepath.Join(t.TempDir(), "missing.json"))
	if err != nil || d.Interludes != interlude.Default {
		t.Errorf("default interludes %+v, %v", d.Interludes, err)
	}
}

func TestSavingNoPlaceWritesNull(t *testing.T) {
	path := filepath.Join(t.TempDir(), "frame.json")
	if err := SaveInterludes(path, interlude.Settings{Every: 4}); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(path)
	if !strings.Contains(string(data), `"place": null`) {
		t.Errorf("config %s", data)
	}
	c, err := LoadConfig(path)
	if err != nil || !slices.Equal(c.Interludes.On(), nil) || !c.Interludes.Place.IsZero() {
		t.Errorf("loaded %+v, %v", c.Interludes, err)
	}
}
