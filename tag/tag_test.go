package tag

import (
	"image"
	"slices"
	"testing"
)

func white() *image.Gray {
	s := image.NewGray(image.Rect(0, 0, 1872, 1404))
	for i := range s.Pix {
		s.Pix[i] = 0xFF
	}
	return s
}

// inked is the area of s with dark pixels, failing on any gray the panel
// can't show.
func inked(t *testing.T, s *image.Gray) image.Rectangle {
	t.Helper()
	var dark image.Rectangle
	b := s.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			v := s.GrayAt(x, y).Y
			if v%17 != 0 {
				t.Fatalf("gray %d at %d,%d is not a panel level", v, x, y)
			}
			if v < 0x80 {
				dark = dark.Union(image.Rect(x, y, x+1, y+1))
			}
		}
	}
	return dark
}

func TestDrawEveryFontInEveryCorner(t *testing.T) {
	for _, f := range Fonts {
		for _, pos := range Positions {
			s := white()
			set := Settings{On: true, Style: Style{Position: pos, Font: f.Key, Size: 64, Padding: 48}}
			Draw(s, "Hallstatt, Austria", set, nil, 1200)
			dark := inked(t, s)
			if dark.Empty() {
				t.Fatalf("%s %s: nothing drawn", f.Key, pos)
			}
			left := pos == TopLeft || pos == BottomLeft
			top := pos == TopLeft || pos == TopRight
			if left != (dark.Max.X < 1872/2+200) || top != (dark.Max.Y < 1404/2) {
				t.Errorf("%s %s: ink at %v", f.Key, pos, dark)
			}
			if !top && dark.Max.Y > 1200 {
				t.Errorf("%s %s: ink at %v reaches below the Clock's band", f.Key, pos, dark)
			}
		}
	}
}

func TestDrawNothingWhenOffOrEmpty(t *testing.T) {
	for _, c := range []struct {
		loc string
		on  bool
	}{{"", true}, {"Lisbon", false}} {
		s := white()
		Draw(s, c.loc, Settings{On: c.on, Style: Style{Position: TopLeft, Font: "caveat", Size: 64, Padding: 48}}, nil, 1404)
		if !inked(t, s).Empty() {
			t.Errorf("%+v changed the Slide", c)
		}
	}
}

func TestValidate(t *testing.T) {
	if err := Default.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []Style{
		{Position: "middle", Font: "caveat", Size: 64},
		{Position: TopLeft, Font: "comic", Size: 64},
		{Position: TopLeft, Font: "caveat", Size: MaxSize + 1},
		{Position: TopLeft, Font: "caveat", Size: 64, Padding: -1},
		{Position: TopLeft, Font: "caveat", Size: 64, Padding: MaxPadding + 1},
	} {
		if bad.Validate() == nil {
			t.Errorf("%+v passed", bad)
		}
	}
}

func TestPaddingMovesTheTagFromTheEdges(t *testing.T) {
	for _, pos := range Positions {
		near, far := white(), white()
		set := Settings{On: true, Style: Style{Position: pos, Font: "patrick", Size: 64, Padding: 20}}
		Draw(near, "Lisbon", set, nil, 1404)
		set.Padding = 200
		Draw(far, "Lisbon", set, nil, 1404)
		n, f := inked(t, near), inked(t, far)
		left := pos == TopLeft || pos == BottomLeft
		top := pos == TopLeft || pos == TopRight
		if dx := f.Min.X - n.Min.X; left && dx != 180 || !left && dx != -180 {
			t.Errorf("%s: padding 20 → 200 moved the tag %d px across, want 180 inwards", pos, dx)
		}
		if dy := f.Min.Y - n.Min.Y; top && dy != 180 || !top && dy != -90 {
			t.Errorf("%s: padding 20 → 200 moved the tag %d px down", pos, dy)
		}
	}
}

func TestStyleOverridesSettings(t *testing.T) {
	set := Settings{On: true, Style: Style{Position: TopLeft, Font: "caveat", Size: 64, Padding: 48}}
	own := &Style{Position: BottomRight, Font: "marker", Size: 100, Padding: 10}
	got, want := white(), white()
	Draw(got, "Lisbon", set, own, 1404)
	Draw(want, "Lisbon", Settings{On: true, Style: *own}, nil, 1404)
	if !slices.Equal(got.Pix, want.Pix) {
		t.Error("the Image's own Style was not used")
	}

	off := white()
	set.On = false
	Draw(off, "Lisbon", set, own, 1404)
	if !inked(t, off).Empty() {
		t.Error("an Image's own Style drew a tag while tags are off")
	}
}
