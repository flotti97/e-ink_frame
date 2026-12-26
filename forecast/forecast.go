// Package forecast draws the Forecast: the weather now, over the next two
// days hour by hour, and for the week, at one Place, from Open-Meteo, in
// shapes and grays that read well on the panel.
package forecast

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

// Now is the weather at the moment.
type Now struct {
	Time      time.Time
	Temp      float64 // °C
	Feels     float64 // °C
	Code      int     // WMO weather code
	Day       bool    // the sun is up
	Wind      float64 // km/h
	Gusts     float64 // km/h
	WindFrom  float64 // degrees, 0 north
	SnowDepth float64 // cm, at this hour
	Freezing  float64 // height of the 0 °C level, m
}

// Hour is the weather in one hour.
type Hour struct {
	Time     time.Time
	Temp     float64 // °C
	Precip   float64 // mm, rain and snow as water
	Snowfall float64 // cm
	Code     int
	Day      bool
}

// Day is the weather on one day.
type Day struct {
	Date     time.Time
	Code     int
	Max, Min float64 // °C
	Precip   float64 // mm
	Snowfall float64 // cm
	Chance   int     // of precipitation, percent
	Sunrise  time.Time
	Sunset   time.Time
}

// Forecast is the weather at a Place, as Open-Meteo forecast it.
type Forecast struct {
	Place     Place
	Elevation float64 // metres the forecast is for
	Now       Now
	Hours     []Hour // from the current hour on
	Days      []Day  // from today on
}

// URL is Open-Meteo's forecast API.
var URL = "https://api.open-meteo.com/v1/forecast"

// Fetch gets the Forecast for p.
func Fetch(ctx context.Context, client *http.Client, p Place) (*Forecast, error) {
	q := url.Values{
		"latitude":      {strconv.FormatFloat(p.Lat, 'f', 4, 64)},
		"longitude":     {strconv.FormatFloat(p.Lon, 'f', 4, 64)},
		"current":       {"temperature_2m,apparent_temperature,weather_code,is_day,wind_speed_10m,wind_direction_10m,wind_gusts_10m"},
		"hourly":        {"temperature_2m,precipitation,snowfall,snow_depth,freezing_level_height,weather_code,is_day"},
		"daily":         {"weather_code,temperature_2m_max,temperature_2m_min,precipitation_sum,snowfall_sum,precipitation_probability_max,sunrise,sunset"},
		"forecast_days": {"7"},
		"timezone":      {"auto"},
	}
	if p.Elevation != 0 {
		q.Set("elevation", strconv.FormatFloat(p.Elevation, 'f', 0, 64))
	}
	var raw response
	if err := getJSON(ctx, client, URL+"?"+q.Encode(), &raw); err != nil {
		return nil, err
	}
	f, err := raw.forecast()
	if err != nil {
		return nil, fmt.Errorf("open-meteo's answer: %w", err)
	}
	f.Place = p
	return f, nil
}

// response is what Open-Meteo answers.
type response struct {
	Elevation float64 `json:"elevation"`
	Offset    int     `json:"utc_offset_seconds"`
	Zone      string  `json:"timezone_abbreviation"`
	Current   struct {
		Time     string  `json:"time"`
		Temp     float64 `json:"temperature_2m"`
		Feels    float64 `json:"apparent_temperature"`
		Code     int     `json:"weather_code"`
		Day      int     `json:"is_day"`
		Wind     float64 `json:"wind_speed_10m"`
		WindFrom float64 `json:"wind_direction_10m"`
		Gusts    float64 `json:"wind_gusts_10m"`
	} `json:"current"`
	Hourly struct {
		Time      []string   `json:"time"`
		Temp      []*float64 `json:"temperature_2m"`
		Precip    []*float64 `json:"precipitation"`
		Snowfall  []*float64 `json:"snowfall"`
		SnowDepth []*float64 `json:"snow_depth"`
		Freezing  []*float64 `json:"freezing_level_height"`
		Code      []*float64 `json:"weather_code"`
		Day       []*float64 `json:"is_day"`
	} `json:"hourly"`
	Daily struct {
		Time     []string   `json:"time"`
		Code     []*float64 `json:"weather_code"`
		Max      []*float64 `json:"temperature_2m_max"`
		Min      []*float64 `json:"temperature_2m_min"`
		Precip   []*float64 `json:"precipitation_sum"`
		Snowfall []*float64 `json:"snowfall_sum"`
		Chance   []*float64 `json:"precipitation_probability_max"`
		Sunrise  []string   `json:"sunrise"`
		Sunset   []string   `json:"sunset"`
	} `json:"daily"`
}

// at is the value at i, NaN where the model has none.
func at(v []*float64, i int) float64 {
	if i >= len(v) || v[i] == nil {
		return math.NaN()
	}
	return *v[i]
}

// zero is the value at i, 0 where the model has none.
func zero(v []*float64, i int) float64 {
	if x := at(v, i); !math.IsNaN(x) {
		return x
	}
	return 0
}

func (r *response) forecast() (*Forecast, error) {
	loc := time.FixedZone(r.Zone, r.Offset)
	parse := func(s string) (time.Time, error) {
		for _, layout := range []string{"2006-01-02T15:04", "2006-01-02"} {
			if t, err := time.ParseInLocation(layout, s, loc); err == nil {
				return t, nil
			}
		}
		return time.Time{}, fmt.Errorf("bad time %q", s)
	}
	now, err := parse(r.Current.Time)
	if err != nil {
		return nil, err
	}
	f := &Forecast{Elevation: r.Elevation, Now: Now{
		Time: now, Temp: r.Current.Temp, Feels: r.Current.Feels, Code: r.Current.Code,
		Day: r.Current.Day == 1, Wind: r.Current.Wind, Gusts: r.Current.Gusts, WindFrom: r.Current.WindFrom,
	}}

	h := &r.Hourly
	hourNow := now.Truncate(time.Hour)
	for i, s := range h.Time {
		t, err := parse(s)
		if err != nil {
			return nil, err
		}
		if t.Before(hourNow) {
			continue
		}
		if t.Equal(hourNow) {
			f.Now.SnowDepth = zero(h.SnowDepth, i) * 100
			f.Now.Freezing = at(h.Freezing, i)
		}
		temp := at(h.Temp, i)
		if math.IsNaN(temp) {
			break // the model's forecast ends here
		}
		f.Hours = append(f.Hours, Hour{
			Time: t, Temp: temp, Precip: zero(h.Precip, i), Snowfall: zero(h.Snowfall, i),
			Code: int(zero(h.Code, i)), Day: zero(h.Day, i) == 1,
		})
	}

	d := &r.Daily
	for i, s := range d.Time {
		date, err := parse(s)
		if err != nil {
			return nil, err
		}
		day := Day{
			Date: date, Code: int(zero(d.Code, i)), Max: at(d.Max, i), Min: at(d.Min, i),
			Precip: zero(d.Precip, i), Snowfall: zero(d.Snowfall, i), Chance: int(zero(d.Chance, i)),
		}
		if math.IsNaN(day.Max) || math.IsNaN(day.Min) {
			break
		}
		if i < len(d.Sunrise) {
			day.Sunrise, _ = parse(d.Sunrise[i])
		}
		if i < len(d.Sunset) {
			day.Sunset, _ = parse(d.Sunset[i])
		}
		f.Days = append(f.Days, day)
	}
	if len(f.Hours) < 2 || len(f.Days) == 0 {
		return nil, errors.New("no forecast in the answer")
	}
	return f, nil
}
