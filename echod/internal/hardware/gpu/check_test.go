//go:build linux

package gpu_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/HuskerMinion/techo5/echod/internal/hardware/gpu"
	"github.com/HuskerMinion/techo5/echod/internal/hardware/gpu/gputest"
)

// The helper is the test binary itself, run as `--check-shader` (gputest.Main), which says what its Config says.

func check(t *testing.T, cfg gputest.Config, lim gpu.CheckLimits) (*gputest.Log, gpu.CheckResult, *gpu.CheckError) {
	t.Helper()
	log := gputest.Use(t, cfg)
	res, err := gpu.CheckShader(context.Background(), addonShade, lim)
	if err == nil {
		return log, res, nil
	}
	var ce *gpu.CheckError
	if !errors.As(err, &ce) {
		t.Fatalf("CheckShader: %v, which is not a *CheckError", err)
	}
	return log, res, ce
}

func TestCheckShaderPassesWhatTheHelperPasses(t *testing.T) {
	log, res, err := check(t, gputest.Config{}, gpu.CheckLimits{})
	if err != nil {
		t.Fatal(err)
	}
	if res.Typical != 1200*time.Microsecond || res.Max != 3400*time.Microsecond || res.Idle != 150*time.Microsecond || res.Draws != 285 || res.Renderer != "Fake GPU" {
		t.Errorf("result %+v", res)
	}
	lines := log.Ops("check")
	if len(lines) != 1 {
		t.Fatalf("log %q, want one check", log.Lines())
	}
	want := fmt.Sprintf("side=600x600 limit=8000,16000,3000 source=%d got=%d first=%q cwd=/ cache_disabled=true", len(addonShade), len(addonShade), strings.TrimSuffix(addonShade, "\n"))
	if !strings.Contains(lines[0], want) {
		t.Errorf("the helper was asked %q, want it to hold %q", lines[0], want)
	}
	// Not the screen's helper: no hello, no display.
	if n := len(log.Ops("hello")); n != 0 {
		t.Errorf("%d hello: the screen's helper was started for a check", n)
	}
}

// inheritedFDs are the descriptors this process itself holds without close-on-exec (3 and up): what any child of it
// has, whatever os/exec does (a test run under flock has the lock's). The helper closes them itself, first thing
// (check_close_others in techo5-gpu.c, which test_check holds to it); here it is what the daemon adds that is looked at.
func inheritedFDs() map[int]bool {
	out := map[int]bool{}
	for fd := 3; fd < 256; fd++ {
		if flags, _, errno := syscall.Syscall(syscall.SYS_FCNTL, uintptr(fd), syscall.F_GETFD, 0); errno == 0 && flags&syscall.FD_CLOEXEC == 0 {
			out[fd] = true
		}
	}
	return out
}

// The node the daemon opens for the check is the one descriptor it adds to the check's own three, at 3 as the
// environment says; with none given, it adds none and sets no variable.
func TestCheckShaderIsGivenTheNodeAndNothingElse(t *testing.T) {
	devnull, err := os.OpenFile(os.DevNull, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer devnull.Close()
	for _, c := range []struct {
		name string
		node *os.File
		env  string
	}{
		{"a node given", devnull, "3"},
		{"none given", nil, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			log := gputest.Use(t, gputest.Config{})
			defer gpu.SetCheckCred(nil, c.node)()
			inherited := inheritedFDs()
			if _, err := gpu.CheckShader(context.Background(), addonShade, gpu.CheckLimits{}); err != nil {
				t.Fatal(err)
			}
			lines := log.Ops("check")
			if len(lines) != 1 {
				t.Fatalf("log %q", log.Lines())
			}
			m := regexp.MustCompile(`node_env="([^"]*)" fds="([^"]*)"`).FindStringSubmatch(lines[0])
			if m == nil {
				t.Fatalf("%q does not say its descriptors", lines[0])
			}
			have := map[int]string{}
			for _, f := range strings.Split(m[2], ",") {
				k, v, _ := strings.Cut(f, "=")
				n, _ := strconv.Atoi(k)
				have[n] = v
			}
			want := map[int]bool{0: true, 1: true, 2: true}
			for fd := range inherited {
				want[fd] = true
			}
			if c.node != nil {
				want[3] = true
				if have[3] != "null" {
					t.Errorf("descriptor 3 is %q, want the node (null here)", have[3])
				}
			}
			for fd := range have {
				// The Go runtime of the stand-in (it is a Go program) has its poller and its cgroup file open.
				if strings.HasPrefix(have[fd], "anon_inode:") || have[fd] == "cpu.max" {
					continue
				}
				if !want[fd] {
					t.Errorf("the check has descriptor %d=%s, which the daemon did not give it (%v inherited)", fd, have[fd], inherited)
				}
			}
			for fd := range want {
				if _, ok := have[fd]; !ok {
					t.Errorf("the check has no descriptor %d", fd)
				}
			}
			if m[1] != c.env {
				t.Errorf("the check has the variable %q, want %q", m[1], c.env)
			}
		})
	}
}

func TestCheckShaderSendsTheLimitsItIsGiven(t *testing.T) {
	log, _, err := check(t, gputest.Config{}, gpu.CheckLimits{W: 200, H: 100, Median: 5 * time.Millisecond, Max: 9 * time.Millisecond, Probe: 2 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	if l := log.Ops("check"); len(l) != 1 || !strings.Contains(l[0], "side=200x100 limit=5000,9000,2000 ") {
		t.Errorf("log %q", l)
	}
}

func TestCheckShaderSaysWhatWentWrong(t *testing.T) {
	for _, c := range []struct {
		mode   string
		want   error
		stage  string
		limit  string
		detail string // part of what it says
		exit   int
		sig    syscall.Signal
	}{
		{mode: "rules", want: gpu.ErrShaderRefused, stage: "rules", detail: `line 3: "while" is not allowed`, exit: 10},
		{mode: "compiler", want: gpu.ErrShaderRefused, stage: "compiler", detail: "undeclared", exit: 11},
		{mode: "slow-median", want: gpu.ErrShaderTooSlow, limit: "median", detail: "9100 us", exit: 12},
		{mode: "slow-max", want: gpu.ErrShaderTooSlow, limit: "max", detail: "21000 us", exit: 12},
		{mode: "slow-total", want: gpu.ErrShaderTooSlow, limit: "total", detail: "together", exit: 12},
		{mode: "nogpu", want: gpu.ErrCheckUnavailable, detail: "no GL", exit: 13},
		{mode: "input", want: gpu.ErrCheckInput, detail: "does not begin", exit: 2},
		{mode: "crash", want: gpu.ErrCheckCrashed, exit: -1, sig: syscall.SIGKILL},
		{mode: "exit9", want: gpu.ErrCheckCrashed, exit: 9},
		{mode: "garbage", want: gpu.ErrCheckCrashed, exit: 0},
		{mode: "mismatch", want: gpu.ErrCheckCrashed, exit: 0},
		{mode: "old", want: gpu.ErrCheckHelperOld, exit: 0},
	} {
		t.Run(c.mode, func(t *testing.T) {
			_, res, ce := check(t, gputest.Config{Check: c.mode}, gpu.CheckLimits{})
			if ce == nil {
				t.Fatalf("passed, want %v", c.want)
			}
			if !errors.Is(ce, c.want) {
				t.Fatalf("%v, want %v", ce, c.want)
			}
			// Not any of the others
			for _, other := range []error{gpu.ErrShaderRefused, gpu.ErrShaderTooSlow, gpu.ErrCheckCrashed, gpu.ErrCheckTimeout, gpu.ErrCheckHelperOld, gpu.ErrCheckUnavailable, gpu.ErrCheckBusy, gpu.ErrCheckInput} {
				if other != c.want && errors.Is(ce, other) {
					t.Errorf("%v is also %v", ce, other)
				}
			}
			if ce.Stage != c.stage || ce.Result.Limit != c.limit || ce.Exit != c.exit || ce.Signal != c.sig {
				t.Errorf("stage %q limit %q exit %d signal %v, want %q %q %d %v", ce.Stage, ce.Result.Limit, ce.Exit, ce.Signal, c.stage, c.limit, c.exit, c.sig)
			}
			if !strings.Contains(ce.Result.Detail+ce.Msg, c.detail) {
				t.Errorf("says %q and %q, want it to hold %q", ce.Result.Detail, ce.Msg, c.detail)
			}
			// What the helper said of a program it answered for comes with the error, and nothing else is made up.
			if res != ce.Result {
				t.Errorf("a result of %+v with the error's %+v", res, ce.Result)
			}
			if c.want == gpu.ErrShaderTooSlow && (ce.Result.Typical == 0 || ce.Result.Max == 0) {
				t.Errorf("a slow program's times are not said: %+v", ce.Result)
			}
		})
	}
}

// The first thing of an error is what it says, for the log.
func TestCheckErrorsReadAsSentences(t *testing.T) {
	_, _, ce := check(t, gputest.Config{Check: "slow-max"}, gpu.CheckLimits{})
	if s := ce.Error(); !strings.Contains(s, "too slow") || !strings.Contains(s, "max limit") || !strings.Contains(s, "21000 us") {
		t.Errorf("%q", s)
	}
	_, _, ce = check(t, gputest.Config{Check: "crash"}, gpu.CheckLimits{})
	if s := ce.Error(); !strings.Contains(s, "crashed") || !strings.Contains(s, "signal 9") {
		t.Errorf("%q", s)
	}
}

// A process that does not finish is ended, whole, and says it was.
func TestCheckShaderEndsAProcessThatDoesNotFinish(t *testing.T) {
	start := time.Now()
	log, _, ce := check(t, gputest.Config{Check: "hang"}, gpu.CheckLimits{Timeout: 300 * time.Millisecond})
	if ce == nil || !errors.Is(ce, gpu.ErrCheckTimeout) {
		t.Fatalf("%v, want a timeout", ce)
	}
	if d := time.Since(start); d < 300*time.Millisecond || d > 5*time.Second {
		t.Errorf("took %v, want about the 300 ms it was given", d)
	}
	l := log.Ops("check")
	if len(l) != 1 {
		t.Fatalf("log %q", log.Lines())
	}
	if !gputest.Gone(pid(t, l[0])) {
		t.Error("the process that did not finish is still there")
	}
}

// The caller's own deadline or cancellation ends it too, and is not taken for the helper's fault.
func TestCheckShaderIsEndedWithItsContext(t *testing.T) {
	log := gputest.Use(t, gputest.Config{Check: "hang"})
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(200*time.Millisecond, cancel)
	_, err := gpu.CheckShader(ctx, addonShade, gpu.CheckLimits{})
	if !errors.Is(err, context.Canceled) || errors.Is(err, gpu.ErrCheckTimeout) || errors.Is(err, gpu.ErrCheckCrashed) {
		t.Fatalf("%v, want the context's own error", err)
	}
	if l := log.Ops("check"); len(l) != 1 || !gputest.Gone(pid(t, l[0])) {
		t.Errorf("log %q: the process is not gone", log.Lines())
	}
}

// What a helper says is read up to a limit, and one that says more is ended.
func TestCheckShaderBoundsWhatItReads(t *testing.T) {
	log, _, ce := check(t, gputest.Config{Check: "huge"}, gpu.CheckLimits{})
	if ce == nil || !errors.Is(ce, gpu.ErrCheckCrashed) || !strings.Contains(ce.Msg, fmt.Sprintf("more than %d bytes", gpu.CheckOutMax)) {
		t.Fatalf("%v, want a crash for saying too much", ce)
	}
	if l := log.Ops("check"); len(l) != 1 || !gputest.Gone(pid(t, l[0])) {
		t.Errorf("the process that said too much is not gone: %q", log.Lines())
	}
	_, _, ce = check(t, gputest.Config{Check: "stderr"}, gpu.CheckLimits{})
	if ce == nil || !errors.Is(ce, gpu.ErrCheckCrashed) {
		t.Fatalf("%v, want a crash", ce)
	}
	if len(ce.Stderr) != gpu.CheckErrMax || len(ce.Error()) > gpu.CheckErrMax+400 {
		t.Errorf("kept %d bytes of 100 KiB of standard error (the limit is %d), and the error is %d long", len(ce.Stderr), gpu.CheckErrMax, len(ce.Error()))
	}
}

// A helper that has no --check-shader in it is not run: it would take the GPU and wait for a socket.
func TestCheckShaderDoesNotRunAnOldHelper(t *testing.T) {
	log := gputest.Use(t, gputest.Config{})
	dir := t.TempDir()
	marker := filepath.Join(dir, "ran")
	old := filepath.Join(dir, "techo5-gpu")
	if err := os.WriteFile(old, []byte("#!/bin/sh\ntouch "+marker+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	gpu.SetHelperPath(old)
	_, err := gpu.CheckShader(context.Background(), addonShade, gpu.CheckLimits{})
	if !errors.Is(err, gpu.ErrCheckHelperOld) {
		t.Fatalf("%v, want ErrCheckHelperOld", err)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Error("the old helper was run")
	}
	if n := len(log.Lines()); n != 0 {
		t.Errorf("log %q", log.Lines())
	}
	// The same file as a helper that has the flag (a new build, which is a different file now): run.
	if err := os.WriteFile(old, []byte("#!/bin/sh\n# "+gpu.CheckFlag+"\ntouch "+marker+"\necho 'ok\ttypical_us=1\tmax_us=2\tidle_us=0\tdraws=3\trenderer=x'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	res, err := gpu.CheckShader(context.Background(), addonShade, gpu.CheckLimits{})
	if err != nil || res.Draws != 3 {
		t.Fatalf("%+v %v: a helper that knows the flag is run", res, err)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Error("the new helper was not run")
	}
}

func TestCheckShaderWithNoHelper(t *testing.T) {
	gputest.Use(t, gputest.Config{})
	gpu.SetHelperPath("/nonexistent/techo5-gpu")
	_, err := gpu.CheckShader(context.Background(), addonShade, gpu.CheckLimits{})
	if !errors.Is(err, gpu.ErrCheckUnavailable) {
		t.Fatalf("%v, want ErrCheckUnavailable", err)
	}
}

// Only one check runs; the next is told so, at once, and one after it is fine.
func TestCheckShaderOneAtATime(t *testing.T) {
	log := gputest.Use(t, gputest.Config{Check: "busy"})
	done := make(chan error, 1)
	go func() {
		_, err := gpu.CheckShader(context.Background(), addonShade, gpu.CheckLimits{})
		done <- err
	}()
	for i := 0; len(log.Ops("check")) == 0; i++ {
		if i > 300 {
			t.Fatal("the first check did not start")
		}
		time.Sleep(10 * time.Millisecond)
	}
	start := time.Now()
	_, err := gpu.CheckShader(context.Background(), addonShade, gpu.CheckLimits{})
	if !errors.Is(err, gpu.ErrCheckBusy) {
		t.Fatalf("a second check while one runs: %v, want ErrCheckBusy", err)
	}
	if d := time.Since(start); d > 100*time.Millisecond {
		t.Errorf("it waited %v to say so", d)
	}
	if err := <-done; err != nil {
		t.Fatalf("the first check: %v", err)
	}
	if n := len(log.Ops("check")); n != 1 {
		t.Errorf("%d processes started, want 1", n)
	}
	if _, err := gpu.CheckShader(context.Background(), addonShade, gpu.CheckLimits{}); err != nil {
		t.Errorf("a check after it: %v", err)
	}
}

// What the helper would refuse as a request is not sent.
func TestCheckShaderDoesNotSendWhatIsNoRequest(t *testing.T) {
	log := gputest.Use(t, gputest.Config{})
	for name, c := range map[string]struct {
		src string
		lim gpu.CheckLimits
	}{
		"no source":         {"", gpu.CheckLimits{}},
		"too long a source": {strings.Repeat(" ", gpu.AddonSrcMax+1), gpu.CheckLimits{}},
		"a wide picture":    {addonShade, gpu.CheckLimits{W: gpu.AddonSideMax + 1, H: 10}},
		"a tall picture":    {addonShade, gpu.CheckLimits{W: 10, H: gpu.AddonSideMax + 1}},
		"a negative width":  {addonShade, gpu.CheckLimits{W: -1, H: 10}},
		"a negative limit":  {addonShade, gpu.CheckLimits{Median: -time.Second}},
		"a tiny probe":      {addonShade, gpu.CheckLimits{Probe: time.Microsecond}},
		"a limit of 1 ns":   {addonShade, gpu.CheckLimits{Max: time.Nanosecond}},
	} {
		_, err := gpu.CheckShader(context.Background(), c.src, c.lim)
		if !errors.Is(err, gpu.ErrCheckInput) {
			t.Errorf("%s: %v, want ErrCheckInput", name, err)
		}
	}
	// The biggest source and picture there are, are taken
	big := (addonShade + strings.Repeat("// padding\n", 1000))[:gpu.AddonSrcMax]
	if _, err := gpu.CheckShader(context.Background(), big, gpu.CheckLimits{W: gpu.AddonSideMax, H: gpu.AddonSideMax}); err != nil {
		t.Errorf("a source of %d bytes over %dx%d: %v", gpu.AddonSrcMax, gpu.AddonSideMax, gpu.AddonSideMax, err)
	}
	if n := len(log.Ops("check")); n != 1 {
		t.Errorf("%d processes for the one request that was a request", n)
	}
}

// The check runs beside the screen's helper and does not touch it.
func TestCheckShaderLeavesTheScreensHelperAlone(t *testing.T) {
	log, d := openAddonDisplay(t, gputest.Config{Check: "crash"})
	if _, err := gpu.CheckShader(context.Background(), addonShade, gpu.CheckLimits{}); !errors.Is(err, gpu.ErrCheckCrashed) {
		t.Fatalf("%v, want a crash", err)
	}
	if err := d.Present(nil); err != nil {
		t.Fatalf("a present after the check crashed: %v", err)
	}
	if n := len(log.Ops("hello")); n != 1 {
		t.Errorf("%d helpers started, want the one the screen has", n)
	}
	if h, c := log.Ops("hello"), log.Ops("check"); len(h) != 1 || len(c) != 1 || pid(t, h[0]) == pid(t, c[0]) {
		t.Errorf("the check ran in the screen's helper: %q %q", h, c)
	}
}

func TestCheckCredentialIsAUserThatOwnsNothing(t *testing.T) {
	users := map[string]*user.User{
		"techo5-video": {Uid: "401", Gid: "401"},
		"nobody":       {Uid: "65534", Gid: "65534"},
		"rooty":        {Uid: "0", Gid: "0"},
		"nogroup":      {Uid: "500", Gid: "0"},
		"nonnumeric":   {Uid: "x", Gid: "y"},
	}
	lookup := func(name string) (*user.User, error) {
		if u, ok := users[name]; ok {
			return u, nil
		}
		return nil, user.UnknownUserError(name)
	}
	node := gpu.NewNodeAccess
	at := func(path string, gid uint32, world bool) gpu.NodeAccess { return gpu.NewNodeAt(path, gid, world) }
	for _, c := range []struct {
		name    string
		euid    int
		users   []string
		nodes   []gpu.NodeAccess
		deny    []string // the nodes the daemon cannot open either
		wantUID uint32
		groups  []uint32
		err     bool
		none    bool   // no credential: runs as itself
		given   string // the node the daemon opens and gives, when it does
	}{
		{name: "not root: as itself", euid: 1000, users: []string{"nobody"}, none: true},
		{name: "the first user there is", euid: 0, users: []string{"techo5-gpucheck", "techo5-video", "nobody"}, nodes: []gpu.NodeAccess{node(44, false)}, wantUID: 401, groups: []uint32{44}},
		{name: "an older image has nobody", euid: 0, users: []string{"techo5-video2", "nobody"}, nodes: []gpu.NodeAccess{node(44, false)}, wantUID: 65534, groups: []uint32{44}},
		{name: "a node anyone may open needs no group and no descriptor", euid: 0, users: []string{"nobody"}, nodes: []gpu.NodeAccess{node(0, true)}, wantUID: 65534},
		{name: "no node at all: nothing to give", euid: 0, users: []string{"nobody"}, wantUID: 65534},
		{name: "a node that is root's alone is opened by the daemon and given", euid: 0, users: []string{"nobody"},
			nodes: []gpu.NodeAccess{at("/dev/dri/renderD128", 0, false)}, wantUID: 65534, given: "/dev/dri/renderD128"},
		{name: "the first node the daemon can open", euid: 0, users: []string{"nobody"},
			nodes: []gpu.NodeAccess{at("/dev/dri/renderD128", 0, false), at("/dev/dri/renderD129", 0, false)}, deny: []string{"/dev/dri/renderD128"},
			wantUID: 65534, given: "/dev/dri/renderD129"},
		{name: "a node of a group is still the group's way, no descriptor", euid: 0, users: []string{"nobody"},
			nodes: []gpu.NodeAccess{at("/dev/dri/renderD128", 0, false), at("/dev/dri/renderD129", 44, false)}, wantUID: 65534, groups: []uint32{44}},
		{name: "a node that not even the daemon can open", euid: 0, users: []string{"nobody"},
			nodes: []gpu.NodeAccess{at("/dev/dri/renderD128", 0, false)}, deny: []string{"/dev/dri/renderD128"}, err: true},
		{name: "never root", euid: 0, users: []string{"rooty"}, err: true},
		{name: "never gid 0", euid: 0, users: []string{"nogroup"}, err: true},
		{name: "not numbers", euid: 0, users: []string{"nonnumeric"}, err: true},
		{name: "no user", euid: 0, users: []string{"nobody2"}, err: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			opened := ""
			open := func(path string) (*os.File, error) {
				if slices.Contains(c.deny, path) {
					return nil, &os.PathError{Op: "open", Path: path, Err: syscall.EACCES}
				}
				opened = path
				return os.Open(os.DevNull)
			}
			cred, f, err := gpu.CheckCredFor(c.euid, c.users, lookup, c.nodes, open)
			if f != nil {
				defer f.Close()
			}
			switch {
			case c.err:
				if !errors.Is(err, gpu.ErrCheckUnavailable) || cred != nil || f != nil {
					t.Fatalf("%+v %v %v, want ErrCheckUnavailable", cred, f, err)
				}
				if len(c.deny) > 0 && !strings.Contains(err.Error(), "permission denied") {
					t.Errorf("%q does not say why the daemon could not open it", err)
				}
			case err != nil:
				t.Fatal(err)
			case c.none:
				if cred != nil || f != nil {
					t.Fatalf("%+v %v, want none", cred, f)
				}
			default:
				if cred == nil || cred.Uid != c.wantUID || cred.Gid != c.wantUID || fmt.Sprint(cred.Groups) != fmt.Sprint(c.groups) {
					t.Fatalf("%+v, want %d with groups %v", cred, c.wantUID, c.groups)
				}
			}
			if c.given != "" && (f == nil || opened != c.given) {
				t.Errorf("the node given is %v (opened %q), want %s", f, opened, c.given)
			}
			if c.given == "" && f != nil {
				t.Errorf("a descriptor was given: %v", f)
			}
		})
	}
}

func TestParseCheckLine(t *testing.T) {
	good := "ok\ttypical_us=12\tmax_us=34\tidle_us=5\tdraws=285\trenderer=llvmpipe (LLVM 22.1.3, 256 bits)\tnode=given"
	v, r, ok := gpu.ParseCheckLine(good)
	if r.Node != "given" {
		t.Errorf("the node is %q", r.Node)
	}
	if !ok || v != "ok" || r.Typical != 12*time.Microsecond || r.Max != 34*time.Microsecond || r.Idle != 5*time.Microsecond || r.Draws != 285 || r.Renderer != "llvmpipe (LLVM 22.1.3, 256 bits)" {
		t.Errorf("%q: %q %+v %v", good, v, r, ok)
	}
	if v, r, ok := gpu.ParseCheckLine("slow\tlimit=max\tdetail=a: b = c\trenderer="); !ok || v != "slow" || r.Limit != "max" || r.Detail != "a: b = c" || r.Renderer != "" {
		t.Errorf("a detail that has = in it: %q %+v %v", v, r, ok)
	}
	if v, _, ok := gpu.ParseCheckLine("failed"); !ok || v != "failed" {
		t.Errorf("a bare verdict: %q %v", v, ok)
	}
	for _, bad := range []string{"", "hello", "OK", "ok\ttypical_us=x", "ok\ttypical_us=-1", "ok\tdraws=1.5", "ok\tnoequals", "ok extra"} {
		if v, _, ok := gpu.ParseCheckLine(bad); ok {
			t.Errorf("%q is taken as a %q", bad, v)
		}
	}
}

// The search of a binary for the flag finds it wherever it is, across the chunks it is read in.
func TestReaderHasFindsAFlagAnywhere(t *testing.T) {
	needle := []byte(gpu.CheckFlag)
	for _, at := range []int{0, 1, 100, 64<<10 - 5, 64 << 10, 64<<10 + 3, 200 << 10, 200<<10 + 7} {
		b := make([]byte, 300<<10)
		copy(b[at:], needle)
		if ok, err := gpu.ReaderHas(&stepReader{b: b, step: 7}, needle); !ok || err != nil {
			t.Errorf("a flag at %d: %v %v", at, ok, err)
		}
		if ok, _ := gpu.ReaderHas(strings.NewReader(string(b)), needle); !ok {
			t.Errorf("a flag at %d, read whole", at)
		}
	}
	if ok, _ := gpu.ReaderHas(strings.NewReader(strings.Repeat("--check-shade ", 20000)), needle); ok {
		t.Error("found a flag that is not there")
	}
}

// stepReader gives step bytes at most at a read.
type stepReader struct {
	b    []byte
	step int
}

func (r *stepReader) Read(p []byte) (int, error) {
	if len(r.b) == 0 {
		return 0, io.EOF
	}
	n := copy(p[:min(len(p), r.step)], r.b)
	r.b = r.b[n:]
	return n, nil
}

// ---- what this side and the helper's C each say a figure is is one number ----

// helperDefines reads the #defines and the enum of CHECK_* of the helper's source.
func helperDefines(t *testing.T) map[string]int {
	t.Helper()
	src, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "tools", "gpu", "techo5-gpu.c"))
	if err != nil {
		t.Skipf("the helper's source is not here: %v", err)
	}
	c := map[string]int{}
	for _, m := range regexp.MustCompile(`(?m)^#define\s+(ADDON_\w+|CHECK_\w+)\s+(\d+)\b`).FindAllStringSubmatch(string(src), -1) {
		c[m[1]], _ = strconv.Atoi(m[2])
	}
	enum := regexp.MustCompile(`enum \{ (CHECK_OK = [^}]*)\};`).FindStringSubmatch(string(src))
	if enum == nil {
		t.Fatal("the enum of CHECK_* exit statuses is not in the helper's source")
	}
	for _, m := range regexp.MustCompile(`(CHECK_\w+) = (\d+)`).FindAllStringSubmatch(enum[1], -1) {
		c[m[1]], _ = strconv.Atoi(m[2])
	}
	return c
}

func TestCheckExitStatusesAreTheHelpers(t *testing.T) {
	c := helperDefines(t)
	seen := map[int]string{}
	for name, want := range gpu.CheckExits {
		got, ok := c[name]
		if !ok {
			t.Errorf("%s is not in the helper", name)
		} else if got != want {
			t.Errorf("%s is %d in the helper and %d here", name, got, want)
		}
		if other, dup := seen[want]; dup {
			t.Errorf("%s and %s are both exit status %d", name, other, want)
		}
		seen[want] = name
	}
	if len(c) < 10 {
		t.Errorf("only %d constants read from the helper", len(c))
	}
}

func TestMeterFiguresAreTheHelpers(t *testing.T) {
	c := helperDefines(t)
	for name, want := range map[string]int{
		"ADDON_BUDGET_US":   int(gpu.AddonBudget / time.Microsecond),
		"ADDON_SLOW_COUNT":  gpu.AddonSlowCount,
		"ADDON_SLOW_WINDOW": gpu.AddonSlowWindow,
		"ADDON_HARD_US":     int(gpu.AddonHardLimit / time.Microsecond),
		"ADDON_F_SLOW":      int(gpu.AddonFlagSlow),
		"ADDON_F_HARD":      int(gpu.AddonFlagHard),
		"ADDON_LAST_SHIFT":  8,
		"ADDON_SIDE_MAX":    gpu.CheckSide,
	} {
		if got, ok := c[name]; !ok {
			t.Errorf("%s is not defined in the helper's source", name)
		} else if got != want {
			t.Errorf("%s is %d in the helper and %d here", name, got, want)
		}
	}
	if gpu.CheckMedian != gpu.AddonBudget {
		t.Errorf("the check's median limit is %v, the meter's budget %v: one figure", gpu.CheckMedian, gpu.AddonBudget)
	}
	if gpu.AddonSlowCount >= gpu.AddonSlowWindow || gpu.AddonSlowWindow > 32 || gpu.AddonHardLimit <= gpu.AddonBudget {
		t.Error("the thresholds are not ordered as the helper's bit window needs")
	}
}

// ---- the real helper, when there is one built for this machine (TECHO5_GPU_BIN, in a root it runs in) ----

// Every source of the corpus through the Go side and the C helper: the same decision as the loader's, and as
// addonapi's, with the error kinds this side tells apart.
func TestCheckShaderWithTheRealHelper(t *testing.T) {
	bin := os.Getenv("TECHO5_GPU_BIN")
	if bin == "" {
		t.Skip("TECHO5_GPU_BIN is not set: no real helper to run")
	}
	corpus := os.Getenv("TECHO5_SHADER_CORPUS")
	if corpus == "" {
		corpus = filepath.Join("..", "..", "..", "..", "tools", "gpu", "shader-corpus")
	}
	gpu.SetHelperPath(bin)
	gpu.SetCheckEnv([]string{"LIBGL_ALWAYS_SOFTWARE=1", "EGL_PLATFORM=surfaceless"})
	t.Cleanup(func() { gpu.SetHelperPath("/nonexistent/techo5-gpu"); gpu.SetCheckEnv(nil) })
	files, _ := filepath.Glob(filepath.Join(corpus, "*.glsl"))
	if len(files) < 40 {
		t.Fatalf("%d corpus files in %s", len(files), corpus)
	}
	// What a machine with no GPU makes of any of them is not the point: limits that none is slow by.
	lim := gpu.CheckLimits{W: 16, H: 16, Median: 900 * time.Millisecond, Max: 900 * time.Millisecond, Probe: 60 * time.Second, Timeout: time.Minute}
	var oks, bads int
	for _, f := range files {
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		name := filepath.Base(f)
		res, err := gpu.CheckShader(context.Background(), string(src), lim)
		switch {
		case strings.HasPrefix(name, "ok-"):
			oks++
			if err != nil {
				t.Errorf("%s: %v", name, err)
			} else if res.Draws != 285 || res.Renderer == "" {
				t.Errorf("%s: %+v", name, res)
			}
		default:
			bads++
			var ce *gpu.CheckError
			if !errors.As(err, &ce) || !errors.Is(err, gpu.ErrShaderRefused) || ce.Stage != "rules" || !strings.HasPrefix(ce.Result.Detail, "line ") {
				t.Errorf("%s: %v, want a refusal by the rules, with a line", name, err)
			}
		}
	}
	t.Logf("%d sources taken, %d refused", oks, bads)
	// Run as root (a root in which this is run), the check is not: it runs as a user that owns nothing.
	cred, node, err := gpu.CheckCred()
	if err != nil {
		t.Fatalf("the check's credential: %v", err)
	}
	t.Logf("this process is uid %d; the check runs as %+v, given the node %v", os.Geteuid(), cred, node)
	if os.Geteuid() == 0 && (cred == nil || cred.Uid == 0 || cred.Gid == 0) {
		t.Errorf("run by root, the check is run as %+v", cred)
	}
	if res, err := gpu.CheckShader(context.Background(), addonShade, lim); err != nil || res.Renderer == "" {
		t.Errorf("%+v %v", res, err)
	} else {
		t.Logf("renderer %q, typical %v, max %v, idle %v, %d draws, the node %q", res.Renderer, res.Typical, res.Max, res.Idle, res.Draws, res.Node)
		// A node the daemon opened and gave is the one it drew on, as a user that could not have opened it.
		if node != nil && res.Node != "given" {
			t.Errorf("the check was given a node and says its node is %q", res.Node)
		}
	}
	if node != nil {
		node.Close()
	}
	// A compiler's refusal, a program too slow for a limit that is absurdly small, and a source that is not one.
	_, err = gpu.CheckShader(context.Background(), "vec4 shade(vec2 p) { return vec3(1.0); }\n", lim)
	var ce *gpu.CheckError
	if !errors.As(err, &ce) || ce.Stage != "compiler" || !errors.Is(err, gpu.ErrShaderRefused) {
		t.Errorf("a type error: %v, want a refusal by the compiler", err)
	}
	_, err = gpu.CheckShader(context.Background(), "vec4 shade(vec2 p) { return texture2D(t0, p / size) * texture2D(t1, p / size) * texture2D(t2, p / size); }\n",
		gpu.CheckLimits{W: 600, H: 600, Median: time.Microsecond, Max: time.Second, Probe: 60 * time.Second, Timeout: time.Minute})
	if !errors.Is(err, gpu.ErrShaderTooSlow) {
		t.Errorf("a median limit of 1 us: %v, want ErrShaderTooSlow", err)
	}
}
