//go:build linux

package gpu_test

import (
	"errors"
	"image"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/HuskerMinion/techo5/echod/internal/hardware/gpu"
	"github.com/HuskerMinion/techo5/echod/internal/hardware/gpu/gputest"
)

// surf is a surface on the 8x4 canvas of openAddonDisplay: program slot, a rectangle and a first number of each kind that
// says which frame it is. Every and For are those a rain beside a number has.
func surf(slot int, r image.Rectangle, n float64) *gpu.AddonLook {
	a := look(n)
	a.Program.Slot = slot
	a.Rect = r
	a.Every, a.For = 40*time.Millisecond, 200*time.Millisecond
	return a
}

// three is three surfaces that do not overlap, each a program of its own.
func three(n float64) []*gpu.AddonLook {
	return []*gpu.AddonLook{
		surf(gpu.AddonSlot0, image.Rect(0, 0, 2, 2), n),
		surf(gpu.AddonSlot0+1, image.Rect(3, 0, 5, 2), n),
		surf(gpu.AddonSlot0+2, image.Rect(6, 0, 8, 2), n),
	}
}

// order is the log's ops, in the order they were asked, for the ones named.
func order(log *gputest.Log, ops ...string) []string {
	var out []string
	for _, l := range log.Lines() {
		f := strings.Fields(l)
		if len(f) < 2 {
			continue
		}
		for _, op := range ops {
			if f[1] == op {
				out = append(out, op)
			}
		}
	}
	return out
}

func eq(a, b []string) bool { return strings.Join(a, ",") == strings.Join(b, ",") }

// A helper from before surfaces is found out once, by its answer, and nothing is drawn with it: the caller shows its
// frame without them.
func TestSurfacesOldHelperIsFoundOut(t *testing.T) {
	log, d := openAddonDisplay(t, gputest.Config{})
	if ok, err := d.SurfacesSupported(); ok || err != nil {
		t.Fatalf("SurfacesSupported = %v, %v, want false from a helper that answers ENOSYS", ok, err)
	}
	if _, err := d.PresentSurfaces(nil, three(0)); !errors.Is(err, gpu.ErrNoSurfaces) {
		t.Errorf("PresentSurfaces = %v, want ErrNoSurfaces", err)
	}
	o := &gpu.Overlay{Frame: gpu.FxProgram{Slot: 0, Kind: gpu.FxFrame, Src: "vec3 fx(vec2 c) { return page(c); }\n"}, Surfaces: three(0)}
	if err := d.FxPresent(nil, o); !errors.Is(err, gpu.ErrNoSurfaces) {
		t.Errorf("FxPresent with surfaces = %v, want ErrNoSurfaces", err)
	}
	if got := order(log, "surface", "surfaceclear", "present", "fxpresent"); !eq(got, []string{"surface"}) {
		t.Errorf("the helper was asked %v, want one request of its that it answered ENOSYS to, and no frame", got)
	}
	// A frame without surfaces is what it was, on the same helper.
	o.Surfaces = nil
	if err := d.FxPresent(nil, o); err != nil {
		t.Errorf("FxPresent without surfaces: %v", err)
	}
	if res, err := d.PresentSurfaces(nil, nil); err != nil || res != nil {
		t.Errorf("PresentSurfaces of none = %v, %v", res, err)
	}
	if got := order(log, "surface", "present", "fxpresent"); !eq(got, []string{"surface", "fxpresent", "present"}) {
		t.Errorf("the helper was asked %v", got)
	}
}

// With no surface given the helper is asked nothing of them, not even whether it can: the frame is the one it always was.
func TestSurfacesNoneAreNotAsked(t *testing.T) {
	log, d := openAddonDisplay(t, gputest.Config{Surfaces: true})
	o := &gpu.Overlay{Frame: gpu.FxProgram{Slot: 0, Kind: gpu.FxFrame, Src: "vec3 fx(vec2 c) { return page(c); }\n"}}
	for i := 0; i < 2; i++ {
		if _, err := d.FxPresentSurfaces(nil, o); err != nil {
			t.Fatal(err)
		}
		if err := d.FxPresent(nil, o); err != nil {
			t.Fatal(err)
		}
		if res, err := d.PresentSurfaces(nil, nil); err != nil || res != nil {
			t.Fatalf("PresentSurfaces of none = %v, %v", res, err)
		}
		if err := d.Present(nil); err != nil {
			t.Fatal(err)
		}
	}
	if got := order(log, "surface", "surfaceclear"); len(got) != 0 {
		t.Errorf("the helper was asked of surfaces: %v", got)
	}
}

// What the helper is asked, field by field: one request each, then the frame; the program, the numbers' buffer once,
// and what it already has is not sent again.
func TestSurfacesPresentEncodesTheRequests(t *testing.T) {
	noRetryWait(t)
	log, d := openAddonDisplay(t, gputest.Config{Surfaces: true})
	got, err := d.PresentSurfaces(nil, three(0.25))
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"surfaceclear", "surface", "surface", "surface", "present"}; !eq(order(log, "surfaceclear", "surface", "present"), want) {
		t.Errorf("the helper was asked %v, want %v", order(log, "surfaceclear", "surface", "present"), want)
	}
	for i, l := range log.Ops("surface") {
		want := "slot=" + strconv.Itoa(i) + " program=" + strconv.Itoa(gpu.AddonSlot0+i) + " rect=" + []string{"0,0,2,2", "3,0,5,2", "6,0,8,2"}[i] +
			" every=40 for=200 reads=0 fd=true time=0.25 p0=0.25"
		if !strings.Contains(l, want) {
			t.Errorf("surface %d: %q, want %q", i, l, want)
		}
	}
	if len(got) != 3 {
		t.Fatalf("%d results for 3 surfaces", len(got))
	}
	for i, r := range got {
		if r.Err != nil || r.State != gpu.SurfaceDrawn || r.Left != 0 || r.Drawn.Every != 40*time.Millisecond || r.Drawn.For != 200*time.Millisecond ||
			r.Drawn.Last != gputest.AddonLastUS*time.Microsecond || r.Drawn.Flags != 0 {
			t.Errorf("surface %d: %+v", i, r)
		}
	}
	// The next frame: the programs, and the buffers, are the helper's already, and it is not asked whether it can again.
	if _, err := d.PresentSurfaces(nil, three(0.5)); err != nil {
		t.Fatal(err)
	}
	if n := len(log.Ops("fxprogram")); n != 3 {
		t.Errorf("%d programs after a second frame, want the three", n)
	}
	if n := len(log.Ops("surfaceclear")); n != 1 {
		t.Errorf("%d questions whether it can, want one", n)
	}
	l := log.Ops("surface")
	if len(l) != 6 || !strings.Contains(l[3], "fd=false time=0.5 p0=0.5") || !strings.Contains(l[5], "fd=false time=0.5") {
		t.Errorf("the second frame's surfaces: %q", l[3:])
	}
	// A restarted helper has none of it, and is asked again.
	d.Release(errors.New("test"))
	if err := d.Open(); err != nil {
		t.Fatal(err)
	}
	if _, err := d.PresentSurfaces(nil, three(0.75)); err != nil {
		t.Fatal(err)
	}
	if n := len(log.Ops("fxprogram")); n != 6 {
		t.Errorf("%d programs after the helper was replaced, want them all again", n)
	}
	l = log.Ops("surface")
	if len(l) != 9 || !strings.Contains(l[6], "fd=true time=0.75") || len(log.Ops("surfaceclear")) != 2 {
		t.Errorf("after the helper was replaced: %q, %d questions", l[6:], len(log.Ops("surfaceclear")))
	}
}

// Over a ring: the surfaces are given first and the ring's frame draws them; FxPresent does the same and tells nothing of them.
func TestSurfacesOverARing(t *testing.T) {
	log, d := openAddonDisplay(t, gputest.Config{Surfaces: true})
	o := &gpu.Overlay{
		Frame:    gpu.FxProgram{Slot: 0, Kind: gpu.FxFrame, Src: "vec3 fx(vec2 c) { return page(c); }\n"},
		Every:    16 * time.Millisecond,
		For:      time.Second,
		Surfaces: three(0.25)[:2],
	}
	got, err := d.FxPresentSurfaces(nil, o)
	if err != nil || len(got) != 2 || got[0].State != gpu.SurfaceDrawn || got[1].State != gpu.SurfaceDrawn {
		t.Fatalf("FxPresentSurfaces = %+v, %v", got, err)
	}
	if want := []string{"surfaceclear", "surface", "surface", "fxpresent"}; !eq(order(log, "surfaceclear", "surface", "fxpresent"), want) {
		t.Errorf("the helper was asked %v, want %v", order(log, "surfaceclear", "surface", "fxpresent"), want)
	}
	if p := log.Ops("fxpresent"); len(p) != 1 || !strings.Contains(p[0], "every=16 for=1000") {
		t.Errorf("the ring's clock is its own: %q", p)
	}
	if err := d.FxPresent(nil, o); err != nil {
		t.Fatal(err)
	}
	if want := []string{"surface", "surface", "fxpresent"}; !eq(order(log, "surface", "fxpresent")[3:], want) {
		t.Errorf("FxPresent with surfaces asked %v after the first frame, want %v", order(log, "surface", "fxpresent")[3:], want)
	}
}

// A surface the helper refuses has its error, and the frame is drawn with the others; a program the meter let go is
// refused for that surface alone, and is sent again when it is wanted.
func TestSurfacesOneRefusedTheOthersDrawn(t *testing.T) {
	log, d := openAddonDisplay(t, gputest.Config{Surfaces: true, SurfaceRefuse: map[int]syscall.Errno{1: syscall.EBUSY}, SurfaceLetGo: 3, LetGoFlags: uint32(gpu.AddonFlagSlow)})
	got, err := d.PresentSurfaces(nil, three(0))
	if err != nil {
		t.Fatalf("the frame: %v", err)
	}
	var st *gpu.StatusError
	if !errors.As(got[1].Err, &st) || st.Errno != syscall.EBUSY || got[1].State != gpu.SurfaceNone {
		t.Errorf("the refused surface: %+v, want its EBUSY", got[1])
	}
	var lg *gpu.AddonLetGoError
	if !errors.As(got[2].Err, &lg) || lg.Slot != gpu.AddonSlot0+2 || lg.Flags != gpu.AddonFlagSlow || lg.Last != gputest.AddonLastUS*time.Microsecond {
		t.Errorf("the surface of the program let go: %+v, want an AddonLetGoError for slot %d with the meter's word", got[2], gpu.AddonSlot0+2)
	}
	if got[0].Err != nil || got[0].State != gpu.SurfaceDrawn {
		t.Errorf("the other: %+v", got[0])
	}
	if p := order(log, "present"); len(p) != 1 {
		t.Errorf("%d frames, want the one that is shown with the surface that was taken", len(p))
	}
	// Let go: the program is sent again if it comes back.
	n := len(log.Ops("fxprogram"))
	if _, err := d.PresentSurfaces(nil, three(0)); err != nil {
		t.Fatal(err)
	}
	if m := len(log.Ops("fxprogram")); m != n+1 {
		t.Errorf("%d programs after the program let go was wanted again, want %d", m, n+1)
	}
}

// What the frame's reply says of each surface: left out for the budget, with how many redraws were; gone.
func TestSurfacesReadWhatTheFrameSays(t *testing.T) {
	log, d := openAddonDisplay(t, gputest.Config{Surfaces: true, SurfaceStates: map[int][2]uint32{0: {uint32(gpu.SurfaceSkipped), 4}, 2: {uint32(gpu.SurfaceGone), 0}}})
	got, err := d.PresentSurfaces(nil, three(0))
	if err != nil {
		t.Fatal(err)
	}
	if got[0].State != gpu.SurfaceSkipped || got[0].Left != 4 || got[0].Err != nil {
		t.Errorf("a surface left out: %+v", got[0])
	}
	if got[1].State != gpu.SurfaceDrawn || got[1].Err != nil {
		t.Errorf("a surface drawn: %+v", got[1])
	}
	if got[2].State != gpu.SurfaceGone || !errors.Is(got[2].Err, gpu.ErrSurfaceGone) {
		t.Errorf("a surface whose program is gone: %+v", got[2])
	}
	n := len(log.Ops("fxprogram"))
	if _, err := d.PresentSurfaces(nil, three(0)); err != nil {
		t.Fatal(err)
	}
	if m := len(log.Ops("fxprogram")); m != n+1 {
		t.Errorf("%d programs after one was gone, want it sent again (%d)", m, n+1)
	}
	for _, s := range []gpu.SurfaceState{gpu.SurfaceDrawn, gpu.SurfaceSkipped, gpu.SurfaceGone, gpu.SurfaceNone} {
		if strings.HasPrefix(s.String(), "state ") {
			t.Errorf("%d has no name", s)
		}
	}
}

// A set the helper would refuse is refused here, before a request is made; the figures are the helper's.
func TestSurfacesTheSetIsCheckedBeforeAnythingIsSent(t *testing.T) {
	log := gputest.Use(t, gputest.Config{Panel: "800x1280", Surfaces: true})
	d, _, err := gpu.OpenDisplay(1280, 800, true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	big := func(slot int, r image.Rectangle) *gpu.AddonLook {
		a := look(0)
		a.Program.Slot = slot
		a.Rect = r
		return a
	}
	a, b, c := image.Rect(0, 0, 600, 400), image.Rect(620, 0, 1220, 200), image.Rect(620, 300, 621, 301)
	pix := []byte{0, 0, 0, 0}
	for name, tc := range map[string]struct {
		s    []*gpu.AddonLook
		want error
	}{
		"four":                    {[]*gpu.AddonLook{big(12, a), big(13, b), big(14, c), big(15, image.Rect(0, 500, 5, 505))}, gpu.ErrSurfaceCount},
		"overlap":                 {[]*gpu.AddonLook{big(12, a), big(13, image.Rect(599, 399, 700, 500))}, gpu.ErrSurfaceOverlap},
		"inside":                  {[]*gpu.AddonLook{big(12, a), big(13, image.Rect(10, 10, 20, 20))}, gpu.ErrSurfaceOverlap},
		"one pixel over the most": {[]*gpu.AddonLook{big(12, a), big(13, b), big(14, c)}, gpu.ErrSurfacePixels},
		"two programs":            {[]*gpu.AddonLook{big(12, a), func() *gpu.AddonLook { l := big(12, b); l.Program.Src += "// other\n"; return l }()}, gpu.ErrSurfaceProgram},
		"two pictures": {[]*gpu.AddonLook{
			func() *gpu.AddonLook {
				l := big(12, a)
				l.Textures = []gpu.FxTexture{{Slot: gpu.AddonTex0, W: 1, H: 1, Pix: pix, Gen: 1}}
				return l
			}(),
			func() *gpu.AddonLook {
				l := big(13, b)
				l.Textures = []gpu.FxTexture{{Slot: gpu.AddonTex0, W: 1, H: 1, Pix: pix, Gen: 2}}
				return l
			}(),
		}, gpu.ErrSurfaceProgram},
	} {
		if _, err := d.PresentSurfaces(nil, tc.s); !errors.Is(err, tc.want) {
			t.Errorf("%s: %v, want %v", name, err, tc.want)
		}
	}
	if _, err := d.PresentSurfaces(nil, []*gpu.AddonLook{big(12, a), nil}); err == nil {
		t.Error("a nil surface is taken")
	}
	if _, err := d.PresentSurfaces(nil, []*gpu.AddonLook{big(12, image.Rect(0, 0, 601, 10))}); err == nil {
		t.Error("a surface 601 wide is taken")
	}
	if got := order(log, "surface", "surfaceclear", "present"); len(got) != 0 {
		t.Errorf("the helper was asked %v of sets that are refused here", got)
	}
	// Exactly the most (240000 + 120000), with edges that touch, is taken (the helper here takes anything).
	ok := []*gpu.AddonLook{big(12, a), big(13, image.Rect(600, 0, 1200, 200))}
	if _, err := d.PresentSurfaces(nil, ok); err != nil {
		t.Errorf("exactly the most, with edges that touch: %v", err)
	}
	if got := order(log, "present"); len(got) != 1 {
		t.Errorf("%d frames, want the one that was taken", len(got))
	}
}

// The helper's own figures are the ones here.
func TestSurfaceLimitsAgreeWithTheHelper(t *testing.T) {
	src, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "tools", "gpu", "techo5-gpu.c"))
	if err != nil {
		t.Skipf("the helper's source is not here: %v", err)
	}
	def := regexp.MustCompile(`(?m)^#define\s+(SURF_\w+)\s+(0x[0-9a-fA-F]+|\d+)`)
	c := map[string]int{}
	for _, m := range def.FindAllStringSubmatch(string(src), -1) {
		v, err := strconv.ParseInt(m[2], 0, 64)
		if err != nil {
			t.Fatalf("%s: %v", m[0], err)
		}
		c[m[1]] = int(v)
	}
	for name, want := range map[string]int{
		"SURF_MAX":        gpu.SurfaceMax,
		"SURF_PIXELS_MAX": gpu.SurfacePixelsMax,
		"SURF_BUDGET_US":  int(gpu.SurfaceBudget / time.Microsecond),
		"SURF_REQ_CLEAR":  0x100,
	} {
		if got, ok := c[name]; !ok {
			t.Errorf("%s is not defined in the helper's source", name)
		} else if got != want {
			t.Errorf("%s is %d in the helper and %d here", name, got, want)
		}
	}
	if !regexp.MustCompile(`OP_FX_SURFACE = 17,`).Match(src) {
		t.Error("OP_FX_SURFACE is not 17 in the helper's source")
	}
	if !regexp.MustCompile(`enum \{ SF_DRAWN = 0, SF_SKIPPED = 1, SF_GONE = 2, SF_NONE = 3 \};`).Match(src) {
		t.Error("the helper's surface states are not the ones read here")
	}
	if gpu.SurfaceDrawn != 0 || gpu.SurfaceSkipped != 1 || gpu.SurfaceGone != 2 || gpu.SurfaceNone != 3 {
		t.Error("the states here are not the helper's")
	}
}
