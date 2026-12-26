package canvas

import (
	"image"
	"math"
	"testing"
)

// inked counts pixels darker than mid-gray in r.
func inked(c *Canvas, r image.Rectangle) int {
	n := 0
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			if c.Img.GrayAt(x, y).Y < 128 {
				n++
			}
		}
	}
	return n
}

func TestCircleCoversItsArea(t *testing.T) {
	c := New(200, 200, White)
	var p Path
	p.Circle(Pt{100, 100}, 50)
	c.Fill(&p, Black)
	got, want := float64(inked(c, c.Bounds())), math.Pi*50*50
	if math.Abs(got-want)/want > 0.02 {
		t.Errorf("disc covers %.0f pixels, want about %.0f", got, want)
	}
}

func TestShapesMergeWhicheverWayTheyWind(t *testing.T) {
	c := New(100, 100, White)
	var p Path
	p.Shape([]Pt{{10, 10}, {60, 10}, {60, 60}, {10, 60}}) // one way round
	p.Shape([]Pt{{40, 40}, {40, 90}, {90, 90}, {90, 40}}) // the other
	c.Fill(&p, Black)
	if got := c.Img.GrayAt(50, 50).Y; got != Black {
		t.Errorf("overlap is %d, want black: shapes cancelled out", got)
	}
}

func TestRingsWoundTheOtherWayCutHoles(t *testing.T) {
	c := New(100, 100, White)
	var p Path
	p.Ring([]Pt{{10, 10}, {90, 10}, {90, 90}, {10, 90}})
	p.Ring([]Pt{{30, 30}, {30, 70}, {70, 70}, {70, 30}})
	c.Fill(&p, Black)
	if c.Img.GrayAt(20, 20).Y != Black || c.Img.GrayAt(50, 50).Y != White {
		t.Errorf("ring %d, hole %d", c.Img.GrayAt(20, 20).Y, c.Img.GrayAt(50, 50).Y)
	}
}

func TestShapesReachingPastTheEdgeAreClipped(t *testing.T) {
	c := New(100, 50, White)
	var p Path
	p.Box(-1e5, 20, 1e5, 30) // far wider than the Canvas
	c.Fill(&p, Black)
	if n := inked(c, c.Bounds()); n != 100*10 {
		t.Errorf("band inked %d pixels, want %d", n, 100*10)
	}
	if c.Img.GrayAt(0, 10).Y != White || c.Img.GrayAt(99, 40).Y != White {
		t.Error("ink spilled into other rows")
	}
}

func TestLineIsAsWideAsAsked(t *testing.T) {
	c := New(100, 100, White)
	var p Path
	p.Line(6, Pt{10, 50}, Pt{90, 50})
	c.Fill(&p, Black)
	col := 0
	for y := range 100 {
		if c.Img.GrayAt(50, y).Y < 128 {
			col++
		}
	}
	if col != 6 {
		t.Errorf("line is %d pixels wide, want 6", col)
	}
}

func TestDashesLeaveGaps(t *testing.T) {
	c := New(120, 20, White)
	var p Path
	p.Dashes(4, 10, 10, Pt{0, 10}, Pt{120, 10})
	c.Fill(&p, Black)
	if c.Img.GrayAt(5, 10).Y != Black || c.Img.GrayAt(15, 10).Y != White || c.Img.GrayAt(25, 10).Y != Black {
		t.Errorf("dash, gap, dash = %d, %d, %d", c.Img.GrayAt(5, 10).Y, c.Img.GrayAt(15, 10).Y, c.Img.GrayAt(25, 10).Y)
	}
}

func TestTextIsSetWhereAsked(t *testing.T) {
	c := New(400, 100, White)
	r := c.Draw(Text{Font: Bold, Size: 60, Gray: Black, Align: Right, Halo: 3, Back: Pale}, 380, 80, "−12°")
	if r.Max.X > 381 || r.Min.X < 200 || inked(c, r) == 0 {
		t.Errorf("text at %v", r)
	}
	if inked(c, image.Rect(0, 0, r.Min.X-5, 100)) != 0 {
		t.Error("ink left of the text")
	}
	halo := false
	for _, v := range c.Img.Pix {
		halo = halo || v == Pale
	}
	if !halo {
		t.Error("no halo")
	}
}

func TestFinishSnapsToPanelLevels(t *testing.T) {
	c := New(30, 30, White)
	var p Path
	p.Circle(Pt{15, 15}, 10)
	c.Fill(&p, Black)
	for _, v := range c.Finish().Pix {
		if v%17 != 0 {
			t.Fatalf("gray %d is not a panel level", v)
		}
	}
}
