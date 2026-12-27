// Package web serves the upload page: a gallery of the stored Images with an
// upload form, and on each Image a "show now" and a delete button, the Slide
// on the panel highlighted, and a settings button to its own page, where its
// tag Style is set. The time between Slides and the Clock's, Dashboard's,
// Interludes' and Tags' settings have a page of their own.
package web

import (
	"bytes"
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"log"
	"mime/multipart"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/flotti97/e-ink_frame/dashboard"
	"github.com/flotti97/e-ink_frame/forecast"
	"github.com/flotti97/e-ink_frame/geotag"
	"github.com/flotti97/e-ink_frame/interlude"
	"github.com/flotti97/e-ink_frame/library"
	"github.com/flotti97/e-ink_frame/slideshow"
	"github.com/flotti97/e-ink_frame/tag"
)

// maxUpload caps one upload request. Phone photos are a few MB each.
const maxUpload = 200 << 20

// pages holds the gallery and settings pages, which share layout.html.
//
//go:embed *.html
var pages embed.FS

// static holds the icons, the web app manifest and the service worker that
// make the page an app a phone can install and share Images to, the page's
// script for rendering Slides in the browser, and the WASM build of the slide
// package it runs, which go generate puts there.
// Without the WASM build the page leaves rendering to the Frame.
//
//go:generate sh -c "GOOS=js GOARCH=wasm go build -trimpath -ldflags=-s -o static/slide.wasm ../cmd/slidewasm && cp \"$(go env GOROOT)/lib/wasm/wasm_exec.js\" static/"
//go:embed static
var static embed.FS

var page = template.Must(template.New("page").Funcs(template.FuncMap{
	// label turns a tag position like "top-left" into "Top left".
	"label": func(pos string) string {
		pos = strings.ReplaceAll(pos, "-", " ")
		return strings.ToUpper(pos[:1]) + pos[1:]
	},
}).ParseFS(pages, "*.html"))

// Slideshow is the running Slideshow the page controls.
type Slideshow interface {
	ShowNow(id string) error
	Current() string
	SlideInterval() time.Duration
	SetSlideInterval(d time.Duration) error
	ClockSettings() slideshow.ClockSettings
	SetClock(c slideshow.ClockSettings) error
	Retag(id string) error
	TagSettings() tag.Settings
	SetTag(t tag.Settings) error
	DashboardSettings() dashboard.Settings
	SetDashboard(d dashboard.Settings) error
	InterludeSettings() interlude.Settings
	SetInterludes(set interlude.Settings) error
	ShowInterlude(k interlude.Kind) error
}

// Locate names the place at a GPS position, such as geotag.Nominatim.Locate.
type Locate func(ctx context.Context, lat, lon float64) (string, error)

// Search finds a place by name, such as forecast.Search.
type Search func(ctx context.Context, name string) (forecast.Place, error)

type server struct {
	lib     *library.Library
	show    Slideshow
	locate  Locate
	search  Search
	tagging atomic.Bool // a run of tagAll is going
}

// New returns the handler for the upload page. Images are tagged with the
// place locate names for their GPS position; the Interludes' place is found
// by name with search.
func New(lib *library.Library, show Slideshow, locate Locate, search Search) http.Handler {
	s := &server{lib: lib, show: show, locate: locate, search: search}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", s.gallery)
	mux.HandleFunc("GET /settings", s.settings)
	mux.HandleFunc("GET /images/{id}", s.image)
	mux.HandleFunc("POST /upload", s.upload)
	mux.HandleFunc("POST /share", s.upload) // from a phone's share sheet, when the service worker didn't take it
	mux.HandleFunc("POST /delete/{id}", s.delete)
	mux.HandleFunc("POST /show/{id}", s.showNow)
	mux.HandleFunc("POST /interval", s.setInterval)
	mux.HandleFunc("POST /clock", s.setClock)
	mux.HandleFunc("POST /location/{id}", s.setLocation)
	mux.HandleFunc("POST /tag-style/{id}", s.setTagStyle)
	mux.HandleFunc("POST /tags", s.setTags)
	mux.HandleFunc("POST /dashboard", s.setDashboard)
	mux.HandleFunc("POST /dashboard/{state}", s.switchDashboard)
	mux.HandleFunc("POST /interludes", s.setInterludes)
	mux.HandleFunc("POST /interludes/show/{kind}", s.showInterlude)
	mux.HandleFunc("POST /tags/auto", s.autoTagAll)
	mux.HandleFunc("GET /fonts/{file}", s.font)
	mux.HandleFunc("GET /slides/{file}", s.slide)
	mux.HandleFunc("GET /sw.js", s.serviceWorker)
	mux.HandleFunc("GET /static/manifest.webmanifest", s.manifest)
	mux.Handle("GET /static/", http.FileServerFS(static))
	// There is no login, so refuse form posts that other websites make the
	// browser send to the Frame.
	return http.NewCrossOriginProtection().Handler(mux)
}

func (s *server) gallery(w http.ResponseWriter, r *http.Request) {
	s.render(w, http.StatusOK, nil)
}

func (s *server) settings(w http.ResponseWriter, r *http.Request) {
	s.renderSettings(w, http.StatusOK, nil)
}

func (s *server) image(w http.ResponseWriter, r *http.Request) {
	s.renderImage(w, r.PathValue("id"), http.StatusOK, nil)
}

// upload adds the posted Images. The page's script posts one file at a time
// and asks for JSON, so it can show progress and per-file errors without
// leaving the page; a plain form post gets the page back. The script also
// sends the Slide it rendered, if it could; a Slide that fails the check is
// rendered again here.
func (s *server) upload(w http.ResponseWriter, r *http.Request) {
	wantJSON := strings.Contains(r.Header.Get("Accept"), "application/json")
	fail := func(problems []string) {
		if wantJSON {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			json.NewEncoder(w).Encode(struct {
				Problems []string `json:"problems"`
			}{problems})
			return
		}
		s.render(w, http.StatusBadRequest, problems)
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxUpload)
	if err := r.ParseMultipartForm(8 << 20); err != nil { // the rest spills to disk; the Pi has 512 MB
		fail([]string{"Upload failed: " + err.Error()})
		return
	}
	defer r.MultipartForm.RemoveAll()

	files := r.MultipartForm.File["images"]
	if len(files) == 0 {
		fail([]string{"Choose at least one JPEG or PNG Image."})
		return
	}
	var problems []string
	for _, fh := range files {
		f, err := fh.Open()
		if err != nil {
			problems = append(problems, fmt.Sprintf("%s: %v", fh.Filename, err))
			continue
		}
		e, err := s.add(fh.Filename, f, r.MultipartForm.File["slide"], len(files))
		f.Close()
		if err != nil {
			problems = append(problems, err.Error())
			continue
		}
		if s.show.TagSettings().Auto && e.Location == "" {
			go s.autoTag(e)
		}
	}
	switch {
	case len(problems) > 0:
		fail(problems)
	case wantJSON:
		w.WriteHeader(http.StatusNoContent)
	default:
		http.Redirect(w, r, "/", http.StatusSeeOther)
	}
}

// add stores one Image, with the Slide the browser rendered for it if there
// is one; only a single-Image upload can carry one.
func (s *server) add(name string, f io.ReadSeeker, slides []*multipart.FileHeader, images int) (library.Entry, error) {
	if len(slides) == 1 && images == 1 {
		e, err := s.addRendered(name, f, slides[0])
		if err == nil {
			return e, nil
		}
		log.Printf("web: rendering %s here, the browser's Slide won't do: %v", name, err)
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			return library.Entry{}, fmt.Errorf("%s: %w", name, err)
		}
	}
	return s.lib.Add(name, f)
}

func (s *server) addRendered(name string, f io.Reader, fh *multipart.FileHeader) (library.Entry, error) {
	sf, err := fh.Open()
	if err != nil {
		return library.Entry{}, err
	}
	defer sf.Close()
	png, err := io.ReadAll(sf)
	if err != nil {
		return library.Entry{}, err
	}
	return s.lib.AddRendered(name, f, png)
}

func (s *server) delete(w http.ResponseWriter, r *http.Request) {
	err := s.lib.Delete(r.PathValue("id"))
	switch {
	case errors.Is(err, library.ErrNotFound):
		s.render(w, http.StatusNotFound, []string{"That Image is already gone."})
	case err != nil:
		s.render(w, http.StatusInternalServerError, []string{"Delete failed: " + err.Error()})
	default:
		http.Redirect(w, r, "/", http.StatusSeeOther)
	}
}

func (s *server) showNow(w http.ResponseWriter, r *http.Request) {
	err := s.show.ShowNow(r.PathValue("id"))
	switch {
	case errors.Is(err, library.ErrNotFound):
		s.render(w, http.StatusNotFound, []string{"That Image is gone."})
	case err != nil:
		s.render(w, http.StatusInternalServerError, []string{"Show now failed: " + err.Error()})
	default:
		http.Redirect(w, r, "/", http.StatusSeeOther)
	}
}

func (s *server) setInterval(w http.ResponseWriter, r *http.Request) {
	mins, err := strconv.Atoi(r.FormValue("interval"))
	d := time.Duration(mins) * time.Minute
	if err != nil || d < slideshow.MinInterval || d > slideshow.MaxInterval {
		s.renderSettings(w, http.StatusBadRequest, []string{fmt.Sprintf("The time between Slides must be a whole number of minutes from %d to %d.",
			int(slideshow.MinInterval/time.Minute), int(slideshow.MaxInterval/time.Minute))})
		return
	}
	if err := s.show.SetSlideInterval(d); err != nil {
		s.renderSettings(w, http.StatusInternalServerError, []string{"Saving the time between Slides failed: " + err.Error()})
		return
	}
	http.Redirect(w, r, "/settings", http.StatusSeeOther)
}

func (s *server) setClock(w http.ResponseWriter, r *http.Request) {
	step, err := strconv.Atoi(r.FormValue("step"))
	if err != nil {
		s.renderSettings(w, http.StatusBadRequest, []string{"Step size must be a whole number of pixels."})
		return
	}
	c := slideshow.ClockSettings{On: r.FormValue("on") == "true", Step: step, Style: r.FormValue("style")}
	if err := c.Validate(); err != nil {
		s.renderSettings(w, http.StatusBadRequest, []string{"Clock settings not saved: " + err.Error()})
		return
	}
	if err := s.show.SetClock(c); err != nil {
		s.renderSettings(w, http.StatusInternalServerError, []string{"Saving the clock settings failed: " + err.Error()})
		return
	}
	http.Redirect(w, r, "/settings", http.StatusSeeOther)
}

// maxLocation caps a location's length in characters, so it fits on the Slide.
const maxLocation = 40

func (s *server) setLocation(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	loc := strings.Join(strings.Fields(r.FormValue("location")), " ")
	if n := len([]rune(loc)); n > maxLocation {
		s.render(w, http.StatusBadRequest, []string{fmt.Sprintf("Location is %d characters, keep it to %d.", n, maxLocation)})
		return
	}
	err := s.lib.SetLocation(id, loc)
	switch {
	case errors.Is(err, library.ErrNotFound):
		s.render(w, http.StatusNotFound, []string{"That Image is gone."})
		return
	case err != nil:
		s.render(w, http.StatusInternalServerError, []string{"Saving the location failed: " + err.Error()})
		return
	}
	go s.retag(id)
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// setTagStyle gives one Image a tag Style of its own, or, unless "own" is
// posted, puts it back on the Frame's tag settings.
func (s *server) setTagStyle(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var style *tag.Style
	if r.FormValue("own") == "true" {
		st, err := tagStyle(r)
		if err != nil {
			s.renderImage(w, id, http.StatusBadRequest, []string{"Tag style not saved: " + err.Error()})
			return
		}
		style = &st
	}
	err := s.lib.SetTagStyle(id, style)
	switch {
	case errors.Is(err, library.ErrNotFound):
		s.render(w, http.StatusNotFound, []string{"That Image is gone."})
		return
	case err != nil:
		s.renderImage(w, id, http.StatusInternalServerError, []string{"Saving the tag style failed: " + err.Error()})
		return
	}
	go s.retag(id)
	http.Redirect(w, r, "/images/"+id, http.StatusSeeOther)
}

// retag shows the Slide with this ID again if it is on the panel. It waits
// for a Refresh, so it runs in the background.
func (s *server) retag(id string) {
	if err := s.show.Retag(id); err != nil {
		log.Printf("web: retagging %s: %v", id, err)
	}
}

func (s *server) setDashboard(w http.ResponseWriter, r *http.Request) {
	mins, err := strconv.Atoi(r.FormValue("interval"))
	if err != nil {
		s.renderSettings(w, http.StatusBadRequest, []string{"Dashboard interval must be a whole number of minutes."})
		return
	}
	d := dashboard.Settings{
		On: r.FormValue("on") == "true", URL: strings.TrimSpace(r.FormValue("url")),
		Interval: time.Duration(mins) * time.Minute,
	}
	if err := d.Validate(); err != nil {
		s.renderSettings(w, http.StatusBadRequest, []string{"Dashboard settings not saved: " + err.Error()})
		return
	}
	if err := s.show.SetDashboard(d); err != nil {
		s.renderSettings(w, http.StatusInternalServerError, []string{"Saving the dashboard settings failed: " + err.Error()})
		return
	}
	http.Redirect(w, r, "/settings", http.StatusSeeOther)
}

// switchDashboard turns the Dashboard "on" or "off", keeping its other
// settings, for automations such as a Home Assistant rest_command.
func (s *server) switchDashboard(w http.ResponseWriter, r *http.Request) {
	d := s.show.DashboardSettings()
	switch r.PathValue("state") {
	case "on":
		d.On = true
	case "off":
		d.On = false
	default:
		http.Error(w, "want /dashboard/on or /dashboard/off", http.StatusNotFound)
		return
	}
	if err := s.show.SetDashboard(d); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// setInterludes saves which Interludes are shown, how often and for where.
// A place typed anew is looked up by name; the elevation typed counts only
// for the place already set, as a new one comes with its own.
func (s *server) setInterludes(w http.ResponseWriter, r *http.Request) {
	every, err := strconv.Atoi(r.FormValue("every"))
	if err != nil {
		s.renderSettings(w, http.StatusBadRequest, []string{"The number of Slides between Interludes must be a whole number."})
		return
	}
	cur := s.show.InterludeSettings()
	set := interlude.Settings{Forecast: r.FormValue("forecast") == "true", Radar: r.FormValue("radar") == "true", Every: every, Place: cur.Place}
	name := strings.Join(strings.Fields(r.FormValue("place")), " ")
	switch {
	case name == "":
		set.Place = forecast.Place{}
	case name != cur.Place.Label():
		ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
		defer cancel()
		p, err := s.search(ctx, name)
		if err != nil {
			s.renderSettings(w, http.StatusBadRequest, []string{"Weather settings not saved: " + err.Error()})
			return
		}
		set.Place = p
	default:
		if e := strings.TrimSpace(r.FormValue("elevation")); e != "" {
			m, err := strconv.ParseFloat(e, 64)
			if err != nil {
				s.renderSettings(w, http.StatusBadRequest, []string{"The elevation must be a number of metres."})
				return
			}
			set.Place.Elevation = m
		}
	}
	if err := set.Validate(); err != nil {
		s.renderSettings(w, http.StatusBadRequest, []string{"Weather settings not saved: " + err.Error()})
		return
	}
	if err := s.show.SetInterludes(set); err != nil {
		s.renderSettings(w, http.StatusInternalServerError, []string{"Saving the weather settings failed: " + err.Error()})
		return
	}
	http.Redirect(w, r, "/settings", http.StatusSeeOther)
}

// showInterlude puts the Forecast or the Radar on the panel straight away.
// It waits for the fetch and the Refresh, so a failure shows on the page.
func (s *server) showInterlude(w http.ResponseWriter, r *http.Request) {
	k := interlude.Kind(r.PathValue("kind"))
	if !slices.Contains(interlude.Kinds, k) {
		http.NotFound(w, r)
		return
	}
	if err := s.show.ShowInterlude(k); err != nil {
		s.renderSettings(w, http.StatusBadGateway, []string{fmt.Sprintf("Showing the %s failed: %v", k, err)})
		return
	}
	http.Redirect(w, r, "/settings", http.StatusSeeOther)
}

// tagStyle reads a tag Style from the form fields position, font, size and
// padding.
func tagStyle(r *http.Request) (tag.Style, error) {
	size, err := strconv.Atoi(r.FormValue("size"))
	if err != nil {
		return tag.Style{}, errors.New("size must be a whole number of pixels")
	}
	pad, err := strconv.Atoi(r.FormValue("padding"))
	if err != nil {
		return tag.Style{}, errors.New("padding must be a whole number of pixels")
	}
	st := tag.Style{Position: r.FormValue("position"), Font: r.FormValue("font"), Size: size, Padding: pad}
	return st, st.Validate()
}

func (s *server) setTags(w http.ResponseWriter, r *http.Request) {
	st, err := tagStyle(r)
	if err != nil {
		s.renderSettings(w, http.StatusBadRequest, []string{"Tag settings not saved: " + err.Error()})
		return
	}
	t := tag.Settings{On: r.FormValue("on") == "true", Auto: r.FormValue("auto") == "true", Style: st}
	if err := s.show.SetTag(t); err != nil {
		s.renderSettings(w, http.StatusInternalServerError, []string{"Saving the tag settings failed: " + err.Error()})
		return
	}
	if cur := s.show.Current(); cur != "" {
		go s.retag(cur)
	}
	http.Redirect(w, r, "/settings", http.StatusSeeOther)
}

// autoTagAll tags every untagged Image that has a GPS position, in the
// background, one at a time.
func (s *server) autoTagAll(w http.ResponseWriter, r *http.Request) {
	entries, err := s.lib.List()
	if err != nil {
		s.renderSettings(w, http.StatusInternalServerError, []string{"Could not list Images: " + err.Error()})
		return
	}
	if s.tagging.CompareAndSwap(false, true) {
		go func() {
			defer s.tagging.Store(false)
			for _, e := range entries {
				if e.Location == "" {
					s.autoTag(e)
				}
			}
		}()
	}
	http.Redirect(w, r, "/settings", http.StatusSeeOther)
}

// autoTag sets the location of e to the place its GPS position names, if it
// has one.
func (s *server) autoTag(e library.Entry) {
	data, err := os.ReadFile(s.lib.ImagePath(e))
	if err != nil {
		log.Printf("web: auto tag %s: %v", e.Name, err)
		return
	}
	lat, lon, ok := geotag.GPS(data)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	place, err := s.locate(ctx, lat, lon)
	if err != nil {
		log.Printf("web: auto tag %s at %.4f,%.4f: %v", e.Name, lat, lon, err)
		return
	}
	if len([]rune(place)) > maxLocation {
		place = string([]rune(place)[:maxLocation])
	}
	if err := s.lib.SetLocation(e.ID, place); err != nil {
		log.Printf("web: auto tag %s: %v", e.Name, err)
		return
	}
	log.Printf("web: tagged %s %q", e.Name, place)
	s.retag(e.ID)
}

// font serves a tag Font, so the page can show what it looks like.
func (s *server) font(w http.ResponseWriter, r *http.Request) {
	key, _ := strings.CutSuffix(r.PathValue("file"), ".ttf")
	for _, f := range tag.Fonts {
		if f.Key == key {
			w.Header().Set("Content-Type", "font/ttf")
			w.Header().Set("Cache-Control", "max-age=86400")
			http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(f.TTF()))
			return
		}
	}
	http.NotFound(w, r)
}

// serviceWorker serves sw.js from the root, as a service worker only sees
// requests below its own path.
func (s *server) serviceWorker(w http.ResponseWriter, r *http.Request) {
	http.ServeFileFS(w, r, static, "static/sw.js")
}

// manifest serves the web app manifest, whose type Go doesn't know.
func (s *server) manifest(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/manifest+json")
	http.ServeFileFS(w, r, static, "static/manifest.webmanifest")
}

func (s *server) slide(w http.ResponseWriter, r *http.Request) {
	id, ok := strings.CutSuffix(r.PathValue("file"), ".png")
	entries, err := s.lib.List()
	if !ok || err != nil || !slices.ContainsFunc(entries, func(e library.Entry) bool { return e.ID == id }) {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "no-cache") // revalidate; a Slide may be re-rendered under the same ID
	http.ServeFile(w, r, s.lib.SlidePath(id))
}

// render writes the whole gallery page, with any errors shown above the
// gallery, so the page stays usable whatever went wrong.
func (s *server) render(w http.ResponseWriter, status int, problems []string) {
	entries, err := s.lib.List()
	if err != nil {
		problems = append(problems, "Could not list Images: "+err.Error())
	}
	slices.Reverse(entries) // newest first
	s.write(w, "gallery.html", "Slideshow", status, problems, entries, nil)
}

// renderImage writes the settings page of the Image with this ID, with any
// errors shown above them; a missing Image gets the gallery instead.
func (s *server) renderImage(w http.ResponseWriter, id string, status int, problems []string) {
	entries, err := s.lib.List()
	if err != nil {
		s.render(w, http.StatusInternalServerError, append(problems, "Could not list Images: "+err.Error()))
		return
	}
	i := slices.IndexFunc(entries, func(e library.Entry) bool { return e.ID == id })
	if i < 0 {
		s.render(w, http.StatusNotFound, []string{"That Image is gone."})
		return
	}
	s.write(w, "image.html", entries[i].Name, status, problems, nil, &entries[i])
}

// renderSettings writes the whole settings page, with any errors shown above
// the settings.
func (s *server) renderSettings(w http.ResponseWriter, status int, problems []string) {
	s.write(w, "settings.html", "Settings", status, problems, nil, nil)
}

func (s *server) write(w http.ResponseWriter, name, title string, status int, problems []string, entries []library.Entry, image *library.Entry) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	if err := page.ExecuteTemplate(w, name, struct {
		Title     string
		Problems  []string
		SlideMins int
		MinMins   int
		MaxMins   int
		Entries   []library.Entry
		Image     *library.Entry // on an Image's own page
		Current   string
		Clock     slideshow.ClockSettings
		MinStep   int
		MaxStep   int
		MaxLoc    int
		Tag       tag.Settings
		Fonts     []tag.Font
		Pos       []string
		MinSize   int
		MaxSize   int
		MinPad    int
		MaxPad    int
		Tagging   bool
		Dash      dashboard.Settings
		DashMins  int
		Inter     interlude.Settings
		MinEvery  int
		MaxEvery  int
	}{title, problems, int(s.show.SlideInterval() / time.Minute), int(slideshow.MinInterval / time.Minute), int(slideshow.MaxInterval / time.Minute), entries, image, s.show.Current(), s.show.ClockSettings(), slideshow.MinClockStep, slideshow.MaxClockStep, maxLocation,
		s.show.TagSettings(), tag.Fonts, tag.Positions, tag.MinSize, tag.MaxSize, tag.MinPadding, tag.MaxPadding, s.tagging.Load(),
		s.show.DashboardSettings(), int(s.show.DashboardSettings().Interval / time.Minute),
		s.show.InterludeSettings(), interlude.MinEvery, interlude.MaxEvery}); err != nil {
		log.Printf("web: rendering page: %v", err)
	}
}
