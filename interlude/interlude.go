// Package interlude is about Interludes: pages the Frame draws itself, the
// Forecast and the Radar, shown in place of a Slide every few Slides.
package interlude

import (
	"context"
	"errors"
	"fmt"
	"image"
	"net/http"
	"slices"
	"time"

	"github.com/flotti97/e-ink_frame/forecast"
	"github.com/flotti97/e-ink_frame/radar"
	"github.com/flotti97/e-ink_frame/slide"
)

// Kind is which Interlude.
type Kind string

// The Interludes, in the order they follow each other.
const (
	Forecast Kind = "forecast"
	Radar    Kind = "radar"
)

// Kinds lists every Kind in order.
var Kinds = []Kind{Forecast, Radar}

// Settings are which Interludes are shown, how often and for where.
type Settings struct {
	Forecast bool
	Radar    bool
	Every    int // Slides between one round of Interludes and the next
	Place    forecast.Place
}

// Limits of Settings.Every.
const (
	MinEvery = 1
	MaxEvery = 100
)

// Default is the Settings when the config leaves them out.
var Default = Settings{Every: 4}

// Has reports whether Interlude k is on.
func (s Settings) Has(k Kind) bool {
	switch k {
	case Forecast:
		return s.Forecast
	case Radar:
		return s.Radar
	}
	return false
}

// On lists the Interludes that are on, in order.
func (s Settings) On() []Kind {
	var on []Kind
	for _, k := range Kinds {
		if s.Has(k) {
			on = append(on, k)
		}
	}
	return on
}

// Validate reports Settings the Frame can't work with. The Place may be
// unset while every Interlude is off.
func (s Settings) Validate() error {
	if s.Every < MinEvery || s.Every > MaxEvery {
		return fmt.Errorf("interludes every %d Slides out of range (%d..%d)", s.Every, MinEvery, MaxEvery)
	}
	if s.Place.IsZero() {
		if len(s.On()) > 0 {
			return errors.New("set a place for the forecast and radar")
		}
		return nil
	}
	return s.Place.Validate()
}

// Schedule decides when Interludes come: after every Every Slides, the
// Interludes that are on, one after the other, each in place of a Slide.
type Schedule struct {
	slides int    // Slides since the last round
	due    []Kind // still to come in this round
}

// Slide counts a Slide shown.
func (s *Schedule) Slide() { s.slides++ }

// Next returns the Interlude to show instead of the next Slide, if one is
// due under set.
func (s *Schedule) Next(set Settings) (Kind, bool) {
	if len(s.due) == 0 {
		if s.slides < set.Every {
			return "", false
		}
		s.due, s.slides = set.On(), 0
	}
	for len(s.due) > 0 {
		k := s.due[0]
		s.due = s.due[1:]
		if set.Has(k) { // it may have been turned off since the round began
			return k, true
		}
	}
	return "", false
}

var client = &http.Client{Timeout: 30 * time.Second}

// retryAfter is how long Draw waits before trying a failed fetch again:
// Open-Meteo and RainViewer are sometimes briefly overloaded.
var retryAfter = 10 * time.Second

// Draw fetches what Interlude k shows for set's Place and draws it for the
// panel, as of now. A failed fetch is tried once more.
func Draw(ctx context.Context, k Kind, set Settings, now time.Time) (*image.Gray, error) {
	if err := set.Place.Validate(); err != nil {
		return nil, err
	}
	g, err := draw(ctx, k, set, now)
	if err == nil || !slices.Contains(Kinds, k) {
		return g, err
	}
	select {
	case <-time.After(retryAfter):
	case <-ctx.Done():
		return nil, err
	}
	return draw(ctx, k, set, now)
}

func draw(ctx context.Context, k Kind, set Settings, now time.Time) (*image.Gray, error) {
	switch k {
	case Forecast:
		f, err := forecast.Fetch(ctx, client, set.Place)
		if err != nil {
			return nil, err
		}
		return forecast.Draw(f, slide.Width, slide.Height, now), nil
	case Radar:
		src := radar.Source{Client: client}
		e, err := src.Fetch(ctx, radar.ViewAt(set.Place.Lat, set.Place.Lon, slide.Width, slide.Height))
		if err != nil {
			return nil, err
		}
		return radar.Draw(e, set.Place.Name, now), nil
	}
	return nil, fmt.Errorf("no Interlude %q", k)
}
