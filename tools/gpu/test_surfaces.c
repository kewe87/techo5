// test_surfaces.c - runs techo5-gpu itself, the binary, on whatever GLES 2 there is (the software one, llvmpipe, with
// no GPU), and asks it for add-on surfaces as echod does, over the socket on fd 3 (OP_FX_SURFACE, then a present), on
// a stand-in panel (the helper's own TECHO5_GPU_FB_TEST, a file that is the framebuffer):
//
//	cc -O2 -Wall -Wextra -o test_surfaces test_surfaces.c        (no libraries: it speaks to the helper's socket)
//	./test_surfaces /path/to/techo5-gpu [--guard <techo5-gpu built with -DTECHO5_GPU_TEST>]
//
// It exits 0 when every check holds. What it holds to (see "add-on surfaces" in techo5-gpu.c):
//
//   - two and three surfaces over a ring (OP_FX_PRESENT with a program of its own), and over the canvas alone
//     (OP_PRESENT): each only in its rectangle, in its own color, and every pixel outside all of them as it is in
//     the same frame without surfaces, byte for byte; on a canvas turned onto a portrait panel and on one not;
//   - a frame after one with surfaces has none of them; surfaces given and not drawn are dropped by what drops them;
//   - a surface that moves is drawn again by the helper (its numbers' time going on), for as long as it was asked
//     and no longer, over a ring as over the canvas alone;
//   - a decoder's frame (OP_PRESENT_MM21, OP_PRESENT_NV12) between the frames of a ring or of surfaces that move: it is
//     shown whole, with none of them over it, and nothing is drawn again over it by itself; the ring and the
//     surfaces after it are the frames they were before it;
//   - what is refused, and how: four surfaces, a slot twice, an overlap (and rectangles that only touch are not
//     one), too many pixels (and exactly the most is not), an unknown program, a program that is not an add-on's,
//     a rectangle outside the canvas or too wide, numbers that are not numbers, a program let go; each leaves the
//     surfaces given before it as they were, and the frame is drawn with those;
//   - a program taken away between the request and the frame leaves its surface out, says so, and draws the others;
//   - with --guard (a helper built with -DTECHO5_GPU_TEST, whose TECHO5_GPU_SLOW makes a draw whose time is at least
//     what it says take as long, and TECHO5_GPU_NOBUDGET turns the budget off): surfaces that together would take more
//     than the budget are left out by turns (each its share of the frames, the reply saying which), a ring frame
//     takes no more than the budget more for them (and takes what they take, said by the negative control with the
//     budget off), a program that is let go while they move takes its surface out and nothing else, and the request
//     for it is refused with what the meter saw.
#define _GNU_SOURCE
#include <errno.h>
#include <fcntl.h>
#include <math.h>
#include <poll.h>
#include <stdarg.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/mman.h>
#include <sys/socket.h>
#include <sys/wait.h>
#include <time.h>
#include <unistd.h>

enum {
	OP_HELLO = 1, OP_DISPLAY_OPEN = 2, OP_PRESENT = 3, OP_FX_PROGRAM = 11, OP_FX_PRESENT = 13, OP_PRESENT_MM21 = 16,
	OP_PRESENT_NV12 = 18, OP_FX_SURFACE = 21,
};

struct req {
	uint32_t op;
	uint32_t a[7];
};
struct rep {
	int32_t status;
	uint32_t a[3];
	char text[112];
};

#define SLOT0 12 // ADDON_SLOT0
#define SURF_MAX 3
#define SURF_CLEAR 0x100
#define NFLOATS 44
enum { F_TIME = 0, F_LEVEL, F_PHASE, F_FADE };
enum { SF_DRAWN = 0, SF_SKIPPED = 1, SF_GONE = 2, SF_NONE = 3 };
#define NEG(e) (-(e))

static int failures, checks;
static void check(int ok, const char *fmt, ...)
{
	checks++;
	if (ok)
		return;
	failures++;
	va_list ap;
	va_start(ap, fmt);
	fprintf(stderr, "FAIL: ");
	vfprintf(stderr, fmt, ap);
	fputc('\n', stderr);
	va_end(ap);
}

static void sleep_ms(int ms)
{
	struct timespec t = { ms / 1000, (ms % 1000) * 1000000L };
	nanosleep(&t, NULL);
}

// ---- the helper's process ----

static int sock = -1;
static pid_t pid;
static const char *slow_env;     // TECHO5_GPU_SLOW for the next helper started, or NULL
static int nobudget;             // TECHO5_GPU_NOBUDGET for it
static int nometer;              // TECHO5_GPU_NOMETER for it: no program is let go, whatever a busy machine does to a draw
static char fbpath[256], errpath[256];
static unsigned PW, PH, CW, CH;
static int rotated;

static int start(const char *helper, unsigned cw, unsigned ch, int rot)
{
	CW = cw, CH = ch, rotated = rot;
	PW = rot ? ch : cw, PH = rot ? cw : ch;
	snprintf(fbpath, sizeof(fbpath), "/tmp/test_surfaces_fb_%d", getpid());
	snprintf(errpath, sizeof(errpath), "/tmp/test_surfaces_err_%d", getpid());
	int f = open(fbpath, O_RDWR | O_CREAT | O_TRUNC, 0600);
	if (f < 0 || ftruncate(f, (off_t)PW * PH * 4))
		return -1;
	close(f);
	int sv[2];
	if (socketpair(AF_UNIX, SOCK_SEQPACKET, 0, sv))
		return -1;
	pid = fork();
	if (pid < 0)
		return -1;
	if (!pid) {
		close(sv[0]);
		if (sv[1] != 3) {
			dup2(sv[1], 3);
			close(sv[1]);
		}
		int e = open(errpath, O_WRONLY | O_CREAT | O_TRUNC, 0600); // what the helper says of its frames
		if (e >= 0)
			dup2(e, 2);
		char spec[300];
		snprintf(spec, sizeof(spec), "%ux%u:%s", PW, PH, fbpath);
		setenv("TECHO5_GPU_FB_TEST", spec, 1);
		setenv("LIBGL_ALWAYS_SOFTWARE", "1", 1);
		setenv("TECHO5_GPU_CLOCK", "off", 1);
		if (slow_env)
			setenv("TECHO5_GPU_SLOW", slow_env, 1);
		if (nobudget)
			setenv("TECHO5_GPU_NOBUDGET", "1", 1);
		if (nometer)
			setenv("TECHO5_GPU_NOMETER", "1", 1);
		execl(helper, helper, (char *)NULL);
		_exit(127);
	}
	close(sv[1]);
	sock = sv[0];
	return 0;
}

static int call(uint32_t op, const uint32_t a[7], const int *fds, int nfds, struct rep *rep)
{
	struct req r = { .op = op };
	if (a)
		memcpy(r.a, a, sizeof(r.a));
	struct iovec iov = { &r, sizeof(r) };
	char cbuf[CMSG_SPACE(3 * sizeof(int))] = { 0 };
	struct msghdr m = { .msg_iov = &iov, .msg_iovlen = 1 };
	if (nfds) {
		m.msg_control = cbuf, m.msg_controllen = CMSG_SPACE(nfds * sizeof(int));
		struct cmsghdr *c = CMSG_FIRSTHDR(&m);
		c->cmsg_level = SOL_SOCKET, c->cmsg_type = SCM_RIGHTS, c->cmsg_len = CMSG_LEN(nfds * sizeof(int));
		memcpy(CMSG_DATA(c), fds, nfds * sizeof(int));
	}
	if (sendmsg(sock, &m, 0) != sizeof(r))
		return -1;
	struct pollfd p = { sock, POLLIN, 0 };
	if (poll(&p, 1, 60000) <= 0)
		return -1;
	memset(rep, 0, sizeof(*rep));
	ssize_t n = recv(sock, rep, sizeof(*rep), 0);
	return n == sizeof(*rep) ? 0 : -1;
}

static int memfd(const char *name, const void *data, size_t n)
{
	int fd = memfd_create(name, 0);
	if (fd < 0 || ftruncate(fd, n) || (n && write(fd, data, n) != (ssize_t)n))
		exit(2);
	return fd;
}

static int status(uint32_t op, const uint32_t a[7], const int *fds, int nfds, struct rep *rep)
{
	struct rep local;
	if (!rep)
		rep = &local;
	if (call(op, a, fds, nfds, rep)) {
		fprintf(stderr, "no answer to op %u: the helper is gone\n", op);
		exit(1);
	}
	return rep->status;
}

// ---- the panel ----

static uint8_t *snap(void)
{
	size_t n = (size_t)PW * PH * 4;
	uint8_t *b = malloc(n);
	int f = open(fbpath, O_RDONLY);
	if (f < 0 || pread(f, b, n, 0) != (ssize_t)n)
		exit(2);
	close(f);
	return b;
}

// px is the canvas pixel (cx, cy) as the panel shows it: R, G, B.
static void px(const uint8_t *b, unsigned cx, unsigned cy, int out[3])
{
	unsigned x = rotated ? PW - 1 - cy : cx, y = rotated ? cx : cy;
	const uint8_t *p = b + ((size_t)y * PW + x) * 4; // B, G, R, A
	out[0] = p[2], out[1] = p[1], out[2] = p[0];
}

static int near3(const int a[3], int r, int g, int b, int tol)
{
	return abs(a[0] - r) <= tol && abs(a[1] - g) <= tol && abs(a[2] - b) <= tol;
}

struct rect {
	unsigned x0, y0, x1, y1;
};

static int inside(const struct rect *r, unsigned x, unsigned y)
{
	return x >= r->x0 && x < r->x1 && y >= r->y0 && y < r->y1;
}

// not_color counts the pixels of r that are not (cr, cg, cb) within tol.
static int not_color(const uint8_t *b, const struct rect *r, int cr, int cg, int cb, int tol)
{
	int bad = 0;
	for (unsigned y = r->y0; y < r->y1; y++)
		for (unsigned x = r->x0; x < r->x1; x++) {
			int c[3];
			px(b, x, y, c);
			bad += !near3(c, cr, cg, cb, tol);
		}
	return bad;
}

// differs counts the pixels outside all of rs[0..n) where a and b are not the same bytes.
static int differs(const uint8_t *a, const uint8_t *b, const struct rect *rs, int n)
{
	int bad = 0;
	for (unsigned y = 0; y < CH; y++)
		for (unsigned x = 0; x < CW; x++) {
			int in = 0;
			for (int i = 0; i < n; i++)
				in |= inside(&rs[i], x, y);
			if (in)
				continue;
			int p[3], q[3];
			px(a, x, y, p), px(b, x, y, q);
			bad += p[0] != q[0] || p[1] != q[1] || p[2] != q[2];
		}
	return bad;
}

// ---- requests ----

static struct {
	int fd, given;
	float *n;
} SF[SURF_MAX]; // each surface slot's numbers' buffer, mapped here and in the helper

static void bufs(void)
{
	for (int i = 0; i < SURF_MAX; i++) {
		SF[i].fd = memfd_create("nums", 0);
		if (SF[i].fd < 0 || ftruncate(SF[i].fd, NFLOATS * sizeof(float)))
			exit(2);
		SF[i].n = mmap(NULL, NFLOATS * sizeof(float), PROT_READ | PROT_WRITE, MAP_SHARED, SF[i].fd, 0);
		SF[i].given = 0;
	}
}

// numbers sets surface slot i's numbers: time t, the fade 1, all else 0.
static void numbers(int i, float t)
{
	memset(SF[i].n, 0, NFLOATS * sizeof(float));
	SF[i].n[F_TIME] = t, SF[i].n[F_FADE] = 1;
}

static int load(uint32_t slot, uint32_t class, const char *src, struct rep *rep)
{
	int fd = memfd("src", src, strlen(src));
	uint32_t a[7] = { slot, class };
	int st = status(OP_FX_PROGRAM, a, &fd, 1, rep);
	close(fd);
	return st;
}

// add gives surface slot i: program slot prog over the rectangle r, every and for in ms, reading nothing.
static int add(uint32_t i, uint32_t prog, struct rect r, uint32_t every, uint32_t dur, struct rep *rep)
{
	uint32_t a[7] = { i, prog, r.x0 | r.y0 << 16, r.x1 | r.y1 << 16, every, dur, 0 };
	int ok = i < SURF_MAX;
	int st = status(OP_FX_SURFACE, a, ok && !SF[i].given ? &SF[i].fd : NULL, ok && !SF[i].given ? 1 : 0, rep);
	if (!st && ok)
		SF[i].given = 1;
	return st;
}

static int clear(struct rep *rep)
{
	uint32_t a[7] = { SURF_CLEAR };
	return status(OP_FX_SURFACE, a, NULL, 0, rep);
}

static int plain(struct rep *rep)
{
	uint32_t a[7] = { 0 };
	return status(OP_PRESENT, a, NULL, 0, rep);
}

// ring draws the canvas through the program in slot 0 (a ring stand-in: its colors swapped), again by itself every
// `every` ms for `dur` if every is not 0, the frames counted under tag.
static int ring(uint32_t every, uint32_t dur, uint32_t tag, struct rep *rep)
{
	uint32_t a[7] = { 0, 0, 0, 0, every, dur, tag };
	return status(OP_FX_PRESENT, a, NULL, 0, rep);
}

// word reads a reply's record of surface slot i: k 0 the meter's flags and the draw's microseconds above them, 1 the
// state and the redraws left out above it.
static uint32_t word(const struct rep *rep, int i, int k)
{
	uint32_t w;
	memcpy(&w, rep->text + 8 * i + 4 * k, 4);
	return w;
}
#define STATE(rep, i) (word(rep, i, 1) & 0xff)
#define SKIPS(rep, i) (word(rep, i, 1) >> 8)
#define FLAGS(rep, i) (word(rep, i, 0) & 0xff)

static const char *RED = "vec4 shade(vec2 p) { return vec4(1.0, 0.0, 0.0, 1.0); }\n";
static const char *GREEN = "vec4 shade(vec2 p) { return vec4(0.0, 1.0, 0.0, 1.0); }\n";
static const char *BLUE = "vec4 shade(vec2 p) { return vec4(0.0, 0.0, 1.0, 1.0); }\n";
// red grows with the numbers' time: a surface that moves
static const char *GROW = "vec4 shade(vec2 p) { return vec4(clamp(time * 0.5, 0.0, 1.0), 0.0, 0.0, 1.0); }\n";
static const char *RINGP = "vec3 fx(vec2 c) { return page(c).bgr; }\n";

// open_canvas opens the display with a canvas of a gradient, so that "the same outside" says something.
static uint8_t *open_canvas(unsigned cw, unsigned ch, int rot)
{
	struct rep rep;
	int cfd = memfd_create("canvas", 0);
	if (cfd < 0 || ftruncate(cfd, (off_t)cw * ch * 4))
		exit(2);
	uint8_t *canvas = mmap(NULL, (size_t)cw * ch * 4, PROT_READ | PROT_WRITE, MAP_SHARED, cfd, 0);
	for (size_t i = 0; i < (size_t)cw * ch; i++) {
		unsigned x = i % cw, y = i / cw;
		canvas[i * 4] = 40 + x * 150 / cw, canvas[i * 4 + 1] = 30 + y * 150 / ch, canvas[i * 4 + 2] = (x ^ y) & 127, canvas[i * 4 + 3] = 255;
	}
	uint32_t a[7] = { cw, ch, rot };
	check(status(OP_DISPLAY_OPEN, a, &cfd, 1, &rep) == 0 && rep.a[0] == PW && rep.a[1] == PH, "display open: %d", rep.status);
	return canvas;
}

static int finish(void)
{
	close(sock);
	int ws;
	waitpid(pid, &ws, 0);
	unlink(fbpath);
	unlink(errpath);
	return WIFEXITED(ws) ? WEXITSTATUS(ws) : 1000 + WTERMSIG(ws);
}

// ---- the frames ----

static const struct rect R1 = { 20, 20, 120, 100 }, R2 = { 200, 40, 300, 140 }, R3 = { 400, 200, 500, 300 };

// frame_proof draws the frame that begins as plain says (a ring when withring, else the canvas alone) with n of the
// surfaces R1 to R3 over it, in red, green and blue, and holds it to what it should be: each surface's pixels its
// color, every other pixel as the same frame without surfaces has them.
static void frame_proof(int withring, int n)
{
	struct rep rep = { 0 };
	const char *name = withring ? "ring" : "canvas";
	if (withring)
		check(ring(0, 0, 0, &rep) == 0, "ring alone: %d", rep.status);
	else
		check(plain(&rep) == 0, "plain present: %d", rep.status);
	uint8_t *base = snap();
	const struct rect rs[3] = { R1, R2, R3 };
	const int col[3][3] = { { 255, 0, 0 }, { 0, 255, 0 }, { 0, 0, 255 } };
	// A surface left out for the budget is right on a machine that is too busy to draw them in it; the frame is given again.
	int st = 0;
	for (int again = 0; again < 5; again++) {
		for (int i = 0; i < n; i++) {
			numbers(i, 0);
			check(add(i, SLOT0 + i, rs[i], 0, 0, &rep) == 0, "%s + %d surfaces: surface %d refused: %d", name, n, i, rep.status);
		}
		st = withring ? ring(0, 0, 0, &rep) : plain(&rep);
		int left_out = 0;
		for (int i = 0; i < n; i++)
			left_out += STATE(&rep, i) == SF_SKIPPED;
		if (!left_out)
			break;
		fprintf(stderr, "    (%d surfaces left out for the budget: the frame again)\n", left_out);
	}
	check(st == 0, "%s + %d surfaces: frame %d", name, n, st);
	uint8_t *b = snap();
	for (int i = 0; i < n; i++) {
		int bad = not_color(b, &rs[i], col[i][0], col[i][1], col[i][2], 1);
		check(!bad, "%s + %d surfaces: %d pixels of surface %d are not its color", name, n, bad, i);
		check(STATE(&rep, i) == SF_DRAWN, "%s + %d surfaces: surface %d says state %u", name, n, i, STATE(&rep, i));
	}
	for (int i = n; i < SURF_MAX; i++)
		check(STATE(&rep, i) == SF_NONE, "%s + %d surfaces: slot %d not in the frame says %u", name, n, i, STATE(&rep, i));
	int bad = differs(b, base, rs, n);
	check(!bad, "%s + %d surfaces: %d pixels outside them are not what the frame without them has", name, n, bad);
	free(b);
	// The frame after has none of them.
	st = withring ? ring(0, 0, 0, &rep) : plain(&rep);
	b = snap();
	bad = differs(b, base, NULL, 0);
	check(st == 0 && !bad, "%s: the frame after has %d pixels that are not the frame without surfaces", name, bad);
	check(withring ? 1 : STATE(&rep, 0) == 0 && word(&rep, 0, 1) == 0, "%s: a frame with none reports none", name);
	free(b);
	free(base);
}

static void refusals(void)
{
	struct rep rep;
	fprintf(stderr, "  refusals\n");
	check(plain(&rep) == 0, "plain");
	uint8_t *base = snap();
	check(clear(&rep) == 0 && rep.a[0] == 3 && rep.a[1] == 360000 && rep.a[2] == 8000, "the clear says what it holds to: %d %u %u %u",
	      rep.status, rep.a[0], rep.a[1], rep.a[2]);
	// the program kinds: slot SLOT0 + 2 is an effect's own (class 0), SLOT0 + 3 has nothing, 5 is not an add-on's
	check(load(SLOT0, 3, RED, NULL) == 0 && load(SLOT0 + 1, 3, GREEN, NULL) == 0 && load(SLOT0 + 2, 0, RINGP, NULL) == 0, "programs");
	for (int i = 0; i < SURF_MAX; i++)
		numbers(i, 0);
	struct rect a = { 0, 0, 100, 100 }, b = { 120, 0, 220, 100 };
	check(add(0, SLOT0, a, 0, 0, &rep) == 0, "a first surface: %d", rep.status);
	check(add(0, SLOT0 + 1, b, 0, 0, &rep) == NEG(EEXIST), "a slot given twice is EEXIST: %d", rep.status);
	check(add(1, SLOT0 + 2, b, 0, 0, &rep) == NEG(EINVAL), "a program that is not an add-on's is EINVAL: %d", rep.status);
	check(add(1, SLOT0 + 3, b, 0, 0, &rep) == NEG(EINVAL), "a program that is not there is EINVAL: %d", rep.status);
	check(add(1, 5, b, 0, 0, &rep) == NEG(EINVAL), "a program slot below the add-ons' is EINVAL: %d", rep.status);
	check(add(1, 16, b, 0, 0, &rep) == NEG(EINVAL), "a program slot past the last is EINVAL: %d", rep.status);
	check(add(3, SLOT0, b, 0, 0, &rep) == NEG(EINVAL), "surface slot 3 is EINVAL: %d", rep.status);
	check(add(1, SLOT0 + 1, (struct rect){ 99, 50, 199, 150 }, 0, 0, &rep) == NEG(EBUSY), "an overlap is EBUSY: %d", rep.status);
	check(add(1, SLOT0 + 1, (struct rect){ 0, 99, 50, 150 }, 0, 0, &rep) == NEG(EBUSY), "an overlap of one row is EBUSY: %d", rep.status);
	check(add(1, SLOT0 + 1, (struct rect){ 10, 10, 20, 20 }, 0, 0, &rep) == NEG(EBUSY), "a rectangle inside another is EBUSY: %d", rep.status);
	check(add(1, SLOT0 + 1, (struct rect){ 100, 0, 150, 100 }, 0, 0, &rep) == 0, "a rectangle that only touches is not one: %d", rep.status);
	check(clear(&rep) == 0, "clear");
	check(add(0, SLOT0, a, 0, 0, &rep) == 0, "after the clear, the slot is free: %d", rep.status);
	check(clear(&rep) == 0, "clear");
	struct rect out1 = { 0, 0, CW + 1, 50 }, out2 = { CW - 10, 0, CW + 10, 50 }, wide = { 0, 0, 601, 50 }, tall = { 0, 0, 50, 601 }, none = { 5, 5, 5, 50 };
	check(add(0, SLOT0, out1, 0, 0, &rep) == NEG(EINVAL), "a rectangle past the canvas is EINVAL: %d", rep.status);
	check(add(0, SLOT0, out2, 0, 0, &rep) == NEG(EINVAL), "a rectangle half past the canvas is EINVAL: %d", rep.status);
	if (CW >= 601)
		check(add(0, SLOT0, wide, 0, 0, &rep) == NEG(EINVAL), "601 wide is EINVAL: %d", rep.status);
	if (CH >= 601)
		check(add(0, SLOT0, tall, 0, 0, &rep) == NEG(EINVAL), "601 high is EINVAL: %d", rep.status);
	check(add(0, SLOT0, none, 0, 0, &rep) == NEG(EINVAL), "an empty rectangle is EINVAL: %d", rep.status);
	// numbers that are not numbers
	numbers(0, 0);
	SF[0].n[F_LEVEL] = NAN;
	SF[0].given = 0;
	check(add(0, SLOT0, a, 0, 0, &rep) == NEG(EINVAL), "a numbers' buffer with a NaN is EINVAL: %d", rep.status);
	numbers(0, 0);
	SF[0].n[F_PHASE] = 7;
	check(add(0, SLOT0, a, 0, 0, &rep) == NEG(EINVAL), "a phase of 7 is EINVAL: %d", rep.status);
	numbers(0, 0);
	// every and for are put in range, as an add-on's are
	check(add(0, SLOT0, a, 5, 5000, &rep) == 0 && rep.a[0] == 33 && rep.a[1] == 300, "every 5 and for 5000 are 33 and 300: %d %u %u", rep.status,
	      rep.a[0], rep.a[1]);
	check(clear(&rep) == 0, "clear");
	check(add(0, SLOT0, a, 0, 5000, &rep) == 0 && rep.a[0] == 0 && rep.a[1] == 300, "every 0 and for 5000 are 0 and 300: %d %u %u", rep.status, rep.a[0],
	      rep.a[1]);
	check(clear(&rep) == 0, "clear");
	// Nothing of the above was drawn: the next frame is the plain one.
	check(plain(&rep) == 0 && STATE(&rep, 0) == 0 && word(&rep, 0, 1) == 0, "a frame after the clear has no surfaces: %d", rep.status);
	uint8_t *p = snap();
	check(!differs(p, base, NULL, 0), "and is what it was");
	free(p);

	// A fourth surface: the first three stay and are drawn.
	for (int i = 0; i < SURF_MAX; i++) {
		check(add(i, SLOT0 + (i & 1), (struct rect){ 150u * i, 0, 150u * i + 100, 100 }, 0, 0, &rep) == 0, "surface %d: %d", i, rep.status);
	}
	check(add(0, SLOT0, (struct rect){ 0, 200, 50, 250 }, 0, 0, &rep) == NEG(ENOSPC), "a fourth surface is ENOSPC: %d", rep.status);
	check(add(1, SLOT0, (struct rect){ 0, 200, 50, 250 }, 0, 0, &rep) == NEG(ENOSPC), "a fourth, of a slot that is taken, is ENOSPC too: %d", rep.status);
	check(add(3, SLOT0, (struct rect){ 0, 200, 50, 250 }, 0, 0, &rep) == NEG(ENOSPC), "a fourth, of a slot that is none, is ENOSPC too: %d", rep.status);
	check(plain(&rep) == 0 && STATE(&rep, 0) == SF_DRAWN && STATE(&rep, 1) == SF_DRAWN && STATE(&rep, 2) == SF_DRAWN, "the three are drawn: %d %u %u %u",
	      rep.status, STATE(&rep, 0), STATE(&rep, 1), STATE(&rep, 2));
	p = snap();
	struct rect r0 = { 0, 0, 100, 100 }, r1 = { 150, 0, 250, 100 }, r2 = { 300, 0, 400, 100 };
	check(!not_color(p, &r0, 255, 0, 0, 1) && !not_color(p, &r1, 0, 255, 0, 1) && !not_color(p, &r2, 255, 0, 0, 1), "in their own rectangles");
	free(p);

	// A program taken away between the request and the frame: its surface is out, and the others are drawn.
	for (int i = 0; i < 2; i++)
		check(add(i, SLOT0 + i, (struct rect){ 150u * i, 0, 150u * i + 100, 100 }, 0, 0, &rep) == 0, "surface %d: %d", i, rep.status);
	check(load(SLOT0, 0, RINGP, NULL) == 0, "the program of surface 0 is made another kind");
	check(plain(&rep) == 0 && STATE(&rep, 0) == SF_GONE && STATE(&rep, 1) == SF_DRAWN, "its surface is out and says so, the other is drawn: %d %u %u", rep.status,
	      STATE(&rep, 0), STATE(&rep, 1));
	p = snap();
	check(!not_color(p, &r1, 0, 255, 0, 1), "the other is in the picture");
	check(!differs(p, base, &r1, 1), "and the rest is the plain frame");
	free(p);
	check(add(0, SLOT0, r0, 0, 0, &rep) == NEG(EINVAL), "and a request for it is refused: %d", rep.status);
	check(load(SLOT0, 3, RED, NULL) == 0, "put back");

	// The most pixels, and one more. The canvas must hold 600 x 400 and 600 x 200: the Show 8's does.
	if (CW >= 1240 && CH >= 700) {
		struct rect big = { 0, 0, 600, 400 }, mid = { 620, 0, 1220, 200 }, one = { 620, 300, 621, 301 };
		check(add(0, SLOT0, big, 0, 0, &rep) == 0, "600 x 400: %d", rep.status);
		check(add(1, SLOT0, mid, 0, 0, &rep) == 0, "and 600 x 200 is 360000 pixels, the most: %d", rep.status);
		check(add(2, SLOT0, one, 0, 0, &rep) == NEG(E2BIG), "and one pixel more is E2BIG: %d", rep.status);
		check(plain(&rep) == 0 && STATE(&rep, 0) == SF_DRAWN && STATE(&rep, 1) == SF_DRAWN && STATE(&rep, 2) == SF_NONE, "the two are drawn: %d", rep.status);
		check(add(0, SLOT0, big, 0, 0, &rep) == 0, "600 x 400 again: %d", rep.status);
		check(add(1, SLOT0, (struct rect){ 620, 0, 1220, 300 }, 0, 0, &rep) == NEG(E2BIG), "and 600 x 300 beside it is E2BIG: %d", rep.status);
		check(add(1, SLOT0, (struct rect){ 620, 0, 1220, 200 }, 0, 0, &rep) == 0, "the slot is still free for what fits: %d", rep.status);
		check(clear(&rep) == 0, "clear");
	}
	free(base);
}

// moving: a surface that moves is drawn again by the helper for as long as it was asked, over a ring or over the canvas.
static void moving(int withring)
{
	struct rep rep;
	const char *name = withring ? "ring" : "canvas";
	check(load(SLOT0, 3, GROW, NULL) == 0, "the program that grows");
	struct rect r = { 20, 20, 80, 80 };
	numbers(0, 0);
	check(add(0, SLOT0, r, 33, 300, &rep) == 0, "a moving surface: %d", rep.status);
	check((withring ? ring(16, 2000, 0, &rep) : plain(&rep)) == 0, "%s + a moving surface", name);
	uint8_t *p0 = snap();
	int c0[3], c1[3], c2[3], c3[3], d[3];
	px(p0, 40, 40, c0);
	check(c0[0] <= 40 + 20, "%s: it begins at what the time was asked as: red %d", name, c0[0]);
	free(p0);
	sleep_ms(150);
	uint8_t *p1 = snap();
	px(p1, 40, 40, c1);
	free(p1);
	sleep_ms(120);
	uint8_t *p2 = snap();
	px(p2, 40, 40, c2);
	free(p2);
	check(c1[0] > c0[0] + 8 && c2[0] > c1[0] + 3, "%s: it is drawn again by itself, its time going on: red %d, %d, %d", name, c0[0], c1[0], c2[0]);
	sleep_ms(500);
	uint8_t *p3 = snap();
	px(p3, 40, 40, c3);
	px(p3, 400, 300, d);
	if (withring) {
		// The ring goes on drawing itself, and no longer with the surface, whose time is over (its green is 0).
		check(c2[1] == 0 && c3[1] >= 30, "ring: a surface whose time is over is not drawn again with the ring: green %d, then %d", c2[1], c3[1]);
	} else {
		uint8_t *p4;
		sleep_ms(200);
		p4 = snap();
		int c4[3];
		px(p4, 40, 40, c4);
		check(c4[0] == c3[0] && c3[0] >= c2[0] && c3[1] == 0, "canvas: a surface whose time is over is drawn no more, and stays as it was last drawn: red %d, %d, %d, %d, %d, green %d",
		      c0[0], c1[0], c2[0], c3[0], c4[0], c3[1]);
		check(c3[0] > 20 && c3[0] <= 255 * 0.5 * 0.34 + 3, "canvas: and it was drawn for 300 ms and no longer (red %d of 38 at most)", c3[0]);
		free(p4);
	}
	free(p3);
	if (getenv("SURF_DUMP_ERR")) { // what the helper said, for finding out why a check fails
		char cmd[300];
		snprintf(cmd, sizeof(cmd), "cat %s >&2", errpath);
		if (system(cmd))
			fprintf(stderr, "(no log)\n");
	}
	// the next request ends it all
	check(plain(&rep) == 0, "plain");
	numbers(0, 0);
}

// video presents a frame of one gray (limited range: 130 of 255) as the decoder gives it, whole over the canvas: op is
// OP_PRESENT_MM21 (16 x 32 tiles, a buffer of 64 x 64) or OP_PRESENT_NV12 (linear, 64 x 48).
static int video(uint32_t op, struct rep *rep)
{
	unsigned bw = 64, bh = op == OP_PRESENT_MM21 ? 64 : 48;
	size_t n = (size_t)bw * bh * 3 / 2;
	uint8_t *gray = malloc(n);
	memset(gray, 128, n);
	int fd = memfd("video", gray, n);
	free(gray);
	uint32_t a[7] = { bw | bh << 16, 0, bw | bh << 16, 0, CW | CH << 16, 0, 0 };
	int st = status(op, a, &fd, 1, rep);
	close(fd);
	return st;
}

// video_between: a decoder's frame arrives while a ring or a surface draws itself. It is the helper's request like
// the others, so it ends what goes on by itself, carries no surface, leaves nothing of its own in the state the ring's
// and the surfaces' frames are drawn in (the same frames after it, byte for byte), and the surfaces still come out right.
static void video_between(void)
{
	struct rep rep;
	fprintf(stderr, "  a decoder's frame between the frames of a ring and of surfaces\n");
	check(load(SLOT0, 3, RED, NULL) == 0, "red again");
	check(ring(0, 0, 0, &rep) == 0, "ring: %d", rep.status);
	uint8_t *base_ring = snap();
	check(plain(&rep) == 0, "plain: %d", rep.status);
	uint8_t *base_plain = snap();
	const size_t size = (size_t)PW * PH * 4;
	const struct rect r = { 20, 20, 80, 80 };
	static const uint32_t ops[2] = { OP_PRESENT_MM21, OP_PRESENT_NV12 };
	for (int v = 0; v < 2; v++)
		for (int withring = 1; withring >= 0; withring--) {
			char name[48];
			snprintf(name, sizeof(name), "op %u over a %s", ops[v], withring ? "ring" : "moving surface");
			check(load(SLOT0, 3, GROW, NULL) == 0, "%s: the program that grows", name);
			numbers(0, 0);
			check(add(0, SLOT0, r, 33, 300, &rep) == 0, "%s: a moving surface: %d", name, rep.status);
			check((withring ? ring(16, 2000, 0, &rep) : plain(&rep)) == 0, "%s: the frame with it: %d", name, rep.status);
			sleep_ms(80);
			uint8_t *a = snap();
			sleep_ms(60);
			uint8_t *b = snap();
			check(memcmp(a, b, size) != 0, "%s: the surface moves before the decoder's frame (the test sees it)", name);
			free(a), free(b);
			check(video(ops[v], &rep) == 0, "%s: the decoder's frame: %d", name, rep.status);
			uint8_t *s0 = snap();
			int in[3], outside[3];
			px(s0, 50, 50, in), px(s0, 200, 200, outside);
			check(near3(in, 130, 130, 130, 3) && near3(outside, 130, 130, 130, 3),
			      "%s: the frame is gray all over, the surface's rectangle too: %d,%d,%d and %d,%d,%d", name, in[0], in[1], in[2], outside[0],
			      outside[1], outside[2]);
			sleep_ms(200);
			uint8_t *s1 = snap();
			check(!memcmp(s0, s1, size), "%s: nothing is drawn over it by itself after it", name);
			free(s0), free(s1);
			// What follows is what it was before: the same ring, the same canvas, byte for byte.
			check(load(SLOT0, 3, RED, NULL) == 0, "red again");
			uint8_t *p;
			check(ring(0, 0, 0, &rep) == 0, "%s: a ring after it: %d", name, rep.status);
			p = snap();
			check(!differs(p, base_ring, NULL, 0), "%s: the ring after it is the ring before it", name);
			free(p);
			check(plain(&rep) == 0, "%s: a canvas after it: %d", name, rep.status);
			p = snap();
			check(!differs(p, base_plain, NULL, 0), "%s: the canvas after it is the canvas before it", name);
			free(p);
		}
	free(base_ring), free(base_plain);
	frame_proof(1, 2);
	frame_proof(0, 3);
}

static void main_session(const char *helper, unsigned cw, unsigned ch, int rot)
{
	fprintf(stderr, "== a %ux%u canvas%s\n", cw, ch, rot ? ", turned onto a portrait panel" : "");
	if (start(helper, cw, ch, rot)) {
		check(0, "the helper did not start");
		return;
	}
	struct rep rep;
	check(status(OP_HELLO, NULL, NULL, 0, &rep) == 0, "hello: %d", rep.status);
	uint8_t *canvas = open_canvas(cw, ch, rot);
	bufs();
	check(load(SLOT0, 3, RED, &rep) == 0 && load(SLOT0 + 1, 3, GREEN, &rep) == 0 && load(SLOT0 + 2, 3, BLUE, &rep) == 0, "three programs: %s", rep.text);
	check(load(0, 0, RINGP, &rep) == 0, "the ring's program: %d %s", rep.status, rep.text);
	// a first frame without any surface, to see what the surface-less helper answers: nothing in the reply's text
	check(plain(&rep) == 0 && word(&rep, 0, 1) == 0 && word(&rep, 1, 1) == 0, "no surfaces, no record");
	check(ring(0, 0, 0, &rep) == 0 && word(&rep, 0, 1) == 0, "no surfaces over a ring, no record");
	fprintf(stderr, "  ring + 2 surfaces, + 3\n");
	frame_proof(1, 2);
	frame_proof(1, 3);
	fprintf(stderr, "  the canvas alone + 2 surfaces, + 3\n");
	frame_proof(0, 2);
	frame_proof(0, 3);
	frame_proof(0, 1);
	frame_proof(1, 1);
	fprintf(stderr, "  surfaces that move\n");
	moving(1);
	moving(0);
	video_between();
	if (cw >= 1240)
		refusals();
	else {
		// the same program in two rectangles, which is what rain beside two things is
		check(load(SLOT0, 3, RED, NULL) == 0, "red again");
		check(add(0, SLOT0, R1, 0, 0, &rep) == 0 && add(1, SLOT0, R2, 0, 0, &rep) == 0, "one program in two rectangles");
		check(plain(&rep) == 0 && STATE(&rep, 0) == SF_DRAWN && STATE(&rep, 1) == SF_DRAWN, "both drawn");
		uint8_t *b = snap();
		check(!not_color(b, &R1, 255, 0, 0, 1) && !not_color(b, &R2, 255, 0, 0, 1), "each in its own rectangle");
		free(b);
	}
	close(sock);
	int ws;
	waitpid(pid, &ws, 0);
	check(WIFEXITED(ws) && WEXITSTATUS(ws) == 0, "the helper exits cleanly when its socket closes (%d)", ws);
	unlink(fbpath);
	unlink(errpath);
	munmap(canvas, (size_t)cw * ch * 4);
}

// ---- with a helper whose draws can be made to take as long as a test wants ----

#define SLOWUS 5000 // a surface whose time is 100 or more takes this much more

// boot starts a helper with a small canvas open, the numbers' buffers made and the ring's program loaded.
static uint8_t *boot_canvas;
static void boot(const char *helper, const char *slow, int nob, int nom)
{
	slow_env = slow, nobudget = nob, nometer = nom;
	if (start(helper, 128, 96, 0)) {
		check(0, "the helper did not start");
		exit(1);
	}
	slow_env = NULL, nobudget = nometer = 0;
	struct rep rep;
	status(OP_HELLO, NULL, NULL, 0, &rep);
	boot_canvas = open_canvas(128, 96, 0);
	bufs();
	check(load(0, 0, RINGP, NULL) == 0, "the ring's program");
}

static const struct rect T0 = { 4, 4, 24, 24 }, T1 = { 40, 4, 60, 24 }, T2 = { 76, 4, 96, 24 };

// frames reads the helper's statistics of its frames under tag: the n and the p50 (ms) of the last window.
static int frames(unsigned tag, unsigned *n, double *p50)
{
	FILE *f = fopen(errpath, "r");
	if (!f)
		return 0;
	char line[512];
	int found = 0;
	while (fgets(line, sizeof(line), f)) {
		unsigned t, nn;
		double a;
		char *s = strstr(line, "frames tag=");
		if (s && sscanf(s, "frames tag=%u n=%u p50=%lf", &t, &nn, &a) == 3 && t == tag)
			*n = nn, *p50 = a, found = 1;
	}
	fclose(f);
	return found;
}

// ring_cost runs a ring that draws itself (every 16 ms, for 300) with `n` surfaces of programs that take SLOWUS each
// (times 100) and says how long a frame of it took, the middle one.
static double ring_cost(const char *helper, int n, int nob, unsigned *frames_n)
{
	boot(helper, "5000@50", nob, 1);
	struct rep rep;
	check(load(SLOT0, 3, RED, NULL) == 0, "program");
	for (int i = 0; i < n; i++) {
		numbers(i, 100);
		check(add(i, SLOT0, i == 0 ? T0 : i == 1 ? T1 : T2, 33, 300, &rep) == 0, "surface %d: %d", i, rep.status);
	}
	check(ring(16, 300, 7, &rep) == 0, "ring + %d surfaces", n);
	sleep_ms(1700); // the window of its frames is said a second after the last one
	unsigned c = 0;
	double p50 = 0;
	check(frames(7, &c, &p50), "the helper says how its frames went (%d surfaces)", n);
	check(finish() == 0, "the helper exits cleanly");
	*frames_n = c;
	return p50;
}

static void guard(const char *helper)
{
	struct rep rep;
	fprintf(stderr, "== surfaces over a budget: left out by turns, the ring's frames held to it\n");
	// Each of three surfaces takes SLOWUS, which is more than a third of the budget: one a frame fits, and the turn goes round.
	boot(helper, "5000@50", 0, 1);
	check(load(SLOT0, 3, RED, NULL) == 0 && load(SLOT0 + 1, 3, GREEN, NULL) == 0 && load(SLOT0 + 2, 3, BLUE, NULL) == 0, "three programs");
	int drawn[3] = { 0 }, skipped[3] = { 0 }, perframe_over = 0, bad_pic = 0;
	const struct rect rs[3] = { T0, T1, T2 };
	const int col[3][3] = { { 255, 0, 0 }, { 0, 255, 0 }, { 0, 0, 255 } };
	// The first draws of the program (its first is not counted by the meter, nor by the budget) are not the turns.
	for (int f = 0; f < 33; f++) {
		for (int i = 0; i < 3; i++) {
			numbers(i, 100);
			if (add(i, SLOT0, rs[i], 0, 0, &rep))
				check(0, "surface %d refused: %d", i, rep.status);
		}
		check(ring(0, 0, 0, &rep) == 0, "frame %d", f);
		if (f < 3)
			continue;
		int d = 0;
		uint8_t *b = snap();
		for (int i = 0; i < 3; i++) {
			unsigned s = STATE(&rep, i);
			d += s == SF_DRAWN;
			drawn[i] += s == SF_DRAWN, skipped[i] += s == SF_SKIPPED;
			// what the reply says is what the picture shows: a surface left out is not in it, and is not half in it
			int in_pic = !not_color(b, &rs[i], col[0][0], col[0][1], col[0][2], 1);
			int c[3];
			px(b, rs[i].x0 + 3, rs[i].y0 + 3, c);
			bad_pic += (s == SF_DRAWN) != in_pic || (s == SF_SKIPPED && near3(c, 255, 0, 0, 3));
			check(s == SF_DRAWN || s == SF_SKIPPED, "frame %d: surface %d is %u", f, i, s);
		}
		free(b);
		perframe_over += d > 1;
	}
	check(drawn[0] + drawn[1] + drawn[2] == 30 && abs(drawn[0] - 10) <= 1 && abs(drawn[1] - 10) <= 1 && abs(drawn[2] - 10) <= 1 &&
		      skipped[0] + skipped[1] + skipped[2] == 60,
	      "30 frames, one surface a frame, each its turn: drawn %d %d %d, left out %d %d %d", drawn[0], drawn[1], drawn[2], skipped[0], skipped[1], skipped[2]);
	check(!perframe_over, "no frame drew more of them than the budget holds: %d did", perframe_over);
	check(!bad_pic, "what the reply says of each surface is what the picture shows: %d frames disagree", bad_pic);
	check(finish() == 0, "the helper exits cleanly");

	fprintf(stderr, "  negative control: the budget off\n");
	boot(helper, "5000@50", 1, 1);
	check(load(SLOT0, 3, RED, NULL) == 0, "program");
	int all = 0;
	for (int f = 0; f < 6; f++) {
		for (int i = 0; i < 3; i++) {
			numbers(i, 100);
			add(i, SLOT0, rs[i], 0, 0, &rep);
		}
		check(ring(0, 0, 0, &rep) == 0, "frame %d", f);
		all += STATE(&rep, 0) == SF_DRAWN && STATE(&rep, 1) == SF_DRAWN && STATE(&rep, 2) == SF_DRAWN;
	}
	check(all == 6, "with the budget off all three are drawn every frame: %d of 6", all);
	check(finish() == 0, "the helper exits cleanly");

	fprintf(stderr, "  the ring's frames\n");
	unsigned n0, n3, n3b;
	double p0 = ring_cost(helper, 0, 0, &n0), p3 = ring_cost(helper, 3, 0, &n3), p3b = ring_cost(helper, 3, 1, &n3b);
	fprintf(stderr, "  a ring frame: %.1f ms alone (%u frames), %.1f ms with three surfaces held to the budget (%u), %.1f ms without it (%u)\n", p0, n0, p3, n3, p3b, n3b);
	check(p3 <= p0 + 8.0 + 3.0, "a ring frame with three surfaces takes no more than the budget over what it takes alone: %.1f against %.1f", p3, p0);
	check(p3b >= p0 + 12.0, "negative control: with the budget off the three take their 15 ms (%.1f against %.1f)", p3b, p0);
	check(p3b > p3 + 5.0, "negative control: and the budget is what held it (%.1f against %.1f)", p3b, p3);

	fprintf(stderr, "== a program let go while its surface moves: it and nothing else\n");
	// The slow one is surface 2 and the one that grows is surface 0: the first frame draws both (the slow one's draws
	// are not known yet), then they take turns, the slow one every other frame, until the meter has seen enough.
	boot(helper, "12000@50", 0, 0);
	check(load(SLOT0, 3, GROW, NULL) == 0 && load(SLOT0 + 1, 3, RED, NULL) == 0, "programs");
	numbers(0, 0);
	numbers(2, 100); // 12 ms a draw: over the meter's own 8 ms
	check(add(0, SLOT0, T0, 33, 300, &rep) == 0 && add(2, SLOT0 + 1, T2, 33, 300, &rep) == 0, "the surfaces");
	check(ring(16, 1000, 0, &rep) == 0 && STATE(&rep, 0) == SF_DRAWN && STATE(&rep, 2) == SF_DRAWN, "the frame: %d %u %u", rep.status, STATE(&rep, 0), STATE(&rep, 2));
	sleep_ms(60);
	int c_early[3], c_late[3];
	uint8_t *b = snap();
	px(b, 14, 14, c_early);
	free(b);
	sleep_ms(190);
	b = snap();
	px(b, 14, 14, c_late);
	free(b);
	check(c_late[0] > c_early[0] + 15 && c_late[1] == 0, "the surface that grows goes on being drawn while the other is let go: red %d, then %d", c_early[0], c_late[0]);
	sleep_ms(400); // every surface's time is over, and the ring still draws itself (for 1000)
	numbers(2, 100);
	int st = add(2, SLOT0 + 1, T2, 33, 300, &rep);
	check(st == NEG(ECANCELED) && (rep.a[2] & 0xff) == 1, "the request for the program let go in its own redraws is refused, with the soft threshold in the reply: %d, flags %u", st,
	      rep.a[2] & 0xff);
	numbers(0, 0);
	check(add(0, SLOT0, T0, 0, 0, &rep) == 0, "the other program is taken as before: %d", rep.status);
	check(ring(0, 0, 0, &rep) == 0 && STATE(&rep, 0) == SF_DRAWN && STATE(&rep, 2) == SF_NONE, "and drawn over the ring: %d %u %u", rep.status, STATE(&rep, 0), STATE(&rep, 2));
	b = snap();
	px(b, 14, 14, c_late);
	check(near3(c_late, 0, 0, 0, 0) || c_late[1] == 0, "it is in the picture: %d,%d,%d", c_late[0], c_late[1], c_late[2]);
	free(b);
	// what the helper said of it: one program let go, and it is the slow one's
	FILE *f = fopen(errpath, "r");
	int lines = 0, ours = 0;
	char line[512];
	while (f && fgets(line, sizeof(line), f)) {
		lines += strstr(line, "unloaded") != NULL;
		ours += strstr(line, "add-on program 13 unloaded") != NULL;
	}
	if (f)
		fclose(f);
	check(lines == 1 && ours == 1, "the helper let one program go, the slow one's (slot 13): %d lines, %d of slot 13", lines, ours);
	check(finish() == 0, "the helper exits cleanly");
}

int main(int argc, char **argv)
{
	const char *guardb = NULL, *helper = NULL;
	for (int i = 1; i < argc; i++) {
		if (!strcmp(argv[i], "--guard") && i + 1 < argc)
			guardb = argv[++i];
		else if (!helper)
			helper = argv[i];
		else
			helper = NULL, i = argc;
	}
	if (!helper) {
		fprintf(stderr, "usage: %s <techo5-gpu> [--guard <techo5-gpu built with -DTECHO5_GPU_TEST>]\n", argv[0]);
		return 2;
	}
	main_session(helper, 1280, 800, 1);
	main_session(helper, 640, 360, 0);
	if (guardb)
		guard(guardb);
	fprintf(stderr, "%d checks, %d failed\n", checks, failures);
	return failures ? 1 : 0;
}
