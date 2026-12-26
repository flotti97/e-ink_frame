// Package slideshow runs the Slideshow: every interval it picks the next
// Slide from the Image library and shows it on the panel.
package slideshow

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"log"
	"math/rand/v2"
	"net/http"
	"os"
	"slices"
	"sync"
	"time"

	"github.com/flotti97/e-ink_frame/clock"
	"github.com/flotti97/e-ink_frame/dashboard"
	"github.com/flotti97/e-ink_frame/interlude"
	"github.com/flotti97/e-ink_frame/internal/atomicfile"
	"github.com/flotti97/e-ink_frame/it8951"
	"github.com/flotti97/e-ink_frame/library"
	"github.com/flotti97/e-ink_frame/tag"
)

// Panel shows Slides on the e-paper panel.
type Panel interface {
	// Show puts s up with one full Refresh.
	Show(s *image.Gray) error
	// Update refreshes only area r from s, which otherwise matches what is
	// on the panel, with mode m.
	Update(s *image.Gray, r image.Rectangle, m it8951.Mode) error
	// Sleep powers the panel down after Updates.
	Sleep() error
}

// FakePanel stands in for the e-paper panel on a PC by writing the Slide it
// is shown to a PNG file.
type FakePanel struct {
	Path string
}

// Show writes s to p.Path.
func (p FakePanel) Show(s *image.Gray) error {
	var b bytes.Buffer
	if err := png.Encode(&b, s); err != nil {
		return err
	}
	return atomicfile.Write(p.Path, b.Bytes())
}

// Update writes all of s to p.Path.
func (p FakePanel) Update(s *image.Gray, _ image.Rectangle, _ it8951.Mode) error {
	return p.Show(s)
}

// Sleep does nothing.
func (FakePanel) Sleep() error { return nil }

// Library is the part of library.Library the Slideshow uses.
type Library interface {
	List() ([]library.Entry, error)
	SlidePath(id string) string
}

// Slideshow shows the next Slide every Interval.
type Slideshow struct {
	Library   Library
	Panel     Panel
	Shuffle   *Shuffle
	StatePath string // where Shuffle is saved after every pick
	// Interval is the time between Slides. Set it before Run; afterwards
	// use SetSlideInterval.
	Interval time.Duration
	Rand     *rand.Rand
	Log      *log.Logger
	// Clock writes the time in words onto every Slide, stroke by stroke with
	// partial Refreshes, and rewrites it every five minutes. Set it before
	// Run; afterwards use SetClock.
	Clock ClockSettings
	// Tag is how locations are written on Slides. Set it before Run;
	// afterwards use SetTag.
	Tag tag.Settings
	// Dashboard, while on, is shown instead of Slides and fetched again
	// every Dashboard.Interval. Set it before Run; afterwards use
	// SetDashboard.
	Dashboard dashboard.Settings
	// Fetch gets the dashboard at url, fitted to the panel. Nil means
	// dashboard.Fetch.
	Fetch func(ctx context.Context, url string) (*image.Gray, error)
	// Interludes, while any is on, take the place of a Slide after every
	// Interludes.Every Slides. Set it before Run; afterwards use
	// SetInterludes.
	Interludes interlude.Settings
	// DrawInterlude fetches and draws an Interlude for the panel. Nil means
	// interlude.Draw.
	DrawInterlude func(ctx context.Context, k interlude.Kind, set interlude.Settings, now time.Time) (*image.Gray, error)
	// ConfigPath is the config file SetClock, SetTag, SetDashboard,
	// SetInterludes and SetSlideInterval save to; "" saves nothing.
	ConfigPath string

	// Now is the time the Clock shows. Nil means time.Now.
	Now func() time.Time

	// Wait blocks for d or until ctx is done. Nil means a real timer.
	Wait func(ctx context.Context, d time.Duration) error

	refresh  sync.Mutex  // one Refresh at a time; guards the fields below
	clean    *image.Gray // the Slide on the panel, without the Clock
	inked    bool        // the Clock is written on the panel
	dashes   int         // dashboards shown in a row
	schedule interlude.Schedule

	mu          sync.Mutex    // guards the fields below; never held during a Refresh
	onPanel     string        // ID of the Slide the panel shows
	manual      uint64        // counts ShowNow Refreshes
	restartWait func()        // cuts the running wait short
	clockSet    chan struct{} // tells runClock that SetClock was called
	switched    bool          // SetDashboard cut the running wait short
}

// Run shows the next Slide every Interval until ctx is done. Problems with a
// single Slide are logged and the Slideshow goes on. A ShowNow restarts the
// Interval.
//
// The panel keeps its picture without power, so after a restart the Slide
// that was current stays up for a full Interval; with the Clock on it is
// refreshed once to update the time. Only when there is none, or
// it has been deleted, is a Slide shown straight away.
func (s *Slideshow) Run(ctx context.Context) error {
	s.refresh.Lock()
	if s.DashboardSettings().On {
		if err := s.showDashboard(); err != nil {
			s.Log.Print(err)
		}
	} else if s.currentStillExists() {
		s.setOnPanel(s.Shuffle.Current)
		// The panel's clock went stale while the Frame was down. Partial
		// Refreshes can't fix it yet: the controller was reset and takes the
		// panel to be white, so the Slide goes up again with a full one.
		if s.clockActive() {
			if err := s.show(s.Shuffle.Current); err != nil {
				s.Log.Print(err)
			}
		}
	}
	s.refresh.Unlock()

	if s.Current() == "" && !s.DashboardSettings().On {
		if err := s.Step(); err != nil {
			s.Log.Print(err)
		}
	}
	s.mu.Lock()
	s.clockSet = make(chan struct{}, 1)
	s.mu.Unlock()
	go s.runClock(ctx)
	for {
		gen, err := s.wait(ctx)
		if err != nil {
			return err
		}
		if err := s.timedStep(gen); err != nil {
			s.Log.Print(err)
		}
	}
}

// runClock updates the Clock at every five-minute mark, and when it is
// turned on or off, until ctx is done.
func (s *Slideshow) runClock(ctx context.Context) {
	for {
		t := time.NewTimer(time.Until(clock.Next(s.now())))
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C:
		case <-s.clockSet:
			t.Stop()
		}
		if err := s.Tick(); err != nil {
			s.Log.Printf("updating clock: %v", err)
		}
	}
}

// ClockSettings returns how the Clock writes. It never waits for a Refresh.
func (s *Slideshow) ClockSettings() ClockSettings {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.Clock
}

// ClockOn reports whether the Clock is on. It never waits for a Refresh.
func (s *Slideshow) ClockOn() bool {
	return s.ClockSettings().On
}

// clockActive reports whether the Clock is written: it is on and the
// Dashboard isn't, which shows its own time.
func (s *Slideshow) clockActive() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.Clock.On && !s.Dashboard.On
}

// DashboardSettings returns whether and how the Dashboard is shown. It never
// waits for a Refresh.
func (s *Slideshow) DashboardSettings() dashboard.Settings {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.Dashboard
}

// SetDashboard switches between the Dashboard and the Slideshow and saves
// that to ConfigPath. The panel follows straight away, in the background.
func (s *Slideshow) SetDashboard(d dashboard.Settings) error {
	if err := d.Validate(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Dashboard = d
	s.switched = true
	if s.restartWait != nil {
		s.restartWait()
	}
	if s.ConfigPath == "" {
		return nil
	}
	return SaveDashboard(s.ConfigPath, d)
}

// InterludeSettings returns which Interludes are shown, how often and for
// where. It never waits for a Refresh.
func (s *Slideshow) InterludeSettings() interlude.Settings {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.Interludes
}

// SetInterludes changes which Interludes are shown, how often and for where,
// and saves that to ConfigPath. The next round of Interludes follows them.
func (s *Slideshow) SetInterludes(set interlude.Settings) error {
	if err := set.Validate(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Interludes = set
	if s.ConfigPath == "" {
		return nil
	}
	return SaveInterludes(s.ConfigPath, set)
}

// Limits of the time between Slides, as SetSlideInterval takes it.
const (
	MinInterval = time.Minute
	MaxInterval = 24 * time.Hour
)

// SlideInterval returns the time between Slides. It never waits for a Refresh.
func (s *Slideshow) SlideInterval() time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.Interval
}

// SetSlideInterval changes the time between Slides and saves it to
// ConfigPath. The Slide on the panel then stays up for the new Interval,
// counted from now.
func (s *Slideshow) SetSlideInterval(d time.Duration) error {
	if d < MinInterval || d > MaxInterval {
		return fmt.Errorf("interval %s out of range (%s..%s)", d, MinInterval, MaxInterval)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Interval = d
	if s.restartWait != nil && !s.Dashboard.On {
		s.restartWait()
	}
	if s.ConfigPath == "" {
		return nil
	}
	return SaveInterval(s.ConfigPath, d)
}

// SetClock changes how the Clock writes and saves that to ConfigPath. The
// panel follows shortly after, in the background, rewriting the time.
func (s *Slideshow) SetClock(c ClockSettings) error {
	if err := c.Validate(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Clock = c
	if s.clockSet != nil {
		select {
		case s.clockSet <- struct{}{}:
		default: // already pending
		}
	}
	if s.ConfigPath == "" {
		return nil
	}
	return SaveClock(s.ConfigPath, c)
}

// TagSettings returns how locations are written. It never waits for a Refresh.
func (s *Slideshow) TagSettings() tag.Settings {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.Tag
}

// SetTag changes how locations are written and saves that to ConfigPath. The
// panel follows with the next Slide, or with a Retag of the current one.
func (s *Slideshow) SetTag(t tag.Settings) error {
	if err := t.Validate(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Tag = t
	if s.ConfigPath == "" {
		return nil
	}
	return SaveTag(s.ConfigPath, t)
}

// Tick brings the Clock on the panel up to date: it rubs out the old time
// and, while the Clock is on, writes the current one.
func (s *Slideshow) Tick() error {
	s.refresh.Lock()
	defer s.refresh.Unlock()
	switch {
	case s.clockActive() && s.clean != nil:
		return s.write(s.inked)
	case s.clockActive() && s.Current() != "":
		// Turned on after a restart: the Slide must go up again first, as
		// the controller doesn't know what the panel shows.
		return s.show(s.Current())
	case !s.clockActive() && s.inked && s.clean != nil:
		return s.erase()
	}
	return nil
}

// erase puts the clean Slide back over the Clock, band and all.
func (s *Slideshow) erase() error {
	err := s.Panel.Update(s.clean, clock.Band(s.clean.Bounds()), it8951.ModeGL16)
	if serr := s.Panel.Sleep(); err == nil {
		err = serr
	}
	if err == nil {
		s.inked = false
	}
	return err
}

// write writes the time onto the clean Slide on the panel, one pen Step per
// fast Update, after first rubbing out the old time when erase is set. In
// chalk a black band goes up first, since A2 only changes black and white
// pixels. A final slow Update clears the fast Updates' ghosts.
func (s *Slideshow) write(erase bool) error {
	set := s.ClockSettings()
	sl := image.NewGray(s.clean.Bounds())
	copy(sl.Pix, s.clean.Pix)
	// The band covers the Clock in either style, so refreshing it rubs
	// out whatever was written before.
	band := clock.Band(sl.Bounds())
	ink, mode := clock.Ink(sl, clock.Area(sl.Bounds())), it8951.ModeDU
	if set.Style == StyleChalk {
		draw.Draw(sl, band, image.Black, image.Point{}, draw.Src)
		ink, mode, erase = color.Gray{0xFF}, it8951.ModeA2, true
	}
	s.inked = true
	err := func() error {
		if erase {
			if err := s.Panel.Update(sl, band, it8951.ModeGL16); err != nil {
				return err
			}
		}
		start := time.Now()
		steps := clock.Steps(s.now(), sl.Bounds(), float64(set.Step))
		for _, st := range steps {
			if err := s.Panel.Update(sl, st.Draw(sl, ink), mode); err != nil {
				return err
			}
		}
		s.Log.Printf("clock: wrote %q in %s, %d steps in %s", clock.Phrase(s.now()), set.Style, len(steps), time.Since(start).Round(time.Second))
		return s.Panel.Update(sl, band, it8951.ModeGL16)
	}()
	if serr := s.Panel.Sleep(); err == nil {
		err = serr
	}
	return err
}

func (s *Slideshow) now() time.Time {
	if s.Now == nil {
		return time.Now()
	}
	return s.Now()
}

// wait blocks for one Interval, starting over whenever ShowNow puts a Slide
// up in the meantime. It returns the ShowNow generation its last wait began
// in.
func (s *Slideshow) wait(ctx context.Context) (uint64, error) {
	wait := s.Wait
	if wait == nil {
		wait = sleep
	}
	for {
		wctx, cancel := context.WithCancel(ctx)
		s.mu.Lock()
		s.restartWait = cancel
		gen := s.manual
		s.mu.Unlock()

		err := wait(wctx, s.interval())
		cancel()
		if ctx.Err() != nil {
			return 0, ctx.Err()
		}
		s.mu.Lock()
		switched := s.switched
		s.switched = false
		s.mu.Unlock()
		if err == nil || switched {
			return gen, nil
		}
		// Cut short by ShowNow: wait a full Interval from now.
	}
}

// interval is the time until the next Slide, or the next fetch of the
// Dashboard while it is on.
func (s *Slideshow) interval() time.Duration {
	if d := s.DashboardSettings(); d.On {
		return d.Interval
	}
	return s.SlideInterval()
}

func (s *Slideshow) generation() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.manual
}

// timedStep is the Step at the end of a wait that began in generation gen. A
// ShowNow that got to the panel after the wait ended, but before this Step,
// wins: its Slide stays up for a full Interval instead of being replaced.
func (s *Slideshow) timedStep(gen uint64) error {
	s.refresh.Lock()
	defer s.refresh.Unlock()
	if s.generation() != gen {
		return nil
	}
	if s.DashboardSettings().On {
		return s.showDashboard()
	}
	s.dashes = 0
	if k, ok := s.schedule.Next(s.InterludeSettings()); ok {
		err := s.showInterlude(k)
		if err == nil {
			return nil
		}
		s.Log.Printf("%v; showing a Slide instead", err)
	}
	return s.step()
}

func (s *Slideshow) currentStillExists() bool {
	if s.Shuffle.Current == "" {
		return false
	}
	_, err := os.Stat(s.Library.SlidePath(s.Shuffle.Current))
	return err == nil
}

// Current returns the ID of the Slide on the panel, or "" when none is known.
// After a restart that is the Slide saved as current, which the panel kept.
// It never waits for a Refresh in progress.
func (s *Slideshow) Current() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.onPanel
}

func (s *Slideshow) setOnPanel(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.onPanel = id
}

// Step picks the next Slide and shows it. An empty library shows nothing.
func (s *Slideshow) Step() error {
	s.refresh.Lock()
	defer s.refresh.Unlock()
	return s.step()
}

func (s *Slideshow) step() error {
	ids, err := s.ids()
	if err != nil {
		return err
	}
	id, ok := s.Shuffle.Next(ids, s.Rand)
	if !ok {
		return nil
	}
	if err := s.show(id); err != nil {
		return err
	}
	s.schedule.Slide()
	return nil
}

// ShowNow puts the Slide with this ID on the panel straight away. It counts
// towards the current round, and the next automatic Slide follows a full
// Interval later.
func (s *Slideshow) ShowNow(id string) error {
	s.refresh.Lock()
	defer s.refresh.Unlock()

	ids, err := s.ids()
	if err != nil {
		return err
	}
	if !slices.Contains(ids, id) {
		return fmt.Errorf("%s: %w", id, library.ErrNotFound)
	}
	s.Shuffle.Mark(id, ids)
	if err := s.show(id); err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.manual++
	if s.restartWait != nil {
		s.restartWait()
	}
	return nil
}

// ShowInterlude puts Interlude k on the panel straight away, for the Place
// in the Interlude settings, even while it is off. The next Slide follows a
// full Interval later.
func (s *Slideshow) ShowInterlude(k interlude.Kind) error {
	s.refresh.Lock()
	defer s.refresh.Unlock()
	if err := s.showInterlude(k); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.manual++
	if s.restartWait != nil {
		s.restartWait()
	}
	return nil
}

// showInterlude fetches and draws Interlude k and puts it up. When that
// fails the panel keeps what it shows.
func (s *Slideshow) showInterlude(k interlude.Kind) error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	draw := s.DrawInterlude
	if draw == nil {
		draw = interlude.Draw
	}
	start := time.Now()
	g, err := draw(ctx, k, s.InterludeSettings(), s.now())
	if err != nil {
		return fmt.Errorf("%s: %w", k, err)
	}
	if err := s.Panel.Show(g); err != nil {
		s.clean = nil
		return fmt.Errorf("showing the %s: %w", k, err)
	}
	s.clean, s.inked = nil, false
	s.setOnPanel("")
	s.Log.Printf("%s: fetched, drawn and shown in %s", k, time.Since(start).Round(100*time.Millisecond))
	return nil
}

func (s *Slideshow) ids() ([]string, error) {
	entries, err := s.Library.List()
	if err != nil {
		return nil, err
	}
	ids := make([]string, len(entries))
	for i, e := range entries {
		ids[i] = e.ID
	}
	return ids, nil
}

// Retag shows the Slide with this ID again if it is on the panel, so a
// changed location or tag setting appears.
func (s *Slideshow) Retag(id string) error {
	s.refresh.Lock()
	defer s.refresh.Unlock()
	if s.Current() != id {
		return nil
	}
	return s.show(id)
}

// entry is the Library's Entry for the Image with this ID, or a blank one.
func (s *Slideshow) entry(id string) library.Entry {
	entries, err := s.Library.List()
	if err != nil {
		return library.Entry{}
	}
	for _, e := range entries {
		if e.ID == id {
			return e
		}
	}
	return library.Entry{}
}

// show saves the Shuffle and does the Refresh. The Shuffle is saved first, so
// a Slide that can't be shown still counts and the Slideshow moves past it.
func (s *Slideshow) show(id string) error {
	if err := s.Shuffle.Save(s.StatePath); err != nil {
		s.Log.Printf("saving shuffle: %v", err)
	}
	sl, err := loadSlide(s.Library.SlidePath(id))
	if err != nil {
		return fmt.Errorf("Slide %s: %w", id, err)
	}
	bottom := sl.Bounds().Max.Y
	if s.clockActive() {
		bottom = clock.Band(sl.Bounds()).Min.Y
	}
	e := s.entry(id)
	tag.Draw(sl, e.Location, s.TagSettings(), e.Tag, bottom)
	if err := s.Panel.Show(sl); err != nil {
		s.clean = nil
		return fmt.Errorf("showing Slide %s: %w", id, err)
	}
	s.clean = sl
	s.inked = false
	s.dashes = 0
	s.setOnPanel(id)
	if s.clockActive() {
		if err := s.write(false); err != nil {
			s.Log.Printf("writing clock: %v", err)
		}
	}
	return nil
}

// fullDashEvery is how often a fetched Dashboard goes up with a full,
// flashing Refresh to clear ghosting; the others change only what changed.
const fullDashEvery = 12

// showDashboard fetches the Dashboard and puts it up. When the fetch fails
// the panel keeps what it shows.
func (s *Slideshow) showDashboard() error {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	fetch := s.Fetch
	if fetch == nil {
		fetch = func(ctx context.Context, url string) (*image.Gray, error) {
			return dashboard.Fetch(ctx, http.DefaultClient, url)
		}
	}
	g, err := fetch(ctx, s.DashboardSettings().URL)
	if err != nil {
		return fmt.Errorf("fetching dashboard: %w", err)
	}
	if s.dashes%fullDashEvery == 0 {
		err = s.Panel.Show(g)
	} else {
		err = s.Panel.Update(g, g.Bounds(), it8951.ModeGL16)
		if serr := s.Panel.Sleep(); err == nil {
			err = serr
		}
	}
	s.clean, s.inked = nil, false
	s.setOnPanel("")
	if err != nil {
		s.dashes = 0
		return fmt.Errorf("showing dashboard: %w", err)
	}
	s.dashes++
	return nil
}

func loadSlide(path string) (*image.Gray, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	img, err := png.Decode(f)
	if err != nil {
		return nil, err
	}
	if g, ok := img.(*image.Gray); ok {
		return g, nil
	}
	g := image.NewGray(img.Bounds())
	draw.Draw(g, g.Bounds(), img, img.Bounds().Min, draw.Src)
	return g, nil
}

func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
