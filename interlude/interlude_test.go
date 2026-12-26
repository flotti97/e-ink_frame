package interlude

import (
	"strings"
	"testing"

	"github.com/flotti97/e-ink_frame/forecast"
)

var somewhere = forecast.Place{Name: "Salzburg", Lat: 47.8, Lon: 13.04}

// run counts Slides and asks for an Interlude n times, writing "s" for a
// Slide and the first letter of each Interlude.
func run(s *Schedule, set Settings, n int) string {
	var b strings.Builder
	for range n {
		if k, ok := s.Next(set); ok {
			b.WriteString(strings.ToUpper(string(k[:1])))
			continue
		}
		s.Slide()
		b.WriteByte('s')
	}
	return b.String()
}

func TestScheduleComesAfterEveryFewSlides(t *testing.T) {
	set := Settings{Forecast: true, Radar: true, Every: 3, Place: somewhere}
	if got, want := run(&Schedule{}, set, 12), "sssFRsssFRss"; got != want {
		t.Errorf("schedule %s, want %s", got, want)
	}
	set.Radar = false
	if got, want := run(&Schedule{}, set, 9), "sssFsssFs"; got != want {
		t.Errorf("forecast only: %s, want %s", got, want)
	}
	set.Forecast = false
	if got, want := run(&Schedule{}, set, 9), "sssssssss"; got != want {
		t.Errorf("all off: %s, want %s", got, want)
	}
}

func TestScheduleSkipsAnInterludeTurnedOffMidRound(t *testing.T) {
	s := &Schedule{}
	set := Settings{Forecast: true, Radar: true, Every: 1, Place: somewhere}
	s.Slide()
	if k, _ := s.Next(set); k != Forecast {
		t.Fatalf("first %q, want the Forecast", k)
	}
	set.Radar = false
	if k, ok := s.Next(set); ok {
		t.Errorf("got %q after the Radar was turned off", k)
	}
}

func TestValidate(t *testing.T) {
	for _, tc := range []struct {
		set Settings
		ok  bool
	}{
		{Default, true},
		{Settings{Every: 4, Forecast: true, Place: somewhere}, true},
		{Settings{Every: 4, Forecast: true}, false}, // nowhere
		{Settings{Every: 0, Place: somewhere}, false},
		{Settings{Every: 4, Radar: true, Place: forecast.Place{Name: "Pole", Lat: 89}}, false},
	} {
		if err := tc.set.Validate(); (err == nil) != tc.ok {
			t.Errorf("%+v: %v", tc.set, err)
		}
	}
}
