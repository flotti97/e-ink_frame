package slideshow

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/flotti97/e-ink_frame/dashboard"
	"github.com/flotti97/e-ink_frame/forecast"
	"github.com/flotti97/e-ink_frame/interlude"
	"github.com/flotti97/e-ink_frame/internal/atomicfile"
	"github.com/flotti97/e-ink_frame/tag"
)

// Config holds the Frame's settings, read from a JSON file such as
//
//	{"interval": "45m", "library": "data", "state": "data/shuffle.json", "listen": ":8080", "vcom": -1.58, "flip": false,
//	 "clock": true, "clock_step": 20, "clock_style": "ink",
//	 "tag": true, "tag_auto": true, "tag_position": "top-left", "tag_font": "caveat", "tag_size": 64, "tag_padding": 48,
//	 "dashboard": false, "dashboard_url": "http://homeassistant.local:10000/lovelace/0?viewport=1872x1404", "dashboard_interval": "5m",
//	 "forecast": true, "radar": true, "interlude_every": 4,
//	 "place": {"name": "Saalbach", "region": "State of Salzburg, Austria", "lat": 47.3914, "lon": 12.6364, "elevation": 1003}}
type Config struct {
	Interval   time.Duration      // time between Slides
	Library    string             // Image library directory
	State      string             // where the Shuffle is saved
	Listen     string             // address of the upload page
	VCOM       float64            // panel VCOM in volts, from its flex cable; 0 means unset
	Flip       bool               // turn every picture 180°, for a Frame hung the other way up
	Clock      ClockSettings      // how the time is written on every Slide
	Tag        tag.Settings       // how locations are written on Slides
	Dashboard  dashboard.Settings // a Home Assistant dashboard shown instead of Slides
	Interludes interlude.Settings // the Forecast and Radar shown between Slides
}

// Clock styles.
const (
	StyleInk   = "ink"   // black or white straight on the photo, in DU
	StyleChalk = "chalk" // white on a black band, in the faster A2
)

// ClockSettings is how the Clock writes the time.
type ClockSettings struct {
	On    bool
	Step  int    // pixels of pen travel per partial Refresh
	Style string // StyleInk or StyleChalk
}

// Limits of ClockSettings.Step.
const (
	MinClockStep = 5
	MaxClockStep = 200
)

// Validate reports settings the Clock can't write with.
func (c ClockSettings) Validate() error {
	if c.Step < MinClockStep || c.Step > MaxClockStep {
		return fmt.Errorf("clock step %d px out of range (%d..%d)", c.Step, MinClockStep, MaxClockStep)
	}
	if c.Style != StyleInk && c.Style != StyleChalk {
		return fmt.Errorf("clock style %q unknown (want %q or %q)", c.Style, StyleInk, StyleChalk)
	}
	return nil
}

// DefaultConfig is used for anything the config file leaves out.
var DefaultConfig = Config{
	Interval:   45 * time.Minute,
	Library:    "data",
	State:      "data/shuffle.json",
	Listen:     ":8080",
	Clock:      ClockSettings{On: true, Step: 20, Style: StyleInk},
	Tag:        tag.Default,
	Dashboard:  dashboard.Default,
	Interludes: interlude.Default,
}

// LoadConfig reads the config file at path. A missing file gives DefaultConfig.
func LoadConfig(path string) (Config, error) {
	c := DefaultConfig
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return c, nil
	}
	if err != nil {
		return c, err
	}

	var raw struct {
		Interval *string         `json:"interval"`
		Library  *string         `json:"library"`
		State    *string         `json:"state"`
		Listen   *string         `json:"listen"`
		VCOM     *float64        `json:"vcom"`
		Flip     *bool           `json:"flip"`
		Clock    *bool           `json:"clock"`
		Step     *int            `json:"clock_step"`
		Style    *string         `json:"clock_style"`
		Tag      *bool           `json:"tag"`
		TagAuto  *bool           `json:"tag_auto"`
		TagPos   *string         `json:"tag_position"`
		TagFont  *string         `json:"tag_font"`
		TagSize  *int            `json:"tag_size"`
		TagPad   *int            `json:"tag_padding"`
		Dash     *bool           `json:"dashboard"`
		DashURL  *string         `json:"dashboard_url"`
		DashIntv *string         `json:"dashboard_interval"`
		Forecast *bool           `json:"forecast"`
		Radar    *bool           `json:"radar"`
		Every    *int            `json:"interlude_every"`
		Place    *forecast.Place `json:"place"`
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&raw); err != nil {
		return c, fmt.Errorf("%s: %w", path, err)
	}
	if raw.Interval != nil {
		d, err := time.ParseDuration(*raw.Interval)
		if err != nil {
			return c, fmt.Errorf("%s: interval: %w", path, err)
		}
		if d <= 0 {
			return c, fmt.Errorf("%s: interval must be positive, got %s", path, d)
		}
		c.Interval = d
	}
	if raw.Library != nil {
		c.Library = *raw.Library
	}
	if raw.State != nil {
		c.State = *raw.State
	}
	if raw.Listen != nil {
		c.Listen = *raw.Listen
	}
	if raw.VCOM != nil {
		c.VCOM = *raw.VCOM
	}
	if raw.Flip != nil {
		c.Flip = *raw.Flip
	}
	if raw.Clock != nil {
		c.Clock.On = *raw.Clock
	}
	if raw.Step != nil {
		c.Clock.Step = *raw.Step
	}
	if raw.Style != nil {
		c.Clock.Style = *raw.Style
	}
	if raw.Tag != nil {
		c.Tag.On = *raw.Tag
	}
	if raw.TagAuto != nil {
		c.Tag.Auto = *raw.TagAuto
	}
	if raw.TagPos != nil {
		c.Tag.Position = *raw.TagPos
	}
	if raw.TagFont != nil {
		c.Tag.Font = *raw.TagFont
	}
	if raw.TagSize != nil {
		c.Tag.Size = *raw.TagSize
	}
	if raw.TagPad != nil {
		c.Tag.Padding = *raw.TagPad
	}
	if raw.Dash != nil {
		c.Dashboard.On = *raw.Dash
	}
	if raw.DashURL != nil {
		c.Dashboard.URL = *raw.DashURL
	}
	if raw.DashIntv != nil {
		d, err := time.ParseDuration(*raw.DashIntv)
		if err != nil {
			return c, fmt.Errorf("%s: dashboard_interval: %w", path, err)
		}
		c.Dashboard.Interval = d
	}
	if raw.Forecast != nil {
		c.Interludes.Forecast = *raw.Forecast
	}
	if raw.Radar != nil {
		c.Interludes.Radar = *raw.Radar
	}
	if raw.Every != nil {
		c.Interludes.Every = *raw.Every
	}
	if raw.Place != nil {
		c.Interludes.Place = *raw.Place
	}
	if err := c.Dashboard.Validate(); err != nil {
		return c, fmt.Errorf("%s: %w", path, err)
	}
	if err := c.Interludes.Validate(); err != nil {
		return c, fmt.Errorf("%s: %w", path, err)
	}
	if err := c.Clock.Validate(); err != nil {
		return c, fmt.Errorf("%s: %w", path, err)
	}
	if err := c.Tag.Validate(); err != nil {
		return c, fmt.Errorf("%s: %w", path, err)
	}
	return c, nil
}

// SaveClock sets the clock settings in the config file at path, keeping its
// other settings. A missing file is created.
func SaveClock(path string, c ClockSettings) error {
	return save(path, map[string]any{"clock": c.On, "clock_step": c.Step, "clock_style": c.Style})
}

// SaveInterval sets the time between Slides in the config file at path,
// keeping its other settings. A missing file is created.
func SaveInterval(path string, d time.Duration) error {
	return save(path, map[string]any{"interval": d.String()})
}

// SaveTag sets the tag settings in the config file at path, keeping its
// other settings. A missing file is created.
func SaveTag(path string, t tag.Settings) error {
	return save(path, map[string]any{"tag": t.On, "tag_auto": t.Auto, "tag_position": t.Position, "tag_font": t.Font, "tag_size": t.Size, "tag_padding": t.Padding})
}

// SaveDashboard sets the dashboard settings in the config file at path,
// keeping its other settings. A missing file is created.
func SaveDashboard(path string, d dashboard.Settings) error {
	return save(path, map[string]any{"dashboard": d.On, "dashboard_url": d.URL, "dashboard_interval": d.Interval.String()})
}

// SaveInterludes sets the Interlude settings in the config file at path,
// keeping its other settings. A missing file is created.
func SaveInterludes(path string, set interlude.Settings) error {
	var place any // null while no Place is set
	if !set.Place.IsZero() {
		place = set.Place
	}
	return save(path, map[string]any{"forecast": set.Forecast, "radar": set.Radar, "interlude_every": set.Every, "place": place})
}

// save sets these keys in the config file at path, keeping the others.
func save(path string, set map[string]any) error {
	raw := map[string]json.RawMessage{}
	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err == nil {
		if err := json.Unmarshal(data, &raw); err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
	}
	for k, v := range set {
		raw[k], _ = json.Marshal(v)
	}
	out, err := json.MarshalIndent(raw, "", "\t")
	if err != nil {
		return err
	}
	return atomicfile.Write(path, append(out, '\n'))
}
