package forecast

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Place is where the Forecast and the Radar are for.
type Place struct {
	Name      string  `json:"name"`
	Region    string  `json:"region,omitempty"` // such as "Salzburg, Austria"
	Lat       float64 `json:"lat"`
	Lon       float64 `json:"lon"`
	Elevation float64 `json:"elevation,omitempty"` // metres the Forecast is for; 0 means the ground there
}

// Label is the Place's name and region.
func (p Place) Label() string {
	if p.Region == "" {
		return p.Name
	}
	return p.Name + ", " + p.Region
}

// IsZero reports whether no Place is set.
func (p Place) IsZero() bool { return p == Place{} }

// Validate reports a Place the Forecast can't be fetched for.
func (p Place) Validate() error {
	switch {
	case strings.TrimSpace(p.Name) == "":
		return errors.New("place has no name")
	case p.Lat < -85 || p.Lat > 85:
		return fmt.Errorf("latitude %.4f out of range (-85..85)", p.Lat)
	case p.Lon < -180 || p.Lon > 180:
		return fmt.Errorf("longitude %.4f out of range (-180..180)", p.Lon)
	case p.Elevation < -500 || p.Elevation > 9000:
		return fmt.Errorf("elevation %.0f m out of range (-500..9000)", p.Elevation)
	}
	return nil
}

// ErrNoSuchPlace is returned when Search finds nothing by that name.
var ErrNoSuchPlace = errors.New("no place by that name")

// GeocodeURL is Open-Meteo's place search.
var GeocodeURL = "https://geocoding-api.open-meteo.com/v1/search"

// Search finds the Place by this name, the most populous if there are
// several, with Open-Meteo's geocoding. A name like "47.39, 12.64" is taken
// as latitude and longitude and isn't looked up.
func Search(ctx context.Context, client *http.Client, name string) (Place, error) {
	name = strings.Join(strings.Fields(name), " ")
	if p, ok := coordinates(name); ok {
		return p, nil
	}
	if name == "" {
		return Place{}, ErrNoSuchPlace
	}
	q := url.Values{"name": {name}, "count": {"1"}, "language": {"en"}, "format": {"json"}}
	var body struct {
		Results []struct {
			Name      string  `json:"name"`
			Latitude  float64 `json:"latitude"`
			Longitude float64 `json:"longitude"`
			Elevation float64 `json:"elevation"`
			Country   string  `json:"country"`
			Admin1    string  `json:"admin1"`
		} `json:"results"`
	}
	if err := getJSON(ctx, client, GeocodeURL+"?"+q.Encode(), &body); err != nil {
		return Place{}, fmt.Errorf("looking up %q: %w", name, err)
	}
	if len(body.Results) == 0 {
		return Place{}, fmt.Errorf("%q: %w", name, ErrNoSuchPlace)
	}
	r := body.Results[0]
	var region []string
	for _, s := range []string{r.Admin1, r.Country} {
		if s != "" && s != r.Name {
			region = append(region, s)
		}
	}
	return Place{Name: r.Name, Region: strings.Join(region, ", "), Lat: r.Latitude, Lon: r.Longitude, Elevation: r.Elevation}, nil
}

// coordinates reads "lat, lon".
func coordinates(s string) (Place, bool) {
	a, b, ok := strings.Cut(s, ",")
	if !ok {
		return Place{}, false
	}
	lat, err1 := strconv.ParseFloat(strings.TrimSpace(a), 64)
	lon, err2 := strconv.ParseFloat(strings.TrimSpace(b), 64)
	if err1 != nil || err2 != nil {
		return Place{}, false
	}
	return Place{Name: fmt.Sprintf("%.4f, %.4f", lat, lon), Lat: lat, Lon: lon}, true
}

const userAgent = "e-ink_frame/1 (github.com/flotti97/e-ink_frame)"

func getJSON(ctx context.Context, client *http.Client, url string, v any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", userAgent)
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		var e struct {
			Reason string `json:"reason"`
		}
		json.NewDecoder(res.Body).Decode(&e)
		if e.Reason != "" {
			return fmt.Errorf("open-meteo answered %s: %s", res.Status, e.Reason)
		}
		return fmt.Errorf("open-meteo answered %s", res.Status)
	}
	return json.NewDecoder(res.Body).Decode(v)
}
