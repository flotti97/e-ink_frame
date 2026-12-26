package radar

import (
	"bytes"
	"compress/gzip"
	_ "embed"
	"encoding/binary"
	"errors"
	"io"
	"sync"
)

// basemapGz is the map under the Radar: oceans, lakes, borders and towns
// from Natural Earth (public domain), made by cmd/basemap.
//
//go:embed basemap.bin.gz
var basemapGz []byte

// Layers of the base map, as cmd/basemap writes them.
const (
	layerOcean     = 1
	layerLakes     = 2
	layerCountries = 3
	layerStates    = 4
	layerPlaces    = 5
)

var (
	basemapOnce sync.Once
	basemapData []byte
	basemapErr  error
)

func basemap() ([]byte, error) {
	basemapOnce.Do(func() {
		zr, err := gzip.NewReader(bytes.NewReader(basemapGz))
		if err != nil {
			basemapErr = err
			return
		}
		basemapData, basemapErr = io.ReadAll(zr)
	})
	return basemapData, basemapErr
}

// lonLat is a position in degrees.
type lonLat struct{ Lon, Lat float64 }

// box is an area in degrees: west, south, east, north.
type box struct{ W, S, E, N float64 }

func (b box) meets(o box) bool { return b.W <= o.E && o.W <= b.E && b.S <= o.N && o.S <= b.N }

// town is a populated place of the base map.
type town struct {
	Name string
	At   lonLat
	Rank int // 0 most important
}

var errCorrupt = errors.New("base map corrupt")

// mapReader walks the base map.
type mapReader struct {
	b   []byte
	err error
	per float64 // stored units per degree
}

func (r *mapReader) u() uint64 {
	v, n := binary.Uvarint(r.b)
	if n <= 0 {
		r.err, r.b = errCorrupt, nil
		return 0
	}
	r.b = r.b[n:]
	return v
}

func (r *mapReader) s() int64 {
	v, n := binary.Varint(r.b)
	if n <= 0 {
		r.err, r.b = errCorrupt, nil
		return 0
	}
	r.b = r.b[n:]
	return v
}

func (r *mapReader) byte() byte {
	if len(r.b) == 0 {
		r.err = errCorrupt
		return 0
	}
	c := r.b[0]
	r.b = r.b[1:]
	return c
}

// walk reads the base map, calling ring for every line or polygon ring
// that meets view, and town for every town in it, most important first.
// Polygon rings wind one way for outlines and the other for holes.
func walk(view box, ring func(layer int, pts []lonLat), place func(town)) error {
	data, err := basemap()
	if err != nil {
		return err
	}
	const magic = "EIMAP1\n"
	if !bytes.HasPrefix(data, []byte(magic)) {
		return errCorrupt
	}
	r := &mapReader{b: data[len(magic):]}
	r.per = float64(r.u())
	if r.per == 0 {
		return errCorrupt
	}
	var pts []lonLat
	for len(r.b) > 0 && r.err == nil {
		layer := int(r.byte())
		n := int(r.u())
		if layer == layerPlaces {
			for range n {
				l := int(r.u())
				if l > len(r.b) {
					return errCorrupt
				}
				name := string(r.b[:l])
				r.b = r.b[l:]
				at := lonLat{float64(r.s()) / r.per, float64(r.s()) / r.per}
				rank := int(r.byte())
				r.u() // population
				if place != nil && view.meets(box{at.Lon, at.Lat, at.Lon, at.Lat}) {
					place(town{name, at, rank})
				}
			}
			continue
		}
		for range n {
			np := int(r.u())
			w, s := float64(r.s()), float64(r.s())
			e, nn := w+float64(r.s()), s+float64(r.s())
			b := box{w / r.per, s / r.per, e / r.per, nn / r.per}
			want := ring != nil && view.meets(b)
			pts = pts[:0]
			var x, y int64
			for range np {
				x += r.s()
				y += r.s()
				if want {
					pts = append(pts, lonLat{float64(x) / r.per, float64(y) / r.per})
				}
			}
			if want && r.err == nil {
				ring(layer, pts)
			}
		}
	}
	return r.err
}
