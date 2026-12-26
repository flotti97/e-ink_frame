// Command interlude draws an Interlude, the Forecast or the Radar, for a
// place and writes it as the PNG the panel would show, to try them out on a
// PC or time them on the Pi.
//
//	interlude -lat 47.80 -lon 13.04 -name Salzburg forecast forecast.png
//	interlude -place Hallstatt radar radar.png
package main

import (
	"bytes"
	"context"
	"flag"
	"fmt"
	"image/png"
	"log"
	"os"
	"time"

	"github.com/flotti97/e-ink_frame/forecast"
	"github.com/flotti97/e-ink_frame/interlude"
	"github.com/flotti97/e-ink_frame/internal/atomicfile"
)

func main() {
	place := flag.String("place", "", "look the place up by name")
	lat := flag.Float64("lat", 0, "latitude, instead of -place")
	lon := flag.Float64("lon", 0, "longitude, instead of -place")
	name := flag.String("name", "", "the place's name, with -lat and -lon")
	elev := flag.Float64("elevation", 0, "height in metres the Forecast is for; 0 means the place's")
	flag.Usage = func() {
		fmt.Fprintln(os.Stderr, "usage: interlude [-place name | -lat deg -lon deg -name name] [-elevation m] forecast|radar out.png")
		flag.PrintDefaults()
	}
	flag.Parse()
	if flag.NArg() != 2 {
		flag.Usage()
		os.Exit(2)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	p := forecast.Place{Name: *name, Lat: *lat, Lon: *lon}
	if *place != "" {
		found, err := forecast.Search(ctx, nil, *place)
		if err != nil {
			log.Fatal(err)
		}
		p = found
		log.Printf("%s: %.4f, %.4f, %.0f m", p.Label(), p.Lat, p.Lon, p.Elevation)
	}
	if *elev != 0 {
		p.Elevation = *elev
	}
	set := interlude.Settings{Place: p, Every: 1}
	kind := interlude.Kind(flag.Arg(0))
	switch kind {
	case interlude.Forecast:
		set.Forecast = true
	case interlude.Radar:
		set.Radar = true
	default:
		flag.Usage()
		os.Exit(2)
	}
	start := time.Now()
	g, err := interlude.Draw(ctx, kind, set, time.Now())
	if err != nil {
		log.Fatal(err)
	}
	log.Printf("%s fetched and drawn in %s", kind, time.Since(start).Round(time.Millisecond))
	var b bytes.Buffer
	if err := png.Encode(&b, g); err != nil {
		log.Fatal(err)
	}
	if err := atomicfile.Write(flag.Arg(1), b.Bytes()); err != nil {
		log.Fatal(err)
	}
}
