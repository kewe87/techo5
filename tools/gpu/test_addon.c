// test_addon.c - runs techo5-gpu itself, the binary, on whatever GLES 2 there is (the software one,
// llvmpipe, with no GPU), and asks it for an add-on's look as echod does, over the socket on fd 3: what the
// helper does with OP_FX_PROGRAM's class 3 and with OP_FX_ADDON, on a stand-in panel (the helper's own
// TECHO5_GPU_FB_TEST, a file that is the framebuffer).
//
//	cc -O2 -Wall -Wextra -o test_addon test_addon.c        (no libraries: it speaks to the helper's socket)
//	./test_addon /path/to/techo5-gpu [shader-corpus directory]     (from tools/gpu, where shader-corpus/ is)
//
// The helper must have been built for this machine, and EGL must find a software driver (in an Alpine
// root: mesa-dri-gallium, mesa-egl, mesa-gles; LIBGL_ALWAYS_SOFTWARE=1 is set here). It exits 0 when every
// check holds. What it holds to:
//
//   - a program that is valid is drawn, over its rectangle, and the page outside the rectangle is, byte for
//     byte, what a plain present of the same canvas leaves;
//   - a program that declares a uniform or a sampler of its own, reads the canvas, has a main, uses the
//     preprocessor or a while, or is too long is refused, with the compiler's or the helper's reason;
//   - every source of tools/gpu/shader-corpus is held to as echod's addonapi holds it: ok-*.glsl taken,
//     bad-*.glsl refused by the helper's own check (they are valid GLSL ES 1.00 the compiler would take);
//   - the request's every field is held to what it may be (the rectangle in the canvas and no more than
//     600 a side, slots, texture slots and their sizes and sum, numbers that are numbers, the phase, the
//     numbers meant to be 0), by the helper itself, and a number over its range is put in range;
//   - every and for are clamped, a look that moves is drawn again by the helper and stops by itself;
//   - the lift and the color matrix reach the look as they do an item;
//   - every source of the corpus is also put to `techo5-gpu --check-shader` (check_client.h), which decides as the
//     loader does and says the loader's words;
//   - with --guard <a helper built with -DTECHO5_GPU_TEST>, which makes each add-on draw take as long as
//     TECHO5_GPU_SLOW says: the meter of a program's draws (see "the meter of an add-on's draws" in techo5-gpu.c):
//     a fast program is never let go; the soft threshold, 5 slow draws among the last 30, with each side of it
//     (slow ones at 2, 10, 18, 26, 34 are no more than 4 in any 30; the next is the 5th); the hard threshold, one
//     draw over 100 ms, and 90 ms is only the soft one; a GPU that does not answer the probe ends the helper (70);
//     a look that moves is let go by its own redraws; two programs are two meters.
//
//	./test_addon /path/to/techo5-gpu --transcript <file>
//
// writes down what the helper does with no add-on at all (each request, its reply, the page it leaves, as numbers),
// for a helper before a change and after it to be compared with cmp.
#define _GNU_SOURCE
#include <dirent.h>
#include <errno.h>
#include <fcntl.h>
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

#include "check_client.h"

enum {
	OP_HELLO = 1, OP_DISPLAY_OPEN = 2, OP_PRESENT = 3, OP_COLOR = 8, OP_LIFT = 9,
	OP_FX_PROGRAM = 11, OP_FX_TEXTURE = 12, OP_FX_PRESENT = 13, OP_FX_ADDON = 16,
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

#define SLOT0 12  // ADDON_SLOT0
#define TEX0 6    // ADDON_TEX0
#define NFLOATS 44
// the numbers' buffer, as echod writes it
enum { F_TIME = 0, F_LEVEL, F_PHASE, F_FADE, F_SBEAT, F_SFLASH, F_RES0, F_RES1, F_BANDS = 8, F_PRM = 28 };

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

static double now_ms(void)
{
	struct timespec t;
	clock_gettime(CLOCK_MONOTONIC, &t);
	return t.tv_sec * 1e3 + t.tv_nsec / 1e6;
}

// ---- the helper's process ----

static int sock = -1;
static pid_t pid;
static const char *slow_env; // TECHO5_GPU_SLOW for the next helper started, or NULL
static int probe_fail;       // TECHO5_GPU_PROBE_FAIL for it
static char fbpath[256];
static unsigned PW, PH, CW, CH;
static int rotated;

static int start(const char *helper, unsigned cw, unsigned ch, int rot)
{
	CW = cw, CH = ch, rotated = rot;
	PW = rot ? ch : cw, PH = rot ? cw : ch;
	snprintf(fbpath, sizeof(fbpath), "/tmp/test_addon_fb_%d", getpid());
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
		char spec[300];
		snprintf(spec, sizeof(spec), "%ux%u:%s", PW, PH, fbpath);
		setenv("TECHO5_GPU_FB_TEST", spec, 1);
		setenv("LIBGL_ALWAYS_SOFTWARE", "1", 1);
		setenv("TECHO5_GPU_CLOCK", "off", 1);
		if (slow_env)
			setenv("TECHO5_GPU_SLOW", slow_env, 1); // a test build's, which makes each add-on draw take longer
		if (probe_fail)
			setenv("TECHO5_GPU_PROBE_FAIL", "1", 1);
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

// ---- requests ----

static float *nums; // the numbers' buffer, mapped here and in the helper
static int numsfd = -1;
static int numsgiven;

static void nums_reset(void)
{
	memset(nums, 0, NFLOATS * sizeof(float));
	nums[F_FADE] = 1;
}

static int load(uint32_t slot, uint32_t class, const char *src, struct rep *rep)
{
	int fd = memfd("src", src, strlen(src));
	uint32_t a[7] = { slot, class };
	int st = status(OP_FX_PROGRAM, a, &fd, 1, rep);
	close(fd);
	return st;
}

static int show(uint32_t slot, unsigned x0, unsigned y0, unsigned x1, unsigned y1, uint32_t flags, uint32_t every,
		uint32_t dur, uint32_t reads, struct rep *rep)
{
	uint32_t a[7] = { flags, slot, x0 | y0 << 16, x1 | y1 << 16, every, dur, reads };
	int st = status(OP_FX_ADDON, a, numsgiven ? NULL : &numsfd, numsgiven ? 0 : 1, rep);
	if (!st)
		numsgiven = 1;
	return st;
}

static int plain(void)
{
	uint32_t a[7] = { 0 };
	return status(OP_PRESENT, a, NULL, 0, NULL);
}

static void texture(uint32_t slot, uint32_t w, uint32_t h, const uint8_t *pix, int *st)
{
	size_t n = (size_t)w * h * 4;
	uint8_t *z = pix ? NULL : calloc(1, n);
	int fd = memfd("tex", pix ? pix : z, n);
	uint32_t a[7] = { slot, w, h, 0 };
	*st = status(OP_FX_TEXTURE, a, &fd, 1, NULL);
	close(fd);
	free(z);
}

static int one(const char *name, const char *src, uint32_t slot)
{
	struct rep rep;
	int st = load(slot, 3, src, &rep);
	if (st)
		fprintf(stderr, "  %s: %d %s\n", name, st, rep.text);
	return st;
}

#define NEG(e) (-(e))

// ---- the corpus of sources that echod's addonapi (shader_loops_test.go, TestShaderCorpus) is held to as well:
// every ok-*.glsl of the directory is taken and every bad-*.glsl refused, by the helper's own check (the reason is
// its "line N: ...", not the compiler's, whose reasons begin with the source's own numbers)
static const char *corpus_dir = "shader-corpus";

static const char *helper_path; // the helper under test, for the check process the corpus is also put to

static void corpus(void)
{
	DIR *d = opendir(corpus_dir);
	if (!d) {
		check(0, "the corpus %s: %s", corpus_dir, strerror(errno));
		return;
	}
	int oks = 0, bads = 0;
	for (struct dirent *e; (e = readdir(d));) {
		const char *n = e->d_name;
		size_t len = strlen(n);
		if (n[0] == '.')
			continue;
		int ok = !strncmp(n, "ok-", 3), bad = !strncmp(n, "bad-", 4);
		if (len < 6 || strcmp(n + len - 5, ".glsl") || ok == bad) {
			check(0, "%s is neither ok-*.glsl nor bad-*.glsl", n);
			continue;
		}
		char path[512], *src = calloc(1, 9000);
		snprintf(path, sizeof(path), "%s/%s", corpus_dir, n);
		FILE *f = fopen(path, "rb");
		size_t got = f ? fread(src, 1, 8999, f) : 0;
		if (f)
			fclose(f);
		if (!got) {
			check(0, "%s cannot be read", path);
			free(src);
			continue;
		}
		struct rep rep;
		int st = load(SLOT0 + 3, 3, src, &rep);
		// The same source put to the check process (--check-shader), whose decision is the loader's: taken or
		// refused as it is, and refused with the loader's own words.
		struct check_result cr;
		check_run(helper_path, NULL, 16, 16, 900000, 900000, 60000, src, got, &cr);
		free(src);
		if (ok) {
			oks++;
			check(st == 0, "%s is refused: %d %s", n, st, rep.text);
			check(cr.code == 0 && !strcmp(cr.verdict, "ok"), "%s is not taken by the check: exit %d \"%s\"", n, cr.code, cr.detail);
		} else {
			bads++;
			check(st == NEG(EINVAL) && !strncmp(rep.text, "line ", 5), "%s: %d \"%s\", want EINVAL with the helper's own reason", n, st,
			      rep.text);
			check(cr.code == 10 && !strcmp(cr.detail, rep.text), "%s: the check says exit %d \"%s\", the loader \"%s\"", n, cr.code, cr.detail,
			      rep.text);
		}
	}
	closedir(d);
	check(oks >= 10 && bads >= 30, "the corpus has %d ok and %d bad sources, which is less than it did", oks, bads);
	fprintf(stderr, "  corpus: %d taken, %d refused\n", oks, bads);
}

static void session(const char *helper, unsigned cw, unsigned ch, int rot)
{
	fprintf(stderr, "== a %ux%u canvas%s\n", cw, ch, rot ? ", turned onto a portrait panel" : "");
	if (start(helper, cw, ch, rot)) {
		check(0, "the helper did not start");
		return;
	}
	struct rep rep;
	check(status(OP_HELLO, NULL, NULL, 0, &rep) == 0, "hello: %d", rep.status);
	fprintf(stderr, "  renderer: %s\n", rep.text);

	// The canvas: a flat color, with a stripe so that its orientation shows.
	int cfd = memfd_create("canvas", 0);
	if (cfd < 0 || ftruncate(cfd, (off_t)cw * ch * 4))
		exit(2);
	uint8_t *canvas = mmap(NULL, (size_t)cw * ch * 4, PROT_READ | PROT_WRITE, MAP_SHARED, cfd, 0);
	for (size_t i = 0; i < (size_t)cw * ch; i++) {
		canvas[i * 4] = 10, canvas[i * 4 + 1] = 20, canvas[i * 4 + 2] = 30, canvas[i * 4 + 3] = 255;
	}
	uint32_t open_a[7] = { cw, ch, rot };
	check(status(OP_DISPLAY_OPEN, open_a, &cfd, 1, &rep) == 0 && rep.a[0] == PW && rep.a[1] == PH,
	      "display open: %d, panel %ux%u", rep.status, rep.a[0], rep.a[1]);

	numsgiven = 0;
	numsfd = memfd_create("nums", 0);
	if (numsfd < 0 || ftruncate(numsfd, NFLOATS * sizeof(float)))
		exit(2);
	nums = mmap(NULL, NFLOATS * sizeof(float), PROT_READ | PROT_WRITE, MAP_SHARED, numsfd, 0);
	nums_reset();

	// The page as a plain present leaves it, to compare what is outside a look's rectangle against.
	check(plain() == 0, "plain present");
	uint8_t *page = snap();
	int c[3];
	px(page, 5, 5, c);
	check(near3(c, 10, 20, 30, 1), "the plain page is the canvas: %d,%d,%d", c[0], c[1], c[2]);

	unsigned rx0 = 32, ry0 = 24, rx1 = 96, ry1 = 72;

	// ---- a valid look, drawn in its rectangle and only there
	check(one("red", "vec4 shade(vec2 p) { return vec4(1.0, 0.0, 0.0, 1.0); }\n", SLOT0) == 0, "a valid program is refused");
	check(show(SLOT0, rx0, ry0, rx1, ry1, 0, 0, 0, 0, &rep) == 0, "present of a valid look: %d", rep.status);
	uint8_t *b = snap();
	int bad_out = 0, bad_in = 0;
	for (unsigned y = 0; y < ch; y++)
		for (unsigned x = 0; x < cw; x++) {
			int in = x >= rx0 && x < rx1 && y >= ry0 && y < ry1;
			int p[3], q[3];
			px(b, x, y, p);
			px(page, x, y, q);
			if (in && !near3(p, 255, 0, 0, 1))
				bad_in++;
			if (!in && !near3(p, q[0], q[1], q[2], 0))
				bad_out++;
		}
	check(!bad_in, "%d pixels of the rectangle are not the look's", bad_in);
	check(!bad_out, "%d pixels outside the rectangle are not what the page was", bad_out);
	free(b);

	// ---- fade, and blending over the page
	nums[F_FADE] = 0.5f;
	check(show(SLOT0, rx0, ry0, rx1, ry1, 0, 0, 0, 0, &rep) == 0, "fade 0.5");
	b = snap();
	px(b, 40, 30, c);
	check(near3(c, 128 + 5, 10, 15, 3), "red at half over 10,20,30 is 133,10,15: %d,%d,%d", c[0], c[1], c[2]);
	free(b);
	nums[F_FADE] = 0;
	check(show(SLOT0, rx0, ry0, rx1, ry1, 0, 0, 0, 0, &rep) == 0, "fade 0");
	b = snap();
	px(b, 40, 30, c);
	check(near3(c, 10, 20, 30, 1), "fade 0 leaves the page: %d,%d,%d", c[0], c[1], c[2]);
	free(b);
	nums_reset();

	// ---- the numbers reach the program
	check(one("numbers",
		  "vec4 shade(vec2 p) { return vec4(level, bands[17] + 0.5 * bands[0], prm3.w * 0.001, 1.0); }\n", SLOT0) == 0,
	      "numbers program refused");
	nums[F_LEVEL] = 0.5f, nums[F_BANDS + 17] = 0.25f, nums[F_BANDS] = 0.5f, nums[F_PRM + 15] = 500;
	check(show(SLOT0, rx0, ry0, rx1, ry1, 0, 0, 0, 0, &rep) == 0, "numbers present");
	b = snap();
	px(b, 50, 40, c);
	check(near3(c, 128, 128, 128, 2), "level .5, bands 17 .25 and 0 .5, prm 500: 128,128,128: %d,%d,%d", c[0], c[1], c[2]);
	free(b);
	check(one("times", "vec4 shade(vec2 p) { return vec4(time * 0.01, sinceBeat * 0.01, sinceFlash * 0.01 + phase * 0.1, 1.0); }\n", SLOT0) == 0,
	      "times program refused");
	nums_reset();
	nums[F_TIME] = 20, nums[F_SBEAT] = 30, nums[F_SFLASH] = 40, nums[F_PHASE] = 2;
	check(show(SLOT0, rx0, ry0, rx1, ry1, 0, 0, 0, 0, &rep) == 0, "times present");
	b = snap();
	px(b, 50, 40, c);
	check(near3(c, 51, 77, 153, 3), "time 20, beat 30, flash 40, phase 2: 51,77,153: %d,%d,%d", c[0], c[1], c[2]);
	free(b);
	// The pixel p: from the rectangle's top left, x across and y down, whatever the panel's turn.
	check(one("p", "vec4 shade(vec2 p) { return vec4(p.x / size.x, p.y / size.y, 0.0, 1.0); }\n", SLOT0) == 0, "p program refused");
	nums_reset();
	check(show(SLOT0, rx0, ry0, rx1, ry1, 0, 0, 0, 0, &rep) == 0, "p present");
	b = snap();
	int bad = 0;
	for (unsigned y = ry0; y < ry1; y += 7)
		for (unsigned x = rx0; x < rx1; x += 5) {
			px(b, x, y, c);
			int er = (int)((x - rx0 + 0.5) / (rx1 - rx0) * 255 + 0.5), eg = (int)((y - ry0 + 0.5) / (ry1 - ry0) * 255 + 0.5);
			if (!near3(c, er, eg, 0, 3))
				bad++;
		}
	check(!bad, "%d pixels of p.x, p.y are not where they should be", bad);
	free(b);

	// ---- the canvas is not there to read: t0 with no picture given is clear, and the page shows as it was
	check(one("clear", "vec4 shade(vec2 p) { return texture2D(t0, p / size) + texture2D(t3, p / size); }\n", SLOT0) == 0, "clear program refused");
	check(show(SLOT0, rx0, ry0, rx1, ry1, 0, 0, 0, 0, &rep) == 0, "clear present");
	b = snap();
	px(b, 50, 40, c);
	check(near3(c, 10, 20, 30, 0), "a picture not given is clear, and the canvas is not read: %d,%d,%d", c[0], c[1], c[2]);
	free(b);

	// ---- pictures: slots 6 to 9 only, by size and by sum
	uint8_t quad[16] = { 255, 0, 0, 255, 0, 255, 0, 255, 0, 0, 255, 255, 255, 255, 255, 255 };
	int st;
	texture(TEX0, 2, 2, quad, &st);
	check(st == 0, "a 2x2 picture in slot 6: %d", st);
	check(one("tex", "vec4 shade(vec2 p) { return texture2D(t0, p / size); }\n", SLOT0) == 0, "tex program refused");
	check(show(SLOT0, rx0, ry0, rx1, ry1, 0, 0, 0, 1u << TEX0, &rep) == 0, "present reading slot 6: %d", rep.status);
	b = snap();
	int p1[3], p2[3], p3[3], p4[3];
	px(b, rx0 + 5, ry0 + 5, p1), px(b, rx1 - 5, ry0 + 5, p2), px(b, rx0 + 5, ry1 - 5, p3), px(b, rx1 - 5, ry1 - 5, p4);
	check(near3(p1, 255, 0, 0, 2) && near3(p2, 0, 255, 0, 2) && near3(p3, 0, 0, 255, 2) && near3(p4, 255, 255, 255, 2),
	      "the picture's four corners: %d,%d,%d %d,%d,%d %d,%d,%d %d,%d,%d", p1[0], p1[1], p1[2], p2[0], p2[1], p2[2], p3[0], p3[1],
	      p3[2], p4[0], p4[1], p4[2]);
	free(b);
	texture(TEX0, 1025, 1, NULL, &st);
	check(st == NEG(E2BIG), "a picture 1025 wide in an add-on's slot: %d, want E2BIG", st);
	texture(TEX0, 1, 1025, NULL, &st);
	check(st == NEG(E2BIG), "a picture 1025 high in an add-on's slot: %d, want E2BIG", st);
	texture(TEX0, 1024, 1024, NULL, &st);
	check(st == 0, "1024x1024 (4 MiB) in slot 6: %d", st);
	texture(TEX0 + 1, 1024, 512, NULL, &st);
	check(st == 0, "1024x512 (2 MiB) in slot 7, 6 MiB in all: %d", st);
	texture(TEX0 + 2, 1, 1, NULL, &st);
	check(st == NEG(E2BIG), "a picture past 6 MiB in all: %d, want E2BIG", st);
	texture(TEX0, 2, 2, quad, &st);
	check(st == 0, "slot 6 back to 2x2 frees its share: %d", st);
	texture(TEX0 + 2, 1, 1, NULL, &st);
	check(st == 0, "and a picture fits again: %d", st);
	texture(3, 1500, 600, NULL, &st);
	check(st == 0, "a slot that is not an add-on's keeps its size limits (1500x600 in slot 3): %d", st);
	texture(3, 1, 1, NULL, &st);
	// reads, bad
	check(show(SLOT0, rx0, ry0, rx1, ry1, 0, 0, 0, 1u << 5, NULL) == NEG(EINVAL), "reads slot 5");
	check(show(SLOT0, rx0, ry0, rx1, ry1, 0, 0, 0, 1u << 10, NULL) == NEG(EINVAL), "reads slot 10");
	check(show(SLOT0, rx0, ry0, rx1, ry1, 0, 0, 0, 1u << 9, NULL) == NEG(EINVAL), "reads slot 9, which has no picture");
	check(show(SLOT0, rx0, ry0, rx1, ry1, 0, 0, 0, 0x80000000u, NULL) == NEG(EINVAL), "reads bit 31");

	// ---- programs the helper refuses
	struct {
		const char *name, *src;
	} bad_src[] = {
		{ "canvas", "vec4 shade(vec2 p) { return texture2D(canvas, p / size); }\n" },
		{ "own uniform", "uniform float mine;\nvec4 shade(vec2 p) { return vec4(mine); }\n" },
		{ "own uniform vec4", "uniform vec4 mine[2];\nvec4 shade(vec2 p) { return mine[1]; }\n" },
		{ "own sampler", "uniform sampler2D foo;\nvec4 shade(vec2 p) { return texture2D(foo, p / size); }\n" },
		{ "t4", "vec4 shade(vec2 p) { return texture2D(t4, p / size); }\n" },
		{ "own main", "void main() { }\nvec4 shade(vec2 p) { return vec4(1.0); }\n" },
		{ "an attribute", "attribute vec2 pos2;\nvec4 shade(vec2 p) { return vec4(pos2, 0.0, 1.0); }\n" },
		{ "a varying", "varying vec2 uv;\nvec4 shade(vec2 p) { return vec4(uv, 0.0, 1.0); }\n" },
		{ "no shade", "vec4 other(vec2 p) { return vec4(1.0); }\n" },
		{ "a version line", "#version 100\nvec4 shade(vec2 p) { return vec4(1.0); }\n" },
		{ "a define", "#define X 1.0\nvec4 shade(vec2 p) { return vec4(X); }\n" },
		{ "an extension", "#extension GL_OES_standard_derivatives : enable\nvec4 shade(vec2 p) { return vec4(dFdx(p.x)); }\n" },
		{ "while", "vec4 shade(vec2 p) { float x = 0.0; while (x < 3.0) { x += 1.0; } return vec4(x); }\n" },
		{ "do", "vec4 shade(vec2 p) { float x = 0.0; do { x += 1.0; } while (x < 3.0); return vec4(x); }\n" },
		{ "gl_FragCoord", "vec4 shade(vec2 p) { return vec4(gl_FragCoord.x); }\n" },
		{ "a backslash", "vec4 shade(vec2 p) { return vec4(1.0); } // \\\n}\n" },
		{ "a non-ASCII byte", "vec4 shade(vec2 p) { return vec4(1.0); } // \xc3\xa9\n" },
		{ "a loop of a variable bound", "vec4 shade(vec2 p) { float x = 0.0; for (int i = 0; i < int(time); i++) { x += 1.0; } return vec4(x); }\n" },
		{ "a loop with no braces", "vec4 shade(vec2 p) { float x = 0.0; for (int i = 0; i < 4; i++) x += 1.0; return vec4(x); }\n" },
		{ "a loop of 33 runs", "vec4 shade(vec2 p) { float x = 0.0; for (int i = 0; i < 33; i++) { x += 1.0; } return vec4(x); }\n" },
		{ "a loop that counts down", "vec4 shade(vec2 p) { float x = 0.0; for (int i = 0; i < 4; i--) { x += 1.0; } return vec4(x); }\n" },
		{ "a loop that moves its own variable", "vec4 shade(vec2 p) { float x = 0.0; for (int i = 0; i < 4; i++) { i -= 1; x += 1.0; } return vec4(x); }\n" },
		{ "a loop that bounds itself by a local", "vec4 shade(vec2 p) { float x = 0.0; int n = 4; for (int i = 0; i < n; i++) { x += 1.0; } return vec4(x); }\n" },
		{ "loops of 17 in 17 and 16", "vec4 shade(vec2 p) { float x = 0.0; for (int i = 0; i < 17; i++) { for (int j = 0; j < 16; j++) { x += 1.0; } } return vec4(x); }\n" },
		{ "an endless loop", "vec4 shade(vec2 p) { float x = 0.0; for (;;) { x += 1.0; } return vec4(x); }\n" },
		{ "a syntax error", "vec4 shade(vec2 p) { return vec4(1.0 }\n" },
	};
	for (size_t i = 0; i < sizeof(bad_src) / sizeof(bad_src[0]); i++) {
		int st = one(bad_src[i].name, bad_src[i].src, SLOT0 + 1);
		check(st == NEG(EINVAL), "program with %s: %d, want EINVAL", bad_src[i].name, st);
	}
	// The loops that are allowed: a const bound, <=, a step, 16 in 16 (256 runs), a loop in a loop in a function.
	check(one("loops",
		  "const int N = 8;\nfloat f(float a) { for (int k = 0; k < N; k += 2) { a += 0.01; } return a; }\n"
		  "vec4 shade(vec2 p) { float x = 0.0; for (int i = 0; i <= 8; i++) { x += f(1.0); } /* for (int z = 0; z < 99; z++) */\n"
		  "  for (int a = 0; a < 4; a++) { for (int b = 0; b < 4; b++) { x += 0.1; } } return vec4(0.0, 0.0, 0.0, 1.0); }\n", SLOT0) == 0,
	      "loops that are allowed are refused");
	char *big = malloc(9000);
	memset(big, ' ', 8999);
	big[8999] = 0;
	memcpy(big, "vec4 shade(vec2 p) { return vec4(1.0); }", 40);
	check(one("8999 bytes", big, SLOT0 + 1) == NEG(EINVAL), "a source over 8192 bytes");
	free(big);
	check(one("slot 11", "vec4 shade(vec2 p) { return vec4(1.0); }\n", SLOT0 - 1) == NEG(EINVAL), "a class 3 program in slot 11");
	check(one("slot 16", "vec4 shade(vec2 p) { return vec4(1.0); }\n", 16) == NEG(EINVAL), "a class 3 program in slot 16");
	// A refused program leaves nothing in its slot, and the one that was valid in another is still drawn.
	check(show(SLOT0 + 1, rx0, ry0, rx1, ry1, 0, 0, 0, 0, NULL) == NEG(EINVAL), "a present of the slot a refused program left");
	// A valid program in the slot after, still as valid
	check(one("ok2", "vec4 shade(vec2 p) { return vec4(0.0, 1.0, 0.0, 1.0); }\n", SLOT0 + 1) == 0, "a second valid program");
	check(show(SLOT0 + 1, rx0, ry0, rx1, ry1, 0, 0, 0, 0, &rep) == 0, "its present");
	b = snap();
	px(b, 50, 40, c);
	check(near3(c, 0, 255, 0, 1), "slot 13 draws green: %d,%d,%d", c[0], c[1], c[2]);
	free(b);

	// ---- the corpus of sources both checkers are held to
	corpus();

	// ---- the other classes keep to theirs
	check(load(2, 0, "vec3 fx(vec2 c) { return page(c); }\n", &rep) == 0, "a frame program in slot 2 (as before)");
	uint32_t fa[7] = { 0, SLOT0 };
	check(status(OP_FX_PRESENT, fa, NULL, 0, NULL) == NEG(EINVAL), "OP_FX_PRESENT of an add-on's program is refused");
	uint32_t fb[7] = { 0, 2, rx0 | ry0 << 16, rx1 | ry1 << 16 };
	check(status(OP_FX_ADDON, fb, &numsfd, 0, NULL) == NEG(EINVAL), "OP_FX_ADDON of a frame program is refused");
	check(one("again", "vec4 shade(vec2 p) { return vec4(1.0, 0.0, 0.0, 1.0); }\n", SLOT0) == 0, "reload slot 12");

	// ---- the fields of a request, each held to what it may be, by the helper
	struct {
		const char *name;
		unsigned x0, y0, x1, y1;
		uint32_t flags;
	} rects[] = {
		{ "empty", 10, 10, 10, 20, 0 },
		{ "upside down", 20, 10, 10, 20, 0 },
		{ "past the canvas on the right", 10, 10, cw + 1, 40, 0 },
		{ "past the canvas below", 10, 10, 40, ch + 1, 0 },
		{ "601 wide", 0, 0, 601, 10, 0 },
		{ "601 high", 0, 0, 10, 601, 0 },
		{ "a flag nobody has", 10, 10, 40, 40, 2 },
		{ "a flag nobody has, too", 10, 10, 40, 40, 0x80000000u },
	};
	for (size_t i = 0; i < sizeof(rects) / sizeof(rects[0]); i++) {
		int st = show(SLOT0, rects[i].x0, rects[i].y0, rects[i].x1, rects[i].y1, rects[i].flags, 0, 0, 0, NULL);
		check(st == NEG(EINVAL), "a rectangle %s: %d, want EINVAL", rects[i].name, st);
	}
	if (cw >= 600 && ch >= 600)
		check(show(SLOT0, 0, 0, 600, 600, 0, 0, 0, 0, NULL) == 0, "a rectangle of 600x600 is drawn");
	check(show(SLOT0, 0, 0, cw < 600 ? cw : 600, 10, 0, 0, 0, 0, NULL) == 0, "a rectangle at the canvas's corner and edge");
	// numbers that are not numbers, a phase that is not an index, what is meant to be 0
	struct {
		const char *name;
		int at;
		float v;
	} badnums[] = {
		{ "NaN time", F_TIME, __builtin_nanf("") },
		{ "Inf level", F_LEVEL, __builtin_inff() },
		{ "-Inf fade", F_FADE, -__builtin_inff() },
		{ "NaN band", F_BANDS + 3, __builtin_nanf("") },
		{ "Inf prm", F_PRM + 9, __builtin_inff() },
		{ "NaN since beat", F_SBEAT, __builtin_nanf("") },
		{ "phase 5", F_PHASE, 5 },
		{ "phase -1", F_PHASE, -1 },
		{ "phase 1.5", F_PHASE, 1.5f },
		{ "reserved 0", F_RES0, 1 },
		{ "reserved 1", F_RES1, 1e-30f },
		{ "band 18", F_BANDS + 18, 0.5f },
		{ "band 19", F_BANDS + 19, 0.5f },
	};
	for (size_t i = 0; i < sizeof(badnums) / sizeof(badnums[0]); i++) {
		nums_reset();
		nums[badnums[i].at] = badnums[i].v;
		int st = show(SLOT0, rx0, ry0, rx1, ry1, 0, 0, 0, 0, NULL);
		check(st == NEG(EINVAL), "%s: %d, want EINVAL", badnums[i].name, st);
	}
	// What is over is put in range
	check(one("range", "float fade_ok() { return 0.0; }\nvec4 shade(vec2 p) { return vec4(level, bands[2], prm0.x * 0.001, 1.0); }\n", SLOT0) == 0, "range program");
	nums_reset();
	nums[F_LEVEL] = 7, nums[F_BANDS + 2] = -3, nums[F_PRM] = 1e9f;
	check(show(SLOT0, rx0, ry0, rx1, ry1, 0, 0, 0, 0, &rep) == 0, "numbers over their range are taken");
	b = snap();
	px(b, 50, 40, c);
	check(near3(c, 255, 0, 255, 1), "level 7, band -3, prm 1e9 are 1, 0 and 1000 (255,0,255): %d,%d,%d", c[0], c[1], c[2]);
	free(b);
	// A numbers' buffer that is too small is refused
	{
		int small = memfd("small", "x", 1);
		uint32_t a[7] = { 0, SLOT0, rx0 | ry0 << 16, rx1 | ry1 << 16 };
		check(status(OP_FX_ADDON, a, &small, 1, NULL) == NEG(EINVAL), "a numbers' buffer of 1 byte");
		close(small);
	}

	// ---- every and for are clamped
	nums_reset();
	check(show(SLOT0, rx0, ry0, rx1, ry1, 0, 1, 10000, 0, &rep) == 0 && rep.a[0] == 33 && rep.a[1] == 300,
	      "every 1 and for 10000 are 33 and 300: %u, %u", rep.a[0], rep.a[1]);
	check(show(SLOT0, rx0, ry0, rx1, ry1, 0, 100, 50, 0, &rep) == 0 && rep.a[0] == 100 && rep.a[1] == 50,
	      "every 100 for 50 are left: %u, %u", rep.a[0], rep.a[1]);
	check(show(SLOT0, rx0, ry0, rx1, ry1, 0, 0, 9999, 0, &rep) == 0 && rep.a[0] == 0 && rep.a[1] == 0,
	      "no every is once: %u, %u", rep.a[0], rep.a[1]);

	// ---- a look that moves is drawn again by the helper, and stops by itself
	check(one("moving", "vec4 shade(vec2 p) { return vec4(time * 2.0, 0.0, 0.0, 1.0); }\n", SLOT0) == 0, "moving program refused");
	nums_reset();
	check(show(SLOT0, rx0, ry0, rx1, ry1, 0, 40, 200, 0, &rep) == 0, "a moving look");
	b = snap();
	px(b, 50, 40, c);
	int first = c[0];
	free(b);
	usleep(450 * 1000);
	b = snap();
	px(b, 50, 40, c);
	int second = c[0];
	free(b);
	usleep(350 * 1000);
	b = snap();
	px(b, 50, 40, c);
	int third = c[0];
	free(b);
	check(first <= 10, "the look begins at time 0: %d", first);
	check(second >= 40 && second <= 140, "the helper drew it again by itself, to time about 0.2 (red %d)", second);
	check(second == third, "and stopped after 200 ms (red %d then %d)", second, third);

	// ---- the lift and the color matrix reach it
	check(one("grey", "vec4 shade(vec2 p) { return vec4(0.2, 0.2, 0.2, 1.0); }\n", SLOT0) == 0, "grey program refused");
	uint32_t la[7] = { (uint32_t)(1.5 * 65536), 0 };
	check(status(OP_LIFT, la, NULL, 0, NULL) == 0, "lift 1.5");
	check(show(SLOT0, rx0, ry0, rx1, ry1, 0, 0, 0, 0, &rep) == 0, "a look under the lift: %d", rep.status);
	b = snap();
	px(b, 50, 40, c);
	check(near3(c, 77, 77, 77, 3), "0.2 grey lifted by 1.5 is 77: %d,%d,%d", c[0], c[1], c[2]);
	px(b, 5, 5, c);
	check(c[0] >= 14 && c[0] <= 16, "and the page round it is lifted too: %d,%d,%d", c[0], c[1], c[2]);
	free(b);
	la[0] = 0;
	check(status(OP_LIFT, la, NULL, 0, NULL) == 0, "lift off");
	{
		// R and B swapped: struct color's matrix, 16.16, row-major, then three curves not given.
		int32_t m[9] = { 0, 0, 65536, 0, 65536, 0, 65536, 0, 0 };
		uint8_t colbuf[9 * 4 + 3 * 256 * 2] = { 0 };
		memcpy(colbuf, m, sizeof(m));
		int fd = memfd("color", colbuf, sizeof(colbuf));
		uint32_t ca[7] = { 1 };
		check(status(OP_COLOR, ca, &fd, 1, NULL) == 0, "a color matrix");
		close(fd);
		check(one("red again", "vec4 shade(vec2 p) { return vec4(1.0, 0.0, 0.0, 1.0); }\n", SLOT0) == 0, "red program refused");
		check(show(SLOT0, rx0, ry0, rx1, ry1, 0, 0, 0, 0, &rep) == 0, "a look under the matrix: %d", rep.status);
		b = snap();
		px(b, 50, 40, c);
		check(near3(c, 0, 0, 255, 2), "red under a matrix that swaps red and blue is blue: %d,%d,%d", c[0], c[1], c[2]);
		px(b, 5, 5, c);
		check(near3(c, 30, 20, 10, 1), "and the page is turned too: %d,%d,%d", c[0], c[1], c[2]);
		free(b);
		uint32_t cb[7] = { 0 };
		status(OP_COLOR, cb, NULL, 0, NULL);
	}

	// ---- the helper is still there, and a plain frame is as before
	check(plain() == 0, "a plain present after all that");
	b = snap();
	int diff = memcmp(b, page, (size_t)PW * PH * 4);
	check(diff == 0, "and it is the page again, whole");
	free(b);
	free(page);

	close(sock);
	int ws;
	waitpid(pid, &ws, 0);
	check(WIFEXITED(ws) && WEXITSTATUS(ws) == 0, "the helper exits cleanly when its socket closes (%d)", ws);
	unlink(fbpath);
	munmap(canvas, (size_t)cw * ch * 4);
}

// reaction: a request on a helper that has no display open, and a "kept" canvas on a new helper
static void fresh(const char *helper)
{
	fprintf(stderr, "== a new helper\n");
	if (start(helper, 128, 96, 0)) {
		check(0, "the helper did not start");
		return;
	}
	struct rep rep;
	status(OP_HELLO, NULL, NULL, 0, &rep);
	uint32_t a[7] = { 0, SLOT0, 0 | 0 << 16, 10 | 10 << 16 };
	check(load(SLOT0, 3, "vec4 shade(vec2 p) { return vec4(1.0, 0.0, 0.0, 1.0); }\n", &rep) == 0, "a program before the display is open: %d", rep.status);
	int nf = memfd("nums", NULL, 0);
	ftruncate(nf, NFLOATS * sizeof(float));
	float *n = mmap(NULL, NFLOATS * sizeof(float), PROT_READ | PROT_WRITE, MAP_SHARED, nf, 0);
	n[F_FADE] = 1;
	check(status(OP_FX_ADDON, a, &nf, 1, NULL) == NEG(ENODEV), "a look before the display is open is ENODEV");
	int cfd = memfd_create("canvas", 0);
	ftruncate(cfd, 128 * 96 * 4);
	uint8_t *canvas = mmap(NULL, 128 * 96 * 4, PROT_READ | PROT_WRITE, MAP_SHARED, cfd, 0);
	for (size_t i = 0; i < 128 * 96; i++)
		canvas[i * 4] = 200, canvas[i * 4 + 1] = 100, canvas[i * 4 + 2] = 50, canvas[i * 4 + 3] = 255;
	uint32_t oa[7] = { 128, 96, 0 };
	status(OP_DISPLAY_OPEN, oa, &cfd, 1, &rep);
	// A canvas said to be kept to a helper that never copied one: copied all the same.
	uint32_t ka[7] = { 1, SLOT0, 20 | 20 << 16, 40 | 40 << 16 };
	check(status(OP_FX_ADDON, ka, &nf, 1, NULL) == 0, "a kept canvas on a helper with none");
	uint8_t *b = snap();
	int c[3];
	px(b, 5, 5, c);
	check(near3(c, 200, 100, 50, 1), "the canvas is copied all the same: %d,%d,%d", c[0], c[1], c[2]);
	px(b, 30, 30, c);
	check(near3(c, 255, 0, 0, 1), "and the look is in it: %d,%d,%d", c[0], c[1], c[2]);
	free(b);
	// A kept canvas is not copied again: changed in memory, not shown
	canvas[0] = 1, canvas[1] = 2, canvas[2] = 3;
	check(status(OP_FX_ADDON, ka, NULL, 0, NULL) == 0, "kept again");
	b = snap();
	px(b, 0, 0, c);
	check(near3(c, 200, 100, 50, 1), "a kept canvas is not copied again: %d,%d,%d", c[0], c[1], c[2]);
	free(b);
	ka[0] = 0;
	check(status(OP_FX_ADDON, ka, NULL, 0, NULL) == 0, "not kept");
	b = snap();
	px(b, 0, 0, c);
	check(near3(c, 1, 2, 3, 1), "and then it is copied: %d,%d,%d", c[0], c[1], c[2]);
	free(b);
	close(sock);
	waitpid(pid, NULL, 0);
	unlink(fbpath);
}

// ---- the meter of an add-on's draws (a test build's TECHO5_GPU_SLOW makes each draw take longer) ----

#define F_SLOW 1 // ADDON_F_SLOW
#define F_HARD 2 // ADDON_F_HARD
#define FLAGS(rep) ((rep).a[2] & 0xff)
#define LASTUS(rep) ((rep).a[2] >> 8)

static const char *RED = "vec4 shade(vec2 p) { return vec4(1.0, 0.0, 0.0, 1.0); }\n";

// boot starts a helper with a small canvas open and the numbers' buffer made, as the sessions above do.
static uint8_t *boot_canvas;
static void boot(const char *helper, const char *slow, int fail)
{
	slow_env = slow, probe_fail = fail;
	numsgiven = 0;
	if (start(helper, 128, 96, 0)) {
		check(0, "the helper did not start");
		exit(1);
	}
	slow_env = NULL, probe_fail = 0;
	struct rep rep;
	status(OP_HELLO, NULL, NULL, 0, &rep);
	int cfd = memfd_create("canvas", 0);
	if (cfd < 0 || ftruncate(cfd, 128 * 96 * 4))
		exit(2);
	boot_canvas = mmap(NULL, 128 * 96 * 4, PROT_READ | PROT_WRITE, MAP_SHARED, cfd, 0);
	for (size_t i = 0; i < 128 * 96; i++)
		boot_canvas[i * 4] = 10, boot_canvas[i * 4 + 1] = 20, boot_canvas[i * 4 + 2] = 30, boot_canvas[i * 4 + 3] = 255;
	uint32_t oa[7] = { 128, 96, 0 };
	check(status(OP_DISPLAY_OPEN, oa, &cfd, 1, &rep) == 0, "display open: %d", rep.status);
	numsfd = memfd_create("nums", 0);
	if (numsfd < 0 || ftruncate(numsfd, NFLOATS * sizeof(float)))
		exit(2);
	nums = mmap(NULL, NFLOATS * sizeof(float), PROT_READ | PROT_WRITE, MAP_SHARED, numsfd, 0);
	nums_reset();
	check(plain() == 0, "plain present");
}

// finish ends the helper by closing its socket, and says how it ended: its exit status.
static int finish(void)
{
	close(sock);
	int ws;
	waitpid(pid, &ws, 0);
	munmap(boot_canvas, 128 * 96 * 4);
	unlink(fbpath);
	return WIFEXITED(ws) ? WEXITSTATUS(ws) : 1000 + WTERMSIG(ws);
}

// draw is one draw, once, of slot's program in a rectangle of 16 x 16, at time t.
static int draw(uint32_t slot, float t, struct rep *rep)
{
	nums_reset();
	nums[F_TIME] = t;
	return show(slot, 10, 10, 26, 26, 0, 0, 0, 0, rep);
}

static void guard(const char *slowb)
{
	struct rep rep;
	fprintf(stderr, "== the meter: a program that is fast is never let go\n");
	boot(slowb, NULL, 0);
	check(load(SLOT0, 3, RED, &rep) == 0, "load");
	int flagged = 0, timed = 0;
	uint32_t worst = 0;
	for (int i = 0; i < 60; i++) {
		int st = draw(SLOT0, 0, &rep);
		flagged += st != 0 || FLAGS(rep) != 0;
		timed += LASTUS(rep) > 0;
		worst = LASTUS(rep) > worst ? LASTUS(rep) : worst;
	}
	check(!flagged, "60 draws of a fast program: %d of them flagged or refused", flagged);
	check(timed > 50, "and the reply says how long the draw took: %d of 60 did (worst %u us)", timed, worst);
	check(finish() == 0, "the helper exits cleanly");

	fprintf(stderr, "== the soft threshold: 5 slow draws among the last 30, the first draw of a program not counted\n");
	boot(slowb, "12000", 0);
	check(load(SLOT0, 3, RED, &rep) == 0, "load");
	for (int i = 1; i <= 6; i++) {
		int st = draw(SLOT0, 0, &rep);
		uint32_t want = i == 6 ? F_SLOW : 0;
		check(st == 0 && FLAGS(rep) == want, "draw %d of a program that takes 12 ms: status %d, flags %u, want %u", i, st, FLAGS(rep), want);
		check(i == 1 || LASTUS(rep) >= 12000, "and says how long: %u us", LASTUS(rep));
	}
	int st = draw(SLOT0, 0, &rep);
	check(st == NEG(ECANCELED) && FLAGS(rep) == F_SLOW && LASTUS(rep) >= 12000, "after it is let go it is refused, ECANCELED, with the flag: %d, flags %u, last %u", st,
	      FLAGS(rep), LASTUS(rep));
	check(plain() == 0, "a plain present still works");
	check(load(SLOT0, 3, RED, &rep) == 0, "loaded again");
	st = draw(SLOT0, 0, &rep);
	check(st == 0 && FLAGS(rep) == 0, "a program loaded again begins with nothing counted against it: %d, flags %u", st, FLAGS(rep));
	check(finish() == 0, "the helper exits cleanly");

	fprintf(stderr, "== 5 slow draws among 30, not 5 in all: slow ones at 2, 10, 18, 26, 34 do not trip it, a 35th does\n");
	boot(slowb, "12000@5", 0);
	check(load(SLOT0, 3, RED, &rep) == 0, "load");
	int tripped_early = 0;
	for (int i = 1; i <= 35; i++) {
		int slow = i == 2 || i == 10 || i == 18 || i == 26 || i == 34 || i == 35;
		st = draw(SLOT0, slow ? 10 : 0, &rep);
		if (i < 35 && (st || FLAGS(rep)))
			tripped_early++;
		if (i == 35)
			check(st == 0 && FLAGS(rep) == F_SLOW, "the 5th slow among the last 30 trips it: status %d, flags %u", st, FLAGS(rep));
	}
	check(!tripped_early, "no draw before it was flagged: %d were", tripped_early);
	check(finish() == 0, "the helper exits cleanly");

	fprintf(stderr, "== the same, four slow draws and then 40 fast and four slow again never trip it\n");
	boot(slowb, "12000@5", 0);
	check(load(SLOT0, 3, RED, &rep) == 0, "load");
	int any = 0;
	for (int i = 1; i <= 100; i++) {
		int slow = (i >= 2 && i <= 5) || (i >= 46 && i <= 49);
		st = draw(SLOT0, slow ? 10 : 0, &rep);
		any += st || FLAGS(rep);
	}
	check(!any, "100 draws, 8 of them slow, in two groups of 4: %d flagged", any);
	check(finish() == 0, "the helper exits cleanly");

	fprintf(stderr, "== the hard threshold: one draw over 100 ms, and the GPU is asked if it is alive\n");
	boot(slowb, "120000", 0);
	check(load(SLOT0, 3, RED, &rep) == 0, "load");
	st = draw(SLOT0, 0, &rep);
	check(st == 0 && FLAGS(rep) == 0, "the first draw takes 120 ms and counts for nothing: status %d, flags %u", st, FLAGS(rep));
	st = draw(SLOT0, 0, &rep);
	check(st == 0 && FLAGS(rep) == F_HARD && LASTUS(rep) >= 120000, "the second is over the hard threshold, and only that: status %d, flags %u, last %u", st, FLAGS(rep), LASTUS(rep));
	st = draw(SLOT0, 0, &rep);
	check(st == NEG(ECANCELED) && FLAGS(rep) == F_HARD, "it is let go: %d, flags %u", st, FLAGS(rep));
	check(plain() == 0, "and the helper, which saw the GPU answer, goes on");
	check(finish() == 0, "the helper exits cleanly");

	fprintf(stderr, "== a draw of 90 ms is over the soft threshold and under the hard one\n");
	boot(slowb, "90000", 0);
	check(load(SLOT0, 3, RED, &rep) == 0, "load");
	uint32_t last = 0;
	for (int i = 1; i <= 6; i++) {
		st = draw(SLOT0, 0, &rep);
		last = FLAGS(rep);
		if (i < 6)
			check(st == 0 && last == 0, "draw %d of 90 ms: flags %u", i, last);
	}
	check(last == F_SLOW, "the 6th trips the soft threshold and not the hard one: flags %u", last);
	check(finish() == 0, "the helper exits cleanly");

	fprintf(stderr, "== a GPU that does not answer the probe ends the helper (70)\n");
	boot(slowb, "120000", 1);
	check(load(SLOT0, 3, RED, &rep) == 0, "load");
	draw(SLOT0, 0, &rep);
	uint32_t a[7] = { 0, SLOT0, 10 | 10 << 16, 26 | 26 << 16 };
	nums_reset();
	nums[F_TIME] = 0;
	int got = call(OP_FX_ADDON, a, NULL, 0, &rep);
	check(got != 0, "a draw over the hard threshold gets no answer from a helper whose GPU does not answer");
	int code = finish();
	check(code == 70, "the helper ended with status %d, want 70", code);

	fprintf(stderr, "== a look that moves is drawn again by the helper, and let go there too\n");
	boot(slowb, "12000", 0);
	check(load(SLOT0, 3, "vec4 shade(vec2 p) { return vec4(time * 0.1, 0.0, 0.0, 1.0); }\n", &rep) == 0, "load");
	nums_reset();
	st = show(SLOT0, 10, 10, 26, 26, 0, 40, 300, 0, &rep);
	check(st == 0 && FLAGS(rep) == 0, "the request that starts it: %d, flags %u", st, FLAGS(rep));
	usleep(900 * 1000);
	nums_reset();
	st = show(SLOT0, 10, 10, 26, 26, 0, 40, 300, 0, &rep);
	check(st == NEG(ECANCELED) && FLAGS(rep) == F_SLOW, "it was let go by its own redraws: %d, flags %u", st, FLAGS(rep));
	check(finish() == 0, "the helper exits cleanly");

	fprintf(stderr, "== each program is its own: one's slow draws are not counted against another\n");
	boot(slowb, "12000@5", 0);
	check(load(SLOT0, 3, RED, &rep) == 0, "load A");
	check(load(SLOT0 + 1, 3, "vec4 shade(vec2 p) { return vec4(0.0, 1.0, 0.0, 1.0); }\n", &rep) == 0, "load B");
	check(draw(SLOT0, 0, &rep) == 0 && FLAGS(rep) == 0, "A's first draw");
	check(draw(SLOT0 + 1, 0, &rep) == 0 && FLAGS(rep) == 0, "B's first draw");
	int cross = 0;
	for (int i = 0; i < 3; i++) {
		st = draw(SLOT0, 10, &rep);
		cross += st || FLAGS(rep);
		st = draw(SLOT0 + 1, 10, &rep);
		cross += st || FLAGS(rep);
	}
	check(!cross, "3 slow draws each of two programs, 6 in the helper: %d flagged", cross);
	st = draw(SLOT0, 10, &rep);
	check(st == 0 && FLAGS(rep) == 0, "A's 4th slow draw: %d, flags %u", st, FLAGS(rep));
	st = draw(SLOT0, 10, &rep);
	check(st == 0 && FLAGS(rep) == F_SLOW, "A's 5th trips A: %d, flags %u", st, FLAGS(rep));
	st = draw(SLOT0 + 1, 0, &rep);
	check(st == 0 && FLAGS(rep) == 0, "and B, which is the other program, draws on, with nothing against it: %d, flags %u", st, FLAGS(rep));
	st = draw(SLOT0, 0, &rep);
	check(st == NEG(ECANCELED) && FLAGS(rep) == F_SLOW, "A is refused: %d, flags %u", st, FLAGS(rep));
	check(finish() == 0, "the helper exits cleanly");
}

// ---- what a helper does with no add-on at all, written down, for a helper before this change and one after it to be compared
//
// Every request that is not an add-on's, once, with the reply (status, a[0..2], the text) and the page it leaves
// each as a line of numbers: the files of two builds are the same if the helper's drawing and its protocol are.

static uint64_t fnv(const void *p, size_t n, uint64_t h)
{
	const uint8_t *b = p;
	for (size_t i = 0; i < n; i++)
		h = (h ^ b[i]) * 1099511628211ull;
	return h;
}

static void note(FILE *out, const char *what, int st, const struct rep *rep)
{
	uint8_t *b = snap();
	fprintf(out, "%-14s status %d a %u %u %u text %016llx page %016llx\n", what, st, rep->a[0], rep->a[1], rep->a[2],
		(unsigned long long)fnv(rep->text, sizeof(rep->text), 14695981039346656037ull),
		(unsigned long long)fnv(b, (size_t)PW * PH * 4, 14695981039346656037ull));
	free(b);
}

static void transcript(const char *helper, const char *path)
{
	FILE *out = fopen(path, "w");
	if (!out)
		exit(2);
	if (start(helper, 320, 200, 1)) {
		check(0, "the helper did not start");
		exit(1);
	}
	struct rep rep;
	int st = status(OP_HELLO, NULL, NULL, 0, &rep);
	fprintf(out, "hello          status %d text %s\n", st, rep.text);
	int cfd = memfd_create("canvas", 0);
	if (cfd < 0 || ftruncate(cfd, 320 * 200 * 4))
		exit(2);
	uint8_t *canvas = mmap(NULL, 320 * 200 * 4, PROT_READ | PROT_WRITE, MAP_SHARED, cfd, 0);
	for (size_t i = 0; i < 320 * 200; i++) {
		unsigned x = i % 320, y = i / 320;
		canvas[i * 4] = x, canvas[i * 4 + 1] = y, canvas[i * 4 + 2] = (x * y) >> 4, canvas[i * 4 + 3] = 255;
	}
	uint32_t oa[7] = { 320, 200, 1 };
	st = status(OP_DISPLAY_OPEN, oa, &cfd, 1, &rep);
	note(out, "open", st, &rep);
	st = plain();
	memset(&rep, 0, sizeof(rep));
	note(out, "present", st, &rep);
	uint32_t ma[7] = { 1 };
	st = status(OP_PRESENT, ma, NULL, 0, &rep);
	note(out, "present+measure", st, &rep);
	uint32_t la[7] = { (uint32_t)(1.5 * 65536), 1 };
	st = status(OP_LIFT, la, NULL, 0, &rep);
	note(out, "lift 1.5", st, &rep);
	la[0] = 0, la[1] = 0;
	st = status(OP_LIFT, la, NULL, 0, &rep);
	note(out, "lift off", st, &rep);
	{
		int32_t m[9] = { 0, 0, 65536, 0, 65536, 0, 65536, 0, 0 };
		uint8_t colbuf[9 * 4 + 3 * 256 * 2] = { 0 };
		memcpy(colbuf, m, sizeof(m));
		int fd = memfd("color", colbuf, sizeof(colbuf));
		uint32_t ca[7] = { 1 };
		st = status(OP_COLOR, ca, &fd, 1, &rep);
		close(fd);
		note(out, "color", st, &rep);
		st = plain();
		memset(&rep, 0, sizeof(rep));
		note(out, "present, color", st, &rep);
		uint32_t cb[7] = { 0 };
		st = status(OP_COLOR, cb, NULL, 0, &rep);
		note(out, "color off", st, &rep);
	}
	// effects: a program, a texture one reads, a frame drawn through each, a program the compiler refuses
	st = load(0, 0, "vec3 fx(vec2 c) { return page(c).bgr; }\n", &rep);
	note(out, "fx program", st, &rep);
	uint32_t fa[7] = { 0, 0, 0, 0, 0, 0 };
	st = status(OP_FX_PRESENT, fa, NULL, 0, &rep);
	note(out, "fx present", st, &rep);
	uint8_t pix[4 * 4 * 4];
	for (size_t i = 0; i < sizeof(pix); i++)
		pix[i] = (uint8_t)(i * 37);
	int tfd = memfd("tex", pix, sizeof(pix));
	uint32_t ta[7] = { 1, 4, 4, 1, 0, 0 };
	st = status(OP_FX_TEXTURE, ta, &tfd, 1, &rep);
	close(tfd);
	note(out, "fx texture", st, &rep);
	st = load(1, 0, "vec3 fx(vec2 c) { return texture2D(t1, c / csize).rgb; }\n", &rep);
	note(out, "fx program t1", st, &rep);
	uint32_t fb[7] = { 0, 1, 0, 1 << 1, 0, 0 };
	st = status(OP_FX_PRESENT, fb, NULL, 0, &rep);
	note(out, "fx present t1", st, &rep);
	st = load(2, 0, "vec3 fx(vec2 c) { return vec3(1.0) * undeclared; }\n", &rep);
	fprintf(out, "fx refused     status %d text %s\n", st, rep.text);
	st = status(99, NULL, NULL, 0, &rep);
	note(out, "unknown op", st, &rep);
	uint32_t bad[7] = { 0, 0, 0 };
	st = status(OP_DISPLAY_OPEN, bad, NULL, 0, &rep);
	note(out, "open, no size", st, &rep);
	st = plain();
	memset(&rep, 0, sizeof(rep));
	note(out, "present again", st, &rep);
	close(sock);
	waitpid(pid, NULL, 0);
	unlink(fbpath);
	fclose(out);
}

int main(int argc, char **argv)
{
	const char *guardb = NULL, *trans = NULL, *pos[2];
	int npos = 0;
	for (int i = 1; i < argc; i++) {
		if (!strcmp(argv[i], "--guard") && i + 1 < argc)
			guardb = argv[++i];
		else if (!strcmp(argv[i], "--transcript") && i + 1 < argc)
			trans = argv[++i];
		else if (npos < 2)
			pos[npos++] = argv[i];
		else
			npos = 3;
	}
	if (npos < 1 || npos > 2) {
		fprintf(stderr, "usage: %s <techo5-gpu> [corpus directory, default shader-corpus] [--guard <techo5-gpu built with -DTECHO5_GPU_TEST>]\n"
				"       %s <techo5-gpu> --transcript <file>   (what it does with no add-on, written down)\n", argv[0], argv[0]);
		return 2;
	}
	helper_path = pos[0];
	if (trans) {
		transcript(pos[0], trans);
		return failures ? 1 : 0;
	}
	if (npos == 2)
		corpus_dir = pos[1];
	// 1280x800 turned onto a portrait panel is the Show 8's; 640x360 as it is, a landscape one.
	session(pos[0], 1280, 800, 1);
	session(pos[0], 640, 360, 0);
	fresh(pos[0]);
	if (guardb)
		guard(guardb);
	fprintf(stderr, "%d checks, %d failed\n", checks, failures);
	return failures ? 1 : 0;
}
