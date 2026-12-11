//go:build !dot && !spot

package display

import (
	"image"
	"image/draw"
	"image/png"
	"log/slog"
	"math"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/HuskerMinion/techo5/echod/internal/hardware/gpu"
)

// A spike: an add-on's turn look drawn by the GPU. With TECHO5_FXDEMO set (or the file /run/fxdemo there) and the GPU drawing the panel,
// the turn's ring is a picture (TECHO5_FXRING, /run/ring.png) the GPU turns and breathes with the voice,
// over a page the cores draw without it, instead of frames scaled and laid on the page by the cores.
// Not meant to be kept as it is.

var fxTurn struct {
	mu      sync.Mutex
	demo    bool // TECHO5_FXDEMO is set
	gpu     bool // the GPU draws the panel and takes effects
	pending *gpu.Overlay
	// kept is the page the last overlay was drawn over, so a frame over the same page does not copy it again.
	kept string
	ring *image.NRGBA
	load sync.Once

	frames atomic.Int64
}

func init() {
	_, statErr := os.Stat("/run/fxdemo")
	fxTurn.demo = os.Getenv("TECHO5_FXDEMO") != "" || statErr == nil
	if !fxTurn.demo {
		return
	}
	go func() {
		t := time.NewTicker(2 * time.Second)
		var last int64
		lastAt := time.Now()
		for now := range t.C {
			n := fxTurn.frames.Load()
			if d := n - last; d > 0 {
				slog.Info("fxprobe", "frames_per_s", float64(d)/now.Sub(lastAt).Seconds(), "frames", d)
			}
			last, lastAt = n, now
		}
	}()
}

// fxTurnGPU says whether the GPU draws the panel with effects, as the frame loop has just asked.
func fxTurnGPU(ok bool) {
	fxTurn.mu.Lock()
	fxTurn.gpu = ok && fxTurn.demo
	fxTurn.mu.Unlock()
}

// fxTurnTake is the overlay drawn for this frame, once, and none if the frame has none.
func fxTurnTake() *gpu.Overlay {
	fxTurn.mu.Lock()
	defer fxTurn.mu.Unlock()
	o := fxTurn.pending
	fxTurn.pending = nil
	if o == nil {
		fxTurn.kept = ""
	}
	return o
}

const fxFrameSource = `vec3 fx(vec2 c) { return page(c); }`

// The ring is one quad: its middle and side in canvas pixels (a0), and its turn at the start of the
// frame in turns, how fast it turns in turns a second and how opaque it is (a1). The GPU adds the time
// since the frame was asked for.
const fxItemsSource = `
varying vec2 vuv;
varying float valpha;
#ifdef VERTEX
void item() {
  float turn = a1.x + since * a1.y;
  float ang = turn * 6.28318530718;
  vec2 q = (corner - 0.5) * a0.zw;
  vec2 r = vec2(q.x * cos(ang) - q.y * sin(ang), q.x * sin(ang) + q.y * cos(ang));
  gl_Position = at(a0.xy + r);
  vuv = corner;
  valpha = a1.z;
}
#else
vec4 color() {
  vec4 t = texture2D(t0, vuv);
  return vec4(t.rgb * t.a, t.a) * valpha;
}
#endif
`

// fxTurnDraw is the ring of an add-on's turn look given to the GPU, in place of the pictures the cores
// would draw: false when there is nothing to do it with (no demo, no GPU, no ring picture).
func fxTurnDraw(band image.Rectangle, side int, energy float64, phase string, now time.Time) bool {
	fxTurn.mu.Lock()
	defer fxTurn.mu.Unlock()
	if !fxTurn.gpu {
		return false
	}
	fxTurn.load.Do(func() {
		path := os.Getenv("TECHO5_FXRING")
		if path == "" {
			path = "/run/ring.png"
		}
		f, err := os.Open(path)
		if err != nil {
			slog.Warn("fx demo: no ring picture", "err", err)
			return
		}
		defer f.Close()
		src, err := png.Decode(f)
		if err != nil {
			slog.Warn("fx demo: the ring picture does not decode", "err", err)
			return
		}
		fxTurn.ring = image.NewNRGBA(src.Bounds())
		draw.Draw(fxTurn.ring, fxTurn.ring.Rect, src, src.Bounds().Min, draw.Src)
	})
	if fxTurn.ring == nil {
		return false
	}
	speed := map[string]float64{"listening": 0.06, "thinking": 0.45, "replying": 0.09}[phase]
	if speed == 0 {
		speed = 0.05
	}
	size := float64(side) * (1 + 0.07*energy)
	turn := math.Mod(float64(now.UnixMilli())/1000*speed, 1)
	cx, cy := float64(band.Min.X+band.Dx()/2), float64(band.Min.Y+band.Dy()/2)
	r := fxTurn.ring.Rect
	o := &gpu.Overlay{
		Frame:    gpu.FxProgram{Slot: 0, Kind: gpu.FxFrame, Src: fxFrameSource},
		Programs: []gpu.FxProgram{{Slot: 1, Kind: gpu.FxItems, Src: fxItemsSource}},
		Textures: []gpu.FxTexture{{
			Slot: 0, W: r.Dx(), H: r.Dy(), Smooth: true, Pix: fxTurn.ring.Pix, Gen: 1,
		}},
		Items: []gpu.FxItemSet{{
			Program: 1, Set: 0, Reads: 1,
			Items: []float32{
				float32(cx), float32(cy), float32(size), float32(size),
				float32(turn), float32(speed), 1, 0,
				0, 0, 0, 0,
			},
		}},
		Every: 16 * time.Millisecond,
		For:   1500 * time.Millisecond,
		Kept:  fxTurn.kept == phase,
	}
	fxTurn.kept = phase
	fxTurn.pending = o
	fxTurn.frames.Add(1)
	return true
}

// fxTurnReady is whether a look can be given to the GPU in this frame.
func fxTurnReady() bool {
	fxTurn.mu.Lock()
	defer fxTurn.mu.Unlock()
	return fxTurn.gpu
}

// fxTurnSet gives the GPU this frame's overlay, drawn with the next present. The page under it is not
// taken to be as the last frame left it.
func fxTurnSet(o *gpu.Overlay, key string) {
	fxTurn.mu.Lock()
	defer fxTurn.mu.Unlock()
	fxTurn.pending = o
	fxTurn.kept = ""
	fxTurn.frames.Add(1)
}
