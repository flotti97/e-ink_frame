// Command basemap turns Natural Earth GeoJSON files into the compact map the
// Radar is drawn on, radar/basemap.bin.gz.
//
//	basemap [-quantum 1e-3] [-tolerance 0.002] <dir with the GeoJSON files> <out.bin.gz>
//
// The directory holds these files from
// https://github.com/nvkelso/natural-earth-vector/tree/master/geojson
// (public domain):
//
//	ne_10m_ocean.geojson
//	ne_10m_lakes.geojson
//	ne_10m_admin_0_boundary_lines_land.geojson
//	ne_10m_admin_1_states_provinces_lines.geojson
//	ne_10m_populated_places_simple.geojson
//
// Lines are simplified to well under a pixel at the Radar's scale and
// written as varint deltas; the format is read by radar.eachRing.
package main

import (
	"bufio"
	"compress/gzip"
	"encoding/binary"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"math"
	"os"
	"path/filepath"
	"sort"
)

// Layer kinds, as radar reads them.
const (
	ocean     = 1
	lakes     = 2
	countries = 3
	states    = 4
	places    = 5
)

var (
	quantum   = flag.Float64("quantum", 1e-3, "degrees per stored unit; radar reads the value from the file")
	tolerance = flag.Float64("tolerance", 0.002, "simplification, degrees: about half a Radar pixel")
)

type geometry struct {
	Type        string          `json:"type"`
	Coordinates json.RawMessage `json:"coordinates"`
}

type feature struct {
	Properties map[string]any `json:"properties"`
	Geometry   *geometry      `json:"geometry"`
}

func main() {
	flag.Parse()
	if flag.NArg() != 2 {
		fmt.Fprintln(os.Stderr, "usage: basemap [-quantum deg] [-tolerance deg] <geojson dir> <out.bin.gz>")
		os.Exit(2)
	}
	dir := flag.Arg(0)
	f, err := os.Create(flag.Arg(1))
	if err != nil {
		log.Fatal(err)
	}
	zw, _ := gzip.NewWriterLevel(f, gzip.BestCompression)
	w := bufio.NewWriter(zw)
	w.WriteString("EIMAP1\n")
	putU(w, uint64(math.Round(1 / *quantum))) // units per degree

	all := func(map[string]any) bool { return true }
	for _, l := range []struct {
		kind byte
		file string
		area bool
		keep func(props map[string]any) bool
	}{
		{ocean, "ne_10m_ocean", true, all},
		{lakes, "ne_10m_lakes", true, all},
		{countries, "ne_10m_admin_0_boundary_lines_land", false, all},
		// States and regions, but not the finer divisions some countries
		// have, which would clutter the map.
		{states, "ne_10m_admin_1_states_provinces_lines", false, func(p map[string]any) bool {
			z, _ := p["MIN_ZOOM"].(float64)
			c, _ := p["FEATURECLA"].(string)
			return z <= 8 && (c == "Admin-1 boundary" || c == "Admin-1 region boundary")
		}},
	} {
		rings := readRings(filepath.Join(dir, l.file+".geojson"), l.area, l.keep)
		w.WriteByte(l.kind)
		putU(w, uint64(len(rings)))
		pts := 0
		for _, r := range rings {
			writeRing(w, r)
			pts += len(r)
		}
		log.Printf("%s: %d rings, %d points", l.file, len(rings), pts)
	}
	writePlaces(w, filepath.Join(dir, "ne_10m_populated_places_simple.geojson"))

	if err := w.Flush(); err != nil {
		log.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		log.Fatal(err)
	}
	if err := f.Close(); err != nil {
		log.Fatal(err)
	}
}

func readFeatures(path string) []feature {
	data, err := os.ReadFile(path)
	if err != nil {
		log.Fatal(err)
	}
	var fc struct {
		Features []feature `json:"features"`
	}
	if err := json.Unmarshal(data, &fc); err != nil {
		log.Fatalf("%s: %v", path, err)
	}
	return fc.Features
}

// readRings returns every line, or every polygon ring, of the features to
// keep, simplified and quantized. Polygon rings come out with outer rings
// wound one way and holes the other.
func readRings(path string, area bool, keep func(map[string]any) bool) [][][2]int64 {
	var out [][][2]int64
	for _, ft := range readFeatures(path) {
		if ft.Geometry == nil || !keep(ft.Properties) {
			continue
		}
		var lines [][][2]float64
		var holes []bool
		c := ft.Geometry.Coordinates
		switch ft.Geometry.Type {
		case "LineString":
			var l [][2]float64
			must(json.Unmarshal(c, &l))
			lines = append(lines, l)
		case "MultiLineString":
			must(json.Unmarshal(c, &lines))
		case "Polygon":
			var p [][][2]float64
			must(json.Unmarshal(c, &p))
			for i, r := range p {
				lines, holes = append(lines, r), append(holes, i > 0)
			}
		case "MultiPolygon":
			var mp [][][][2]float64
			must(json.Unmarshal(c, &mp))
			for _, p := range mp {
				for i, r := range p {
					lines, holes = append(lines, r), append(holes, i > 0)
				}
			}
		}
		for i, l := range lines {
			if area {
				l = l[:len(l)-1] // GeoJSON repeats the first point
			}
			q := quantize(simplify(l, *tolerance))
			if (area && len(q) < 3) || len(q) < 2 {
				continue
			}
			if area && (signedArea(q) < 0) != holes[i] {
				reverse(q)
			}
			out = append(out, q)
		}
	}
	return out
}

func writeRing(w *bufio.Writer, r [][2]int64) {
	minX, minY, maxX, maxY := r[0][0], r[0][1], r[0][0], r[0][1]
	for _, p := range r {
		minX, minY, maxX, maxY = min(minX, p[0]), min(minY, p[1]), max(maxX, p[0]), max(maxY, p[1])
	}
	putU(w, uint64(len(r)))
	putS(w, minX)
	putS(w, minY)
	putS(w, maxX-minX)
	putS(w, maxY-minY)
	var px, py int64
	for _, p := range r {
		putS(w, p[0]-px)
		putS(w, p[1]-py)
		px, py = p[0], p[1]
	}
}

func writePlaces(w *bufio.Writer, path string) {
	type place struct {
		name     string
		lon, lat float64
		rank     int
		pop      int64
	}
	var ps []place
	for _, ft := range readFeatures(path) {
		p := ft.Properties
		name, _ := p["name"].(string)
		lon, _ := p["longitude"].(float64)
		lat, _ := p["latitude"].(float64)
		rank, _ := p["scalerank"].(float64)
		pop, _ := p["pop_max"].(float64)
		if name != "" {
			ps = append(ps, place{name, lon, lat, int(rank), int64(pop)})
		}
	}
	// Most important first, so the Radar labels those before the rest.
	sort.SliceStable(ps, func(i, j int) bool {
		if ps[i].rank != ps[j].rank {
			return ps[i].rank < ps[j].rank
		}
		return ps[i].pop > ps[j].pop
	})
	w.WriteByte(places)
	putU(w, uint64(len(ps)))
	for _, p := range ps {
		putU(w, uint64(len(p.name)))
		w.WriteString(p.name)
		putS(w, int64(math.Round(p.lon / *quantum)))
		putS(w, int64(math.Round(p.lat / *quantum)))
		w.WriteByte(byte(p.rank))
		putU(w, uint64(p.pop))
	}
	log.Printf("places: %d", len(ps))
}

// simplify drops points that lie within tol of the line, by Douglas–Peucker.
func simplify(pts [][2]float64, tol float64) [][2]float64 {
	if len(pts) < 3 {
		return pts
	}
	keep := make([]bool, len(pts))
	keep[0], keep[len(pts)-1] = true, true
	var rec func(a, b int)
	rec = func(a, b int) {
		far, at := 0.0, -1
		for i := a + 1; i < b; i++ {
			if d := segDist(pts[i], pts[a], pts[b]); d > far {
				far, at = d, i
			}
		}
		if far > tol {
			keep[at] = true
			rec(a, at)
			rec(at, b)
		}
	}
	rec(0, len(pts)-1)
	var out [][2]float64
	for i, p := range pts {
		if keep[i] {
			out = append(out, p)
		}
	}
	return out
}

func segDist(p, a, b [2]float64) float64 {
	dx, dy := b[0]-a[0], b[1]-a[1]
	if dx == 0 && dy == 0 {
		return math.Hypot(p[0]-a[0], p[1]-a[1])
	}
	t := ((p[0]-a[0])*dx + (p[1]-a[1])*dy) / (dx*dx + dy*dy)
	t = max(0, min(1, t))
	return math.Hypot(p[0]-a[0]-t*dx, p[1]-a[1]-t*dy)
}

// quantize rounds to the stored units, dropping repeated points.
func quantize(pts [][2]float64) [][2]int64 {
	var out [][2]int64
	for _, p := range pts {
		q := [2]int64{int64(math.Round(p[0] / *quantum)), int64(math.Round(p[1] / *quantum))}
		if len(out) == 0 || out[len(out)-1] != q {
			out = append(out, q)
		}
	}
	return out
}

func signedArea(r [][2]int64) float64 {
	var s float64
	for i, a := range r {
		b := r[(i+1)%len(r)]
		s += float64(a[0])*float64(b[1]) - float64(b[0])*float64(a[1])
	}
	return s
}

func reverse(r [][2]int64) {
	for i, j := 0, len(r)-1; i < j; i, j = i+1, j-1 {
		r[i], r[j] = r[j], r[i]
	}
}

func putU(w *bufio.Writer, v uint64) {
	var b [binary.MaxVarintLen64]byte
	w.Write(b[:binary.PutUvarint(b[:], v)])
}

func putS(w *bufio.Writer, v int64) {
	var b [binary.MaxVarintLen64]byte
	w.Write(b[:binary.PutVarint(b[:], v)])
}

func must(err error) {
	if err != nil {
		log.Fatal(err)
	}
}
