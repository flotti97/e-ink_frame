package canvas

import (
	_ "embed"
	"image"
	"sync"

	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/math/fixed"

	"github.com/flotti97/e-ink_frame/tag"
)

// Font is a typeface text can be set in.
type Font struct {
	ttf []byte

	once sync.Once
	sf   *sfnt.Font
	mu   sync.Mutex
	at   map[float64]font.Face
}

// NewFont returns the Font in a TrueType or OpenType file.
func NewFont(ttf []byte) *Font { return &Font{ttf: ttf} }

// Fira Sans, for figures and labels: made for small screens, with a plain
// zero. Under the SIL Open Font License (font/OFL-FiraSans.txt).
var (
	//go:embed font/FiraSans-Regular.ttf
	firaRegular []byte
	//go:embed font/FiraSans-Medium.ttf
	firaMedium []byte
	//go:embed font/FiraSans-SemiBold.ttf
	firaSemiBold []byte

	Regular = NewFont(firaRegular)
	Medium  = NewFont(firaMedium)
	Bold    = NewFont(firaSemiBold)
)

// Face is the Font at size pixels per em.
func (f *Font) Face(size float64) font.Face {
	f.once.Do(func() {
		sf, err := opentype.Parse(f.ttf)
		if err != nil {
			panic(err) // embedded fonts
		}
		f.sf, f.at = sf, map[float64]font.Face{}
	})
	f.mu.Lock()
	defer f.mu.Unlock()
	if fc, ok := f.at[size]; ok {
		return fc
	}
	fc, err := opentype.NewFace(f.sf, &opentype.FaceOptions{Size: size, DPI: 72, Hinting: font.HintingNone})
	if err != nil {
		panic(err)
	}
	f.at[size] = fc
	return fc
}

// Align is where text goes relative to its x.
type Align int

const (
	Left   Align = iota // x is where the text starts
	Center              // x is the middle of the text
	Right               // x is where the text ends
)

// Text is how a piece of text is set.
type Text struct {
	Font  *Font
	Size  float64
	Gray  uint8
	Align Align
	Halo  int   // outline this many pixels wide around the text, 0 for none
	Back  uint8 // the halo's gray
}

// Width is how many pixels wide s is set in t.
func (t Text) Width(s string) int {
	return font.MeasureString(t.Font.Face(t.Size), s).Ceil()
}

// Ascent is how far capitals reach above the baseline.
func (t Text) Ascent() int { return t.Font.Face(t.Size).Metrics().CapHeight.Ceil() }

// Draw sets s with its baseline at y and returns the area it covers.
func (c *Canvas) Draw(t Text, x, y int, s string) image.Rectangle {
	if s == "" {
		return image.Rectangle{}
	}
	fc := t.Font.Face(t.Size)
	w := t.Width(s)
	switch t.Align {
	case Center:
		x -= w / 2
	case Right:
		x -= w
	}
	m := fc.Metrics()
	pad := t.Halo + 2
	area := image.Rect(x-pad, y-m.Ascent.Ceil()-pad, x+w+pad, y+m.Descent.Ceil()+pad)
	mask := image.NewAlpha(area)
	d := font.Drawer{Dst: mask, Src: image.Opaque, Face: fc, Dot: fixed.P(x, y)}
	d.DrawString(s)

	vis := area.Intersect(c.Img.Bounds())
	if vis.Empty() {
		return image.Rectangle{}
	}
	if t.Halo > 0 {
		c.blend(vis, crop(dilate(mask, t.Halo), vis), t.Back)
	}
	c.blend(vis, crop(mask, vis), t.Gray)
	return image.Rect(x, y-m.Ascent.Ceil(), x+w, y+m.Descent.Ceil())
}

// crop returns the part r of m, as an Alpha whose Pix starts at r.Min.
func crop(m *image.Alpha, r image.Rectangle) *image.Alpha {
	out := image.NewAlpha(image.Rect(0, 0, r.Dx(), r.Dy()))
	for y := 0; y < r.Dy(); y++ {
		copy(out.Pix[y*out.Stride:y*out.Stride+r.Dx()], m.Pix[m.PixOffset(r.Min.X, r.Min.Y+y):])
	}
	return out
}

// dilate grows the mask by a disc of radius r.
func dilate(m *image.Alpha, r int) *image.Alpha {
	out := image.NewAlpha(m.Rect)
	b := m.Rect
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			a := m.Pix[m.PixOffset(x, y)]
			if a == 0 {
				continue
			}
			for dy := -r; dy <= r; dy++ {
				for dx := -r; dx <= r; dx++ {
					if dx*dx+dy*dy > r*r {
						continue
					}
					p := image.Pt(x+dx, y+dy)
					if !p.In(b) {
						continue
					}
					i := out.PixOffset(p.X, p.Y)
					out.Pix[i] = max(out.Pix[i], a)
				}
			}
		}
	}
	return out
}

// Serif is Cormorant Garamond, the Frame's first tag font, for headings.
var Serif = NewFont(tagFont("cormorant"))

func tagFont(key string) []byte {
	for _, f := range tag.Fonts {
		if f.Key == key {
			return f.TTF()
		}
	}
	panic("no tag font " + key)
}
