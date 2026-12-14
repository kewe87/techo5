//go:build linux

// Package gputest is a stand-in for techo5-gpu, for tests of what uses the gpu package: the test binary
// runs itself as the helper, speaks the helper's protocol on fd 3, and writes what it was asked to a
// log the test reads. Only tests import it.
package gputest

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"

	"github.com/HuskerMinion/techo5/echod/internal/hardware/gpu"
)

const (
	envServe  = "TECHO5_FAKE_GPU"       // set: this process is the helper
	envLog    = "TECHO5_FAKE_GPU_LOG"   // where it writes what it was asked
	envPanel  = "TECHO5_FAKE_GPU_PANEL" // the panel it drives, WxH
	envDie    = "TECHO5_FAKE_GPU_DIE"   // a file: while it exists, the helper exits at its Nth present (its content)
	envRefuse = "TECHO5_FAKE_GPU_REFUSE"
	envNoDev  = "TECHO5_FAKE_GPU_REFUSE_DEVELOP"
	envLate   = "TECHO5_FAKE_GPU_LATE"
	envNoFx   = "TECHO5_FAKE_GPU_REFUSE_FX"
	envNoAd   = "TECHO5_FAKE_GPU_REFUSE_ADDON"
	envCheck  = "TECHO5_FAKE_GPU_CHECK" // how it answers --check-shader (Config.Check)
	envLetGo  = "TECHO5_FAKE_GPU_LETGO" // "<n>:<flags>:<quiet>" (Config.LetGoAt, LetGoFlags, LetGoQuiet)
	envSurf   = "TECHO5_FAKE_GPU_SURFACES"
	envSurfRf = "TECHO5_FAKE_GPU_SURFACE_REFUSE" // "<slot>:<errno>,..." (Config.SurfaceRefuse)
	envSurfLG = "TECHO5_FAKE_GPU_SURFACE_LETGO"  // the surface slot whose program the meter has let go, + 1 (Config.SurfaceLetGo)
	envSurfSt = "TECHO5_FAKE_GPU_SURFACE_STATE"  // "<slot>:<state>:<left>,..." (Config.SurfaceStates)
)

// AddonLastUS is the time, in microseconds, that the fake says every add-on draw took.
const AddonLastUS = 1500

// Main runs the fake helper when the test binary was started as one, and does not return then. Call
// it first in a TestMain.
func Main() {
	if os.Getenv(envServe) == "" {
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "--reset-color" {
		if f, err := os.OpenFile(os.Getenv(envLog), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644); err == nil {
			fmt.Fprintf(f, "%d reset\n", os.Getpid())
			f.Close()
		}
		os.Exit(0)
	}
	if len(os.Args) > 1 && os.Args[1] == "--check-shader" {
		check()
		os.Exit(0)
	}
	serve()
	os.Exit(0)
}

// Config is how the fake helper behaves.
type Config struct {
	Panel string // the panel's size, "WxH"
	// DieAt, when above 0, has the next helper started exit at its DieAt'th present, without
	// replying; the helpers after it do not.
	DieAt int
	// Refuse, when not 0, has every present refused with that errno.
	Refuse syscall.Errno
	// RefuseDevelop, when not 0, has every development refused with that errno.
	RefuseDevelop syscall.Errno
	// Late, when not 0, has a frame presented ahead fail with that errno after its present was
	// answered: the screen's next sync or present is answered with it, as the helper does.
	Late syscall.Errno
	// RefuseFx, when not 0, has every effect program refused with that errno, with a compiler's complaint.
	RefuseFx syscall.Errno
	// RefuseAddon, when not 0, has every add-on look refused with that errno, with what the helper says
	// of one that is not within its limits.
	RefuseAddon syscall.Errno
	// LetGoAt, when above 0, has the fake helper's meter let the add-on program go at that look of it (counted
	// from when it was loaded), saying LetGoFlags in that look's reply (status 0, as the real one does); the
	// looks of it after that are refused with ECANCELED and the same flags, until a program is loaded again.
	LetGoAt    int
	LetGoFlags uint32
	// LetGoQuiet has it do so without saying: that look is answered as any other, as for a program the meter
	// let go in one of its own redraws between two requests, and the next look is the one refused.
	LetGoQuiet bool
	// Check is how it answers --check-shader, one of: "" or "ok", "rules", "compiler", "slow-median",
	// "slow-max", "slow-total", "nogpu", "input", "crash" (ended by SIGKILL), "exit9", "stderr" (a lot on
	// standard error, then exit 9), "garbage", "mismatch" (an answer that does not go with its exit status),
	// "old" (exit 0 and nothing said), "hang", "huge" (more than it may), "busy" (ok after 400 ms).
	Check string
	// Surfaces has the fake take OP_FX_SURFACE and draw what was given with the next present, as the helper does
	// (up to its own checks, which the real helper has and this does not: the package checks the set before it
	// sends it); false is a helper from before surfaces, which answers ENOSYS.
	Surfaces bool
	// SurfaceRefuse has the surface in a slot (0 to 2) refused with that errno, as the helper refuses one.
	SurfaceRefuse map[int]syscall.Errno
	// SurfaceLetGo, when above 0, has the program of surface slot SurfaceLetGo-1 refused with ECANCELED and
	// LetGoFlags in the meter's word, as for a program the meter has let go.
	SurfaceLetGo int
	// SurfaceStates is what the frame's reply says of a surface slot: its state (SurfaceSkipped is 1, SurfaceGone 2)
	// and how many of its redraws by itself were left out. A slot not in it is drawn.
	SurfaceStates map[int][2]uint32
}

// Log is what the helpers wrote.
type Log struct{ path, die string }

// Use points the gpu package at the test binary as its helper, behaving as cfg says, for the rest of
// the test.
func Use(t testing.TB, cfg Config) *Log {
	t.Helper()
	dir := t.TempDir()
	l := &Log{path: dir + "/log", die: dir + "/die"}
	if cfg.DieAt > 0 {
		if err := os.WriteFile(l.die, []byte(strconv.Itoa(cfg.DieAt)), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv(envServe, "1")
	t.Setenv(envLog, l.path)
	t.Setenv(envPanel, cfg.Panel)
	t.Setenv(envDie, l.die)
	t.Setenv(envRefuse, strconv.Itoa(int(cfg.Refuse)))
	t.Setenv(envNoDev, strconv.Itoa(int(cfg.RefuseDevelop)))
	t.Setenv(envLate, strconv.Itoa(int(cfg.Late)))
	t.Setenv(envNoFx, strconv.Itoa(int(cfg.RefuseFx)))
	t.Setenv(envNoAd, strconv.Itoa(int(cfg.RefuseAddon)))
	t.Setenv(envCheck, cfg.Check)
	t.Setenv(envLetGo, fmt.Sprintf("%d:%d:%v", cfg.LetGoAt, cfg.LetGoFlags, cfg.LetGoQuiet))
	t.Setenv(envSurf, strconv.FormatBool(cfg.Surfaces))
	var rf, st []string
	for slot, e := range cfg.SurfaceRefuse {
		rf = append(rf, fmt.Sprintf("%d:%d", slot, int(e)))
	}
	for slot, s := range cfg.SurfaceStates {
		st = append(st, fmt.Sprintf("%d:%d:%d", slot, s[0], s[1]))
	}
	t.Setenv(envSurfRf, strings.Join(rf, ","))
	t.Setenv(envSurfLG, strconv.Itoa(cfg.SurfaceLetGo))
	t.Setenv(envSurfSt, strings.Join(st, ","))
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	gpu.SetHelperPath(exe)
	gpu.SetCheckEnv(os.Environ()) // the check process is given nothing of this one's, but what makes it the fake
	t.Cleanup(func() {
		gpu.Stop(fmt.Errorf("gputest: test over"))
		gpu.SetHelperPath("/nonexistent/techo5-gpu")
		gpu.SetCheckEnv(nil)
	})
	return l
}

// Lines is the log so far, one request a line: "<pid> <op> <fields>".
func (l *Log) Lines() []string {
	b, _ := os.ReadFile(l.path)
	var out []string
	for _, s := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}

// Ops is the lines whose op is op.
func (l *Log) Ops(op string) []string {
	var out []string
	for _, s := range l.Lines() {
		if f := strings.Fields(s); len(f) > 1 && f[1] == op {
			out = append(out, s)
		}
	}
	return out
}

// Gone waits up to a second for the process pid to have ended.
func Gone(pid int) bool {
	for range 100 {
		if err := syscall.Kill(pid, 0); err == syscall.ESRCH {
			return true
		}
		time.Sleep(10 * time.Millisecond)
	}
	return false
}

// The helper's side: requests are eight uint32s, replies a status, three uint32s and 112 bytes of text.

type request struct {
	op uint32
	a  [7]uint32
}

type reply struct {
	status int32
	a      [3]uint32
	text   [112]byte
}

func serve() {
	logf, _ := os.OpenFile(os.Getenv(envLog), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	w := bufio.NewWriter(logf)
	say := func(format string, args ...any) {
		fmt.Fprintf(w, "%d "+format+"\n", append([]any{os.Getpid()}, args...)...)
		w.Flush()
	}
	pw, ph := 0, 0
	fmt.Sscanf(os.Getenv(envPanel), "%dx%d", &pw, &ph)
	refuse, _ := strconv.Atoi(os.Getenv(envRefuse))
	refuseDevelop, _ := strconv.Atoi(os.Getenv(envNoDev))
	late, _ := strconv.Atoi(os.Getenv(envLate))
	refuseFx, _ := strconv.Atoi(os.Getenv(envNoFx))
	refuseAddon, _ := strconv.Atoi(os.Getenv(envNoAd))
	var addonNums []byte // an add-on look's numbers' buffer, 44 floats
	letGoAt, letGoFlags, letGoQuiet := 0, uint32(0), false
	{
		var q string
		fmt.Sscanf(os.Getenv(envLetGo), "%d:%d:%s", &letGoAt, &letGoFlags, &q)
		letGoQuiet = q == "true"
	}
	addonLooks, gone := 0, false // looks of the program since it was loaded, and whether the meter let it go
	surfaces := os.Getenv(envSurf) == "true"
	surfRefuse, surfState := map[int]int{}, map[int][2]uint32{}
	for _, f := range strings.Split(os.Getenv(envSurfRf), ",") {
		var slot, e int
		if n, _ := fmt.Sscanf(f, "%d:%d", &slot, &e); n == 2 {
			surfRefuse[slot] = e
		}
	}
	for _, f := range strings.Split(os.Getenv(envSurfSt), ",") {
		var slot int
		var s [2]uint32
		if n, _ := fmt.Sscanf(f, "%d:%d:%d", &slot, &s[0], &s[1]); n == 3 {
			surfState[slot] = s
		}
	}
	surfLetGo, _ := strconv.Atoi(os.Getenv(envSurfLG))
	var surfPending [3]bool // the surface slots given for the next frame
	var surfNums [3][]byte  // each one's numbers' buffer
	// surfRecords has a frame's reply say what became of the surfaces given for it, as the helper does, and takes them
	// as drawn.
	surfRecords := func(rep *reply) {
		any := false
		for i := range surfPending {
			any = any || surfPending[i]
		}
		if !any {
			return
		}
		for i := range surfPending {
			w0, w1 := uint32(0), uint32(3)
			if surfPending[i] {
				st := surfState[i]
				w0, w1 = AddonLastUS<<8, st[0]|st[1]<<8
			}
			binary.LittleEndian.PutUint32(rep.text[i*8:], w0)
			binary.LittleEndian.PutUint32(rep.text[i*8+4:], w1)
		}
		surfPending = [3]bool{}
	}
	var fxParams []byte   // the effect numbers' buffer, mapped as the real helper maps it
	var fxItems [4][]byte // each set of items' buffer
	mapped := func(fd int, size int) []byte {
		mem, err := unix.Mmap(fd, 0, size, unix.PROT_READ, unix.MAP_SHARED)
		if err != nil {
			return nil
		}
		return mem
	}
	float0 := func(b []byte) float32 {
		if len(b) < 4 {
			return -1
		}
		return *(*float32)(unsafe.Pointer(&b[0]))
	}
	deferred := 0 // the failure of the frame presented ahead, for the next request
	dieAt := 0
	if b, err := os.ReadFile(os.Getenv(envDie)); err == nil {
		dieAt, _ = strconv.Atoi(strings.TrimSpace(string(b)))
		os.Remove(os.Getenv(envDie))
	}
	var canvas []byte
	presents := 0
	dmaW, dmaH := 0, 0 // the size of the dmabuf YUYV target last made
	const sock = 3
	for {
		var req request
		b := unsafe.Slice((*byte)(unsafe.Pointer(&req)), unsafe.Sizeof(req))
		oob := make([]byte, unix.CmsgSpace(3*4))
		n, oobn, _, _, err := unix.Recvmsg(sock, b, oob, 0)
		if err != nil || n != len(b) {
			return
		}
		var fds []int
		if msgs, err := unix.ParseSocketControlMessage(oob[:oobn]); err == nil {
			for _, m := range msgs {
				if got, err := unix.ParseUnixRights(&m); err == nil {
					fds = append(fds, got...)
				}
			}
		}
		var rep reply
		replyFD := -1
		op := req.op
		if deferred != 0 && (op == 3 || op == 4 || op == 10 || op == 16 || op == 18) {
			rep.status, deferred, op = -int32(deferred), 0, 0
			say("late")
		}
		switch op {
		case 0: // answered with the last frame's failure
		case 1: // hello
			copy(rep.text[:], "Fake GPU")
			say("hello")
		case 2: // display open
			if len(fds) > 0 {
				size, _ := unix.Seek(fds[0], 0, 2)
				if mem, err := unix.Mmap(fds[0], 0, int(size), unix.PROT_READ, unix.MAP_SHARED); err == nil {
					canvas = mem
				}
			}
			rep.a[0], rep.a[1] = uint32(pw), uint32(ph)
			say("open %dx%d fd=%v", req.a[0], req.a[1], len(fds) > 0)
		case 3: // present
			presents++
			if dieAt > 0 && presents >= dieAt {
				say("die")
				os.Exit(1)
			}
			if refuse != 0 {
				rep.status = -int32(refuse)
				say("present refused")
				break
			}
			first := "-"
			if len(canvas) >= 4 {
				first = fmt.Sprintf("%d,%d,%d", canvas[0], canvas[1], canvas[2])
			}
			rep.a[0] = 256
			ahead := ""
			if req.a[0]&3 == 2 {
				ahead, deferred = " ahead", late
			}
			surfRecords(&rep)
			say("present first=%s%s", first, ahead)
		case 4: // present a frame
			say("frame %dx%d layout=%d", req.a[0], req.a[1], req.a[6])
		case 5: // develop
			w, h, mode := int(req.a[0]), int(req.a[1]), req.a[4]
			switch {
			case refuseDevelop != 0:
				rep.status = -int32(refuseDevelop)
				say("develop refused")
			case mode != 2:
				rep.status = -int32(syscall.ENOSYS)
				say("develop mode=%d", mode)
			default:
				// The YUYV target, a dmabuf of the GPU's in the real helper: a memfd of mid-gray
				// here, w*2 bytes a row, passed with the reply only when it is made anew, as there.
				if w != dmaW || h != dmaH {
					fd, err := makeTarget(w, h)
					if err != nil {
						rep.status = -int32(syscall.ENOMEM)
						break
					}
					replyFD, dmaW, dmaH = fd, w, h
					rep.a[0] = 1
				}
				rep.a[1] = uint32(w * 2)
				say("develop %dx%d bpl=%d blue=%d mode=2 fds=%d new=%v", w, h, req.a[2], req.a[3], len(fds), replyFD >= 0)
			}
		case 8: // color
			rep.a[1] = 1
			say("color %d", req.a[0])
		case 9: // lift
			say("lift %d", req.a[0])
		case 16, 18: // present an MM21 or a linear NV12 frame
			name := "mm21"
			if op == 18 {
				name = "nv12"
			}
			say(name+" buf=%dx%d crop=%d,%d %dx%d dst=%d,%d-%d,%d over=%d,%d-%d,%d flags=%d%d%d fds=%d",
				req.a[0]&0xffff, req.a[0]>>16&0x3fff, req.a[1]&0xffff, req.a[1]>>16&0x7fff,
				req.a[2]&0xffff, req.a[2]>>16, req.a[3]&0xffff, req.a[3]>>16, req.a[4]&0xffff, req.a[4]>>16,
				req.a[5]&0xffff, req.a[5]>>16, req.a[6]&0xffff, req.a[6]>>16,
				req.a[0]>>30&1, req.a[0]>>31, req.a[1]>>31, len(fds))
		case 17, 19: // MM21 or NV12 check: the out buffer gets one byte value, the frame's first
			if len(fds) == 2 {
				size, _ := unix.Seek(fds[1], 0, 2)
				if mem, err := unix.Mmap(fds[1], 0, int(size), unix.PROT_READ|unix.PROT_WRITE, unix.MAP_SHARED); err == nil {
					for i := range mem {
						mem[i] = 0xAB
					}
					unix.Munmap(mem)
				}
			}
			say(map[bool]string{false: "mm21check", true: "nv12check"}[op == 19]+" buf=%dx%d crop=%dx%d flags=%d fds=%d", req.a[0]&0xffff, req.a[0]>>16,
				req.a[2]&0xffff, req.a[2]>>16, req.a[3], len(fds))
		case 10: // sync
			say("sync")
		case 11: // an effect program, its source in the fd
			if req.a[1] == 3 {
				addonLooks, gone = 0, false // the meter begins again with a program
			}
			size := 0
			if len(fds) > 0 {
				n, _ := unix.Seek(fds[0], 0, 2)
				size = int(n)
			}
			if refuseFx != 0 {
				rep.status = -int32(refuseFx)
				copy(rep.text[:], "0:1: error: fake compiler complaint")
				say("fxprogram refused")
				break
			}
			say("fxprogram slot=%d kind=%d bytes=%d", req.a[0], req.a[1], size)
		case 12: // an effect texture
			say("fxtexture slot=%d %dx%d smooth=%d fd=%v", req.a[0], req.a[1], req.a[2], req.a[3], len(fds) > 0)
		case 13: // an effect present
			n := int(req.a[2])
			if len(fds) > 0 && n > 0 {
				fxParams = mapped(fds[0], n*16)
			}
			surfRecords(&rep)
			say("fxpresent program=%d n=%d kept=%v every=%d for=%d fd=%v p0=%g reads=%d tag=%d", req.a[1], n, req.a[0]&1 != 0, req.a[4], req.a[5], len(fds) > 0, float0(fxParams), req.a[3], req.a[6])
		case 15: // effect items
			set, count := int(req.a[4]), int(req.a[1])
			if set < len(fxItems) && len(fds) > 0 && req.a[5]&1 != 0 && count > 0 {
				fxItems[set] = mapped(fds[0], count*12*4)
			}
			var item0 float32 = -1
			if set < len(fxItems) {
				item0 = float0(fxItems[set])
			}
			say("fxitems program=%d count=%d reads=%d set=%d fd=%v item0=%g", req.a[0], count, req.a[3], set, len(fds) > 0 && req.a[5]&1 != 0, item0)
		case 20: // an add-on's look, as the helper clamps what it clamps
			addonLooks++
			if gone {
				rep.status = -int32(syscall.ECANCELED)
				rep.a[2] = letGoFlags | AddonLastUS<<8
				say("fxaddon let go")
				break
			}
			if len(fds) > 0 {
				if size, _ := unix.Seek(fds[0], 0, 2); size >= 44*4 {
					addonNums = mapped(fds[0], 44*4)
				}
			}
			every, dur := req.a[4], req.a[5]
			if every != 0 {
				every = max(every, 33)
				dur = min(dur, 300)
			} else {
				dur = 0
			}
			rep.a[0], rep.a[1] = every, dur
			rep.a[2] = AddonLastUS << 8
			if letGoAt > 0 && addonLooks == letGoAt {
				if !letGoQuiet {
					rep.a[2] |= letGoFlags
				}
				gone = true
			}
			f := func(i int) float32 {
				if len(addonNums) < (i+1)*4 {
					return -1
				}
				return *(*float32)(unsafe.Pointer(&addonNums[i*4]))
			}
			if refuseAddon != 0 {
				rep.status = -int32(refuseAddon)
				copy(rep.text[:], "an add-on's look outside the limits")
				say("fxaddon refused")
				break
			}
			say("fxaddon program=%d rect=%d,%d,%d,%d kept=%v every=%d for=%d reads=%d fd=%v time=%g level=%g phase=%g fade=%g beat=%g flash=%g b0=%g b17=%g p0=%g p15=%g",
				req.a[1], req.a[2]&0xffff, req.a[2]>>16, req.a[3]&0xffff, req.a[3]>>16, req.a[0]&1 != 0, every, dur, req.a[6], len(fds) > 0,
				f(0), f(1), f(2), f(3), f(4), f(5), f(8), f(25), f(28), f(43))
		case 21: // a surface for the next frame, or (a[0] 0x100) none of them
			slot := int(req.a[0] & 0xff)
			switch {
			case !surfaces:
				rep.status = -int32(syscall.ENOSYS)
				say("surface unsupported")
			case req.a[0] == 0x100:
				surfPending = [3]bool{}
				rep.a = [3]uint32{3, 360000, 8000}
				say("surfaceclear")
			case surfRefuse[slot] != 0:
				rep.status = -int32(surfRefuse[slot])
				say("surface slot=%d refused", slot)
			case surfLetGo == slot+1:
				rep.status = -int32(syscall.ECANCELED)
				rep.a[2] = letGoFlags | AddonLastUS<<8
				say("surface slot=%d let go", slot)
			default:
				if len(fds) > 0 {
					if size, _ := unix.Seek(fds[0], 0, 2); size >= 44*4 {
						surfNums[slot] = mapped(fds[0], 44*4)
					}
				}
				every, dur := req.a[4], min(req.a[5], 300)
				if every != 0 {
					every = max(every, 33)
				}
				rep.a[0], rep.a[1], rep.a[2] = every, dur, AddonLastUS<<8
				surfPending[slot] = true
				f := func(i int) float32 {
					if len(surfNums[slot]) < (i+1)*4 {
						return -1
					}
					return *(*float32)(unsafe.Pointer(&surfNums[slot][i*4]))
				}
				say("surface slot=%d program=%d rect=%d,%d,%d,%d every=%d for=%d reads=%d fd=%v time=%g p0=%g",
					slot, req.a[1], req.a[2]&0xffff, req.a[2]>>16, req.a[3]&0xffff, req.a[3]>>16, every, dur, req.a[6], len(fds) > 0, f(0), f(28))
			}
		default:
			rep.status = -int32(syscall.ENOSYS)
		}
		for _, fd := range fds {
			unix.Close(fd)
		}
		rb := unsafe.Slice((*byte)(unsafe.Pointer(&rep)), unsafe.Sizeof(rep))
		var rights []byte
		if replyFD >= 0 {
			rights = unix.UnixRights(replyFD)
		}
		err = unix.Sendmsg(sock, rb, rights, nil, 0)
		if replyFD >= 0 {
			unix.Close(replyFD)
		}
		if err != nil {
			return
		}
	}
}

// makeTarget is a w x h YUYV picture of mid-gray in a memfd, standing in for the GPU's dmabuf.
func makeTarget(w, h int) (int, error) {
	fd, err := unix.MemfdCreate("fake-gpu-yuyv", unix.MFD_CLOEXEC)
	if err != nil {
		return -1, err
	}
	pic := make([]byte, w*h*2)
	for i := range pic {
		pic[i] = 128
	}
	if _, err := unix.Write(fd, pic); err != nil {
		unix.Close(fd)
		return -1, err
	}
	return fd, nil
}

// check is the fake helper as `techo5-gpu --check-shader`: it reads the request on its standard input, writes
// what it was asked to the log (the request's own fields, so a test sees what the other side sent), and
// answers as Config.Check says.
func check() {
	// The descriptors it has, before it opens any: what it was given and nothing else.
	var open []string
	for fd := 0; fd < 256; fd++ {
		var st syscall.Stat_t
		if syscall.Fstat(fd, &st) == nil {
			target, _ := os.Readlink("/proc/self/fd/" + strconv.Itoa(fd))
			open = append(open, strconv.Itoa(fd)+"="+filepath.Base(target))
		}
	}
	in, _ := io.ReadAll(os.Stdin)
	head, rest, _ := strings.Cut(string(in), "source ")
	var w, h, a, b, c, n int
	fmt.Sscanf(head, "techo5-check-shader 1\nside %d %d\nlimit %d %d %d\n", &w, &h, &a, &b, &c)
	nstr, src, _ := strings.Cut(rest, "\n")
	n, _ = strconv.Atoi(nstr)
	first, _, _ := strings.Cut(src, "\n")
	if f, err := os.OpenFile(os.Getenv(envLog), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644); err == nil {
		_, cacheOff := os.LookupEnv("MESA_SHADER_CACHE_DISABLE")
		cwd, _ := os.Getwd()
		fmt.Fprintf(f, "%d check side=%dx%d limit=%d,%d,%d source=%d got=%d first=%q cwd=%s cache_disabled=%v node_env=%q fds=%q\n",
			os.Getpid(), w, h, a, b, c, n, len(src), first, cwd, cacheOff, os.Getenv("TECHO5_CHECK_NODE_FD"), strings.Join(open, ","))
		f.Close()
	}
	line := func(code int, format string, args ...any) {
		fmt.Printf(format+"\n", args...)
		os.Exit(code)
	}
	switch os.Getenv(envCheck) {
	case "", "ok":
		line(0, "ok\ttypical_us=1200\tmax_us=3400\tidle_us=150\tdraws=285\trenderer=Fake GPU")
	case "busy":
		time.Sleep(400 * time.Millisecond)
		line(0, "ok\ttypical_us=1200\tmax_us=3400\tidle_us=150\tdraws=285\trenderer=Fake GPU")
	case "rules":
		line(10, "refused\tdetail=line 3: \"while\" is not allowed\trenderer=")
	case "compiler":
		line(11, "refused\tdetail=0:2(15): error: `x' undeclared\trenderer=Fake GPU")
	case "slow-median":
		line(12, "slow\ttypical_us=9100\tmax_us=9800\tidle_us=150\tdraws=285\tlimit=median\tdetail=a typical draw takes 9100 us, over 8000\trenderer=Fake GPU")
	case "slow-max":
		line(12, "slow\ttypical_us=1200\tmax_us=21000\tidle_us=150\tdraws=285\tlimit=max\tdetail=the slowest point takes 21000 us, over 16000\trenderer=Fake GPU")
	case "slow-total":
		line(12, "slow\ttypical_us=2000\tmax_us=2200\tidle_us=150\tdraws=40\tlimit=total\tdetail=the draws took over 3000 ms together\trenderer=Fake GPU")
	case "nogpu":
		line(13, "failed\tdetail=no GL ES 2 context to draw with\trenderer=")
	case "input":
		line(2, "failed\tdetail=the request does not begin as one\trenderer=")
	case "crash":
		syscall.Kill(os.Getpid(), syscall.SIGKILL)
		select {}
	case "exit9":
		os.Exit(9)
	case "stderr":
		os.Stderr.Write(bytes.Repeat([]byte("e"), 100<<10))
		os.Exit(9)
	case "garbage":
		line(0, "hello, this is not an answer")
	case "mismatch":
		line(0, "refused\tdetail=but it exits with 0\trenderer=Fake GPU")
	case "old":
		os.Exit(0)
	case "hang":
		time.Sleep(time.Hour)
	case "huge":
		os.Stdout.Write(bytes.Repeat([]byte("a"), 1<<20))
		os.Exit(0)
	}
	os.Exit(1)
}
