//go:build linux

package gpu

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// The check of an add-on's shader: the helper run once as `techo5-gpu --check-shader` (tools/gpu/techo5-gpu.c,
// "the check of an add-on's shader"), in a process of its own and as a user that owns nothing, so that what a
// compiler or a driver does with a source made to hurt it (crash, hang, eat memory) happens there and ends
// there, within a time this side holds it to. The helper checks the source (the same function that checks it at
// load), builds the program, draws it offscreen over a grid of the numbers a look is given and times each
// draw; this side starts it, reads its one line and its exit status, and tells the cases apart.
//
// Nothing here decides what to do with an answer. A caller that means to load a source into the screen's helper
// checks it first, compares CheckResult.Renderer with Name(), and takes a refusal, a slow program, a crash and
// a timeout each as a reason to draw the add-on's frames instead.

// What the check holds a program to. Proposals, none measured on a device yet: they are to be set from what the
// Show 8 does, and they are all here (the helper's own, for the draws it meters once a program is on the screen,
// are together in tools/gpu/techo5-gpu.c, and AddonBudget is the one figure both share).
const (
	// CheckMedian is the most a typical draw may take, CheckMax the most any point of the grid may, each
	// the program's own time, an empty program's taken off.
	CheckMedian = AddonBudget
	CheckMax    = 2 * AddonBudget
	// CheckProbe is the most all the draws of the check may take together. The design's 1 s does not hold the
	// 285 draws of the grid at the median limit (285 x 8 ms is 2.3 s), so it is 3 s here.
	CheckProbe = 3 * time.Second
	// CheckTimeout is how long the whole process may run, compiling and linking included, before it is killed.
	CheckTimeout = 10 * time.Second
	// CheckSide is the side of the picture the draws are made over when the caller does not say: the biggest
	// rectangle an add-on's look may have, which costs the most.
	CheckSide = AddonSideMax

	// checkOutMax is the most of the helper's standard output that is read, checkErrMax of its standard error
	// that is kept. A helper that says more is ended.
	checkOutMax = 4 << 10
	checkErrMax = 2 << 10

	// The helper's exit statuses (the enum of CHECK_* in techo5-gpu.c, which a test holds this to).
	checkExitOK      = 0
	checkExitInput   = 2
	checkExitRules   = 10
	checkExitCompile = 11
	checkExitSlow    = 12
	checkExitGL      = 13

	// checkFlag is the argument that makes the helper a check.
	checkFlag = "--check-shader"
)

// CheckLimits is what one check holds a source to. A field left 0 is its constant above.
type CheckLimits struct {
	// W, H are the size of the picture the draws are made over, at most AddonSideMax.
	W, H int
	// Median and Max are the most the typical and the slowest point may take; Probe the most all the draws
	// may take together.
	Median, Max, Probe time.Duration
	// Timeout is how long the process may run before it is killed.
	Timeout time.Duration
}

func (l CheckLimits) withDefaults() CheckLimits {
	if l.W == 0 {
		l.W = CheckSide
	}
	if l.H == 0 {
		l.H = CheckSide
	}
	if l.Median == 0 {
		l.Median = CheckMedian
	}
	if l.Max == 0 {
		l.Max = CheckMax
	}
	if l.Probe == 0 {
		l.Probe = CheckProbe
	}
	if l.Timeout == 0 {
		l.Timeout = CheckTimeout
	}
	return l
}

// CheckResult is what a check that passed found, and the helper's numbers of one that did not say them (0
// when it did not).
type CheckResult struct {
	// Typical is the median over the grid of the times of a draw, Max the slowest point; both are the
	// program's own, and Idle is the time of an empty program that was taken off them.
	Typical, Max, Idle time.Duration
	// Draws is how many draws were timed.
	Draws int
	// Renderer is the GPU as GL names it, as the process that checked it saw it: it is the screen's helper's
	// (Name) or the numbers are those of another GPU.
	Renderer string
	// Limit says which limit a slow program was over: "median", "max" or "total".
	Limit string
	// Detail is the helper's reason, one short line.
	Detail string
	// Node is how the helper came by the GPU: "given" (the render node was handed to it open), "opened" (it opened
	// one itself) or "none" (what EGL chose with no window system); empty when it did not say.
	Node string
}

// What a check says, besides a pass. Each is returned in a *CheckError, which carries what the helper said.
var (
	// ErrShaderRefused: the source is not what an add-on's program may be (CheckError.Stage "rules": the line and
	// the rule are the Detail) or the compiler or linker would not take it (Stage "compiler": the compiler's
	// complaint, as much of it as fits a reply).
	ErrShaderRefused = errors.New("gpu: the shader was refused")
	// ErrShaderTooSlow: it builds and draws, and is over a limit (CheckResult.Limit).
	ErrShaderTooSlow = errors.New("gpu: the shader is too slow")
	// ErrCheckCrashed: the process died of a signal or exited with a status that is not one of its answers
	// (the compiler or the driver fell over), or said something that is not an answer, or too much.
	ErrCheckCrashed = errors.New("gpu: the check of the shader crashed")
	// ErrCheckTimeout: the process did not finish in time and was killed.
	ErrCheckTimeout = errors.New("gpu: the check of the shader timed out")
	// ErrCheckHelperOld: the helper does not know --check-shader.
	ErrCheckHelperOld = errors.New("gpu: the helper is too old to check a shader")
	// ErrCheckUnavailable: nothing was checked, and nothing is known of the shader: no helper, no user to run it
	// as, no GL to draw with, or the process could not be started.
	ErrCheckUnavailable = errors.New("gpu: the shader cannot be checked here")
	// ErrCheckBusy: a check is running, and only one at a time is.
	ErrCheckBusy = errors.New("gpu: another check of a shader is running")
	// ErrCheckInput: the source or the limits are not ones a check takes; nothing was started.
	ErrCheckInput = errors.New("gpu: not a shader the check takes")
)

// CheckError is a check that did not pass: Err is one of the errors above.
type CheckError struct {
	Err    error
	Stage  string      // for ErrShaderRefused: "rules" or "compiler"
	Result CheckResult // what the helper said
	Exit   int         // its exit status, or -1 when it did not exit
	Signal syscall.Signal
	Stderr string // the first of what it wrote on its standard error
	Msg    string // what this side saw, for the ones the helper did not say
}

func (e *CheckError) Unwrap() error { return e.Err }

func (e *CheckError) Error() string {
	s := e.Err.Error()
	switch {
	case e.Stage != "":
		s += " (" + e.Stage + ")"
	}
	if e.Result.Limit != "" {
		s += " over the " + e.Result.Limit + " limit"
	}
	if d := e.Result.Detail; d != "" {
		s += ": " + d
	} else if e.Msg != "" {
		s += ": " + e.Msg
	}
	if e.Stderr != "" {
		s += " [stderr: " + strings.TrimSpace(e.Stderr) + "]"
	}
	return s
}

var (
	// checkRun makes one check at a time.
	checkRun = make(chan struct{}, 1)

	checkMu     sync.Mutex
	checkExtra  []string // the tests' addition to the process's environment
	checkMarked = map[string]checkMark{}
)

// SetCheckEnv adds env to the environment the check process is given, for the tests of what runs the helper
// as the check; the daemon never calls it.
func SetCheckEnv(env []string) {
	checkMu.Lock()
	defer checkMu.Unlock()
	checkExtra = env
}

// checkNodeEnv names, in the check process's environment, the descriptor of the render node it is given open
// (checkNodeFD, the first of exec.Cmd.ExtraFiles). A helper that does not know it opens a node of its own.
const (
	checkNodeEnv = "TECHO5_CHECK_NODE_FD"
	checkNodeFD  = 3
)

// checkEnv is the check process's whole environment: nothing of the daemon's. Mesa's shader cache is off: the
// user it runs as can write nowhere, and a shader that is compiled each time is the one that is measured.
func checkEnv() []string {
	env := []string{"PATH=/usr/bin:/bin", "HOME=/", "MESA_SHADER_CACHE_DISABLE=true"}
	checkMu.Lock()
	defer checkMu.Unlock()
	return append(env, checkExtra...)
}

// checkUsers are who the check runs as, the first the image has: a user that owns nothing and can reach nothing
// but the GPU's render node. The image makes the decoder's user; an older image has nobody, which does as well.
var checkUsers = []string{"techo5-gpucheck", "techo5-video", "nobody"}

// renderNodes is where the GPU's render nodes are.
const renderNodes = "/dev/dri/renderD*"

// nodeAccess is who may open a render node: world, when anyone may, else its group (gid), which 0 is not worth.
type nodeAccess struct {
	path  string
	gid   uint32
	world bool
}

// lookupNodes is how the render nodes' access is read (a variable for the tests): none when there is no node.
var lookupNodes = func() (acc []nodeAccess) {
	paths, _ := filepath.Glob(renderNodes)
	for _, p := range paths {
		var st syscall.Stat_t
		if syscall.Stat(p, &st) != nil {
			continue
		}
		acc = append(acc, nodeAccess{path: p, gid: st.Gid, world: st.Mode&0o006 == 0o006})
	}
	return acc
}

// openNode is how the daemon opens a render node to give the check (read and write, as a GPU is opened, and
// closed on exec: only exec.Cmd.ExtraFiles hands it on). A variable for the tests.
var openNode = func(path string) (*os.File, error) {
	fd, err := syscall.Open(path, syscall.O_RDWR|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	return os.NewFile(uintptr(fd), path), nil
}

// checkCred is what to run the check with. The credential is nil when the daemon is not root (it runs as
// itself, which owns no more than the daemon does and is all a test or a desk has), else a user that owns
// nothing and has the group of the render node, so that it can open it and no more. When the node is root's
// alone (the Echo's: root:root 0660, which is not changed) the user has no group, and the daemon opens the node
// itself and gives the check that one descriptor: node is it, else nil, and the caller closes it. A variable for
// the tests.
var checkCred = func() (*syscall.Credential, *os.File, error) {
	return checkCredFor(os.Geteuid(), checkUsers, user.Lookup, lookupNodes(), openNode)
}

// checkCredFor is checkCred with what it reads given: the daemon's uid, the users to run as in order of
// preference, how a user is looked up, the render nodes' access, and how a node is opened.
func checkCredFor(euid int, users []string, lookup func(string) (*user.User, error), nodes []nodeAccess,
	open func(path string) (*os.File, error)) (*syscall.Credential, *os.File, error) {
	if euid != 0 {
		return nil, nil, nil
	}
	var cred *syscall.Credential
	for _, name := range users {
		u, err := lookup(name)
		if err != nil {
			continue
		}
		uid, err1 := strconv.ParseUint(u.Uid, 10, 32)
		gid, err2 := strconv.ParseUint(u.Gid, 10, 32)
		if err1 != nil || err2 != nil || uid == 0 || gid == 0 {
			continue
		}
		cred = &syscall.Credential{Uid: uint32(uid), Gid: uint32(gid)}
		break
	}
	if cred == nil {
		return nil, nil, fmt.Errorf("%w: no user to run it as in this image (%s)", ErrCheckUnavailable, strings.Join(users, ", "))
	}
	// The group of the render node, for the user to open it with. A node that anyone may open needs none. One
	// that only root may open is not opened up (its rights are not changed): the daemon opens it and gives that
	// descriptor, and the user, with no group, has no more of it than the one open file.
	var group *uint32
	world := false
	for i := range nodes {
		if nodes[i].world {
			world = true
		} else if nodes[i].gid != 0 && group == nil {
			group = &nodes[i].gid
		}
	}
	switch {
	case group != nil:
		cred.Groups = []uint32{*group}
	case len(nodes) > 0 && !world:
		var errs []error
		for _, n := range nodes {
			f, err := open(n.path)
			if err == nil {
				return cred, f, nil
			}
			errs = append(errs, err)
		}
		return nil, nil, fmt.Errorf("%w: the render node is root's alone and the daemon cannot open it either: %w", ErrCheckUnavailable, errors.Join(errs...))
	}
	return cred, nil, nil
}

// checkMark is a helper binary's size and modification time, when it was last looked into for checkFlag.
type checkMark struct {
	size int64
	mod  time.Time
	has  bool
}

// helperChecks is whether the helper at path knows checkFlag: its binary holds the flag's text. An old
// helper given the flag would start as the screen's helper, take the GPU and wait for a socket that is not
// there; this is known before it is run. Looked into once for each build of the file.
func helperChecks(path string) (bool, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return false, err
	}
	checkMu.Lock()
	m, ok := checkMarked[path]
	checkMu.Unlock()
	if ok && m.size == fi.Size() && m.mod.Equal(fi.ModTime()) {
		return m.has, nil
	}
	f, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer f.Close()
	has, err := readerHas(f, []byte(checkFlag))
	if err != nil {
		return false, err
	}
	checkMu.Lock()
	checkMarked[path] = checkMark{fi.Size(), fi.ModTime(), has}
	checkMu.Unlock()
	return has, nil
}

// readerHas is whether r holds needle, read in chunks and not at all past 16 MiB.
func readerHas(r io.Reader, needle []byte) (bool, error) {
	const chunk = 64 << 10
	buf := make([]byte, chunk+len(needle))
	keep := 0 // bytes at the start of buf that are the end of what was read before: a needle may begin in them
	for total := 0; total < 16<<20; {
		n, err := r.Read(buf[keep : keep+chunk])
		have := keep + n
		if bytes.Contains(buf[:have], needle) {
			return true, nil
		}
		total += n
		if tail := len(needle) - 1; have >= tail {
			keep = copy(buf, buf[have-tail:have])
		} else {
			keep = have
		}
		if err == io.EOF {
			return false, nil
		}
		if err != nil {
			return false, err
		}
	}
	return false, nil
}

// capBuf keeps the first max bytes written to it, drops the rest, and calls over, once, when more came: a
// helper that says more than it should is ended, and is not read to the end.
type capBuf struct {
	mu      sync.Mutex
	b       []byte
	max     int
	written int
	over    func()
	fired   bool
}

func (c *capBuf) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.written += len(p)
	if room := c.max - len(c.b); room > 0 {
		c.b = append(c.b, p[:min(room, len(p))]...)
	}
	if c.written > c.max && !c.fired {
		c.fired = true
		if c.over != nil {
			c.over()
		}
	}
	return len(p), nil
}

func (c *capBuf) String() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return string(c.b)
}

func (c *capBuf) tooMuch() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.fired
}

// checkRequest is what the helper is given on its standard input (the helper's check_read).
func checkRequest(src string, l CheckLimits) []byte {
	return fmt.Appendf(nil, "techo5-check-shader 1\nside %d %d\nlimit %d %d %d\nsource %d\n%s",
		l.W, l.H, l.Median.Microseconds(), l.Max.Microseconds(), l.Probe.Milliseconds(), len(src), src)
}

// CheckShader has the helper check src, an add-on's shader, in a process of its own that is ended after
// lim.Timeout, and returns what it found. Nil error means it passed: it is within the rules, the compiler takes
// it, and it draws within the limits. Else the error is a *CheckError, whose Err is one of ErrShaderRefused,
// ErrShaderTooSlow, ErrCheckCrashed, ErrCheckTimeout, ErrCheckHelperOld, ErrCheckUnavailable, ErrCheckBusy
// or ErrCheckInput. One check runs at a time, the next is told ErrCheckBusy and not made to wait. It does not
// touch the screen's helper, which may be running, and the check opens no card, so it takes no master.
func CheckShader(ctx context.Context, src string, lim CheckLimits) (CheckResult, error) {
	fail := func(err error, msg string, a ...any) (CheckResult, error) {
		return CheckResult{}, &CheckError{Err: err, Exit: -1, Msg: fmt.Sprintf(msg, a...)}
	}
	lim = lim.withDefaults()
	switch {
	case len(src) == 0 || len(src) > AddonSrcMax:
		return fail(ErrCheckInput, "the source is 1 to %d bytes, not %d", AddonSrcMax, len(src))
	case lim.W < 1 || lim.W > AddonSideMax || lim.H < 1 || lim.H > AddonSideMax:
		return fail(ErrCheckInput, "the picture is 1 to %d on a side, not %dx%d", AddonSideMax, lim.W, lim.H)
	case lim.Median < time.Microsecond || lim.Max < time.Microsecond || lim.Probe < time.Millisecond || lim.Timeout <= 0:
		return fail(ErrCheckInput, "limits of %v, %v and %v in %v are not limits", lim.Median, lim.Max, lim.Probe, lim.Timeout)
	}
	select {
	case checkRun <- struct{}{}:
		defer func() { <-checkRun }()
	default:
		return fail(ErrCheckBusy, "one check at a time")
	}
	mu.Lock()
	path := helperPath
	mu.Unlock()
	has, err := helperChecks(path)
	if err != nil {
		return fail(ErrCheckUnavailable, "the helper: %v", err)
	}
	if !has {
		return fail(ErrCheckHelperOld, "%s does not know %s", path, checkFlag)
	}
	cred, node, err := checkCred()
	if err != nil {
		return CheckResult{}, &CheckError{Err: err, Exit: -1}
	}
	if node != nil {
		defer node.Close()
	}

	tctx, cancel := context.WithTimeout(ctx, lim.Timeout)
	defer cancel()
	out := &capBuf{max: checkOutMax, over: cancel}
	stderr := &capBuf{max: checkErrMax}
	cmd := exec.CommandContext(tctx, path, checkFlag)
	cmd.Dir = "/"
	cmd.Env = checkEnv()
	if node != nil {
		// The node, and nothing else, is what the process has besides its three: os/exec closes the rest, and
		// the node is the first of ExtraFiles, which is descriptor 3.
		cmd.ExtraFiles = []*os.File{node}
		cmd.Env = append(cmd.Env, checkNodeEnv+"="+strconv.Itoa(checkNodeFD))
	}
	cmd.Stdin = bytes.NewReader(checkRequest(src, lim))
	cmd.Stdout, cmd.Stderr = out, stderr
	// Its own process group, ended whole, and with this process should it go first; no more than the
	// daemon's own rights, and not those if the daemon is root (checkCred).
	cmd.SysProcAttr = &syscall.SysProcAttr{Credential: cred, Setpgid: true, Pdeathsig: syscall.SIGKILL}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 2 * time.Second
	if err := cmd.Start(); err != nil {
		return fail(ErrCheckUnavailable, "starting %s: %v", path, err)
	}
	werr := cmd.Wait()

	ce := &CheckError{Exit: -1, Stderr: stderr.String()}
	var ee *exec.ExitError
	if errors.As(werr, &ee) {
		if ws, ok := ee.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
			ce.Signal = ws.Signal()
		} else {
			ce.Exit = ee.ExitCode()
		}
	} else if werr == nil {
		ce.Exit = 0
	}
	switch {
	case ctx.Err() != nil:
		ce.Err, ce.Msg = ctx.Err(), "the check was given up"
		return CheckResult{}, ce
	case out.tooMuch():
		ce.Err, ce.Msg = ErrCheckCrashed, fmt.Sprintf("it wrote more than %d bytes", checkOutMax)
		return CheckResult{}, ce
	case errors.Is(tctx.Err(), context.DeadlineExceeded):
		ce.Err, ce.Msg = ErrCheckTimeout, fmt.Sprintf("it was ended after %v", lim.Timeout)
		return CheckResult{}, ce
	case werr != nil && ee == nil:
		ce.Err, ce.Msg = ErrCheckCrashed, werr.Error()
		return CheckResult{}, ce
	}
	line, _, _ := strings.Cut(out.String(), "\n")
	if line == "" && ce.Exit == 0 {
		// The old helper begins as the screen's, finds no socket on fd 3 and ends cleanly.
		ce.Err, ce.Msg = ErrCheckHelperOld, "it ended without an answer"
		return CheckResult{}, ce
	}
	return ce.classify(line)
}

// classify turns the helper's line and exit status into the error (or none) of CheckShader.
func (ce *CheckError) classify(line string) (CheckResult, error) {
	verdict, res, ok := parseCheckLine(line)
	if ok {
		ce.Result = res // what a line that is not one says is not kept
	}
	crashed := func(msg string, a ...any) (CheckResult, error) {
		ce.Err, ce.Msg = ErrCheckCrashed, fmt.Sprintf(msg, a...)
		if ce.Signal != 0 {
			ce.Msg = fmt.Sprintf("it was ended by signal %d (%v)", ce.Signal, ce.Signal)
		}
		return ce.Result, ce
	}
	if ce.Signal != 0 {
		return crashed("")
	}
	if !ok {
		return crashed("it said %q and exited with status %d, which is not an answer", line, ce.Exit)
	}
	switch {
	case ce.Exit == checkExitOK && verdict == "ok":
		return res, nil
	case ce.Exit == checkExitRules && verdict == "refused":
		ce.Err, ce.Stage = ErrShaderRefused, "rules"
	case ce.Exit == checkExitCompile && verdict == "refused":
		ce.Err, ce.Stage = ErrShaderRefused, "compiler"
	case ce.Exit == checkExitSlow && verdict == "slow" && res.Limit != "":
		ce.Err = ErrShaderTooSlow
	case ce.Exit == checkExitGL && verdict == "failed":
		ce.Err, ce.Msg = ErrCheckUnavailable, "it has no GL to draw with"
	case ce.Exit == checkExitInput && verdict == "failed":
		ce.Err = ErrCheckInput
	default:
		return crashed("it said %q and exited with status %d, which do not go together", verdict, ce.Exit)
	}
	return ce.Result, ce
}

// parseCheckLine reads the helper's line: a verdict, then tab-separated key=value fields (the helper's
// check_end). ok is false for a line that is not one.
func parseCheckLine(line string) (verdict string, r CheckResult, ok bool) {
	fields := strings.Split(strings.TrimRight(line, "\r"), "\t")
	switch fields[0] {
	case "ok", "refused", "slow", "failed":
		verdict = fields[0]
	default:
		return "", r, false
	}
	us := func(v string) (time.Duration, bool) {
		n, err := strconv.ParseInt(v, 10, 64)
		return time.Duration(n) * time.Microsecond, err == nil && n >= 0
	}
	ok = true
	for _, f := range fields[1:] {
		k, v, found := strings.Cut(f, "=")
		if !found {
			return "", r, false
		}
		var good = true
		switch k {
		case "typical_us":
			r.Typical, good = us(v)
		case "max_us":
			r.Max, good = us(v)
		case "idle_us":
			r.Idle, good = us(v)
		case "draws":
			n, err := strconv.Atoi(v)
			r.Draws, good = n, err == nil && n >= 0
		case "limit":
			r.Limit = v
		case "detail":
			r.Detail = v
		case "renderer":
			r.Renderer = v
		case "node":
			r.Node = v
		}
		if !good {
			return "", r, false
		}
	}
	return verdict, r, ok
}
