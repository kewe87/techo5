// test_check.c - runs techo5-gpu itself, the binary, as `techo5-gpu --check-shader`, the way echod's gpu/check.go
// does (a request on its standard input, one line on its standard output, an exit status), on whatever GLES 2
// there is (the software one, llvmpipe, with no GPU), and holds it to what its comment in techo5-gpu.c says:
//
//	cc -O2 -Wall -Wextra -o test_check test_check.c       (no libraries)
//	./test_check <techo5-gpu> <techo5-gpu built with -DTECHO5_GPU_TEST> [shader-corpus directory]
//
// The first is the helper as it is shipped, the second the same source with the switches only a test build has
// (TECHO5_GPU_SLOW, which has each timed draw take longer). It exits 0 when every check holds. What it holds to:
//
//   - every source of the corpus gets the decision the loader gives it (the same function, addon_source_ok):
//     ok-*.glsl are checked ok and bad-*.glsl refused with the loader's own reason, exit 10;
//   - a source the compiler will not take is refused, exit 11, and one that is not a request, exit 2;
//   - it opens no card, so it can take no DRM master, and shows nothing;
//   - the number of draws, and the time a draw takes, are what they say: a program made slow by the test build
//     is slow by the median limit when every draw is, by the max limit when only some are, by the total limit
//     when it is the sum; each limit has a negative control a hair under it that passes;
//   - the shipped build has no switch to make a draw slow (the string is not in it);
//   - as root, with TECHO5_TEST_NODE a render node that root alone may open: the check run as a user with no group is
//     given that node open (echod's way), and draws on it (node=given); with no descriptor that user has no node
//     (node=none); and a descriptor that is not a render node is not taken.
#define _GNU_SOURCE
#include <errno.h>
#include <fcntl.h>
#include <stdarg.h>
#include <stdio.h>
#include <string.h>
#include <sys/stat.h>
#include <unistd.h>

#include "check_client.h"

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

static const char *prod, *test_build, *corpus_dir = "shader-corpus";

// Limits as echod's gpu/check.go gives them, the picture a small one: the machine here is no Show 8.
#define MEDIAN_US 8000
#define MAX_US 16000
#define TOTAL_MS 60000
#define SIDE 32

static const char *RING = "const int N = 8;\nvec4 shade(vec2 p) {\n  vec2 q = (p - 0.5 * size) / (0.5 * size.x);\n  float a = atan(q.y, q.x) + time * prm0.x;\n"
			  "  float r = length(q);\n  float w = 0.04 + 0.06 * level;\n  float ring = smoothstep(w, 0.0, abs(r - 0.7));\n"
			  "  vec4 t = texture2D(t0, vec2(a / 6.2832 + 0.5, 0.5));\n  return vec4(t.rgb * ring, ring) * prm0.y;\n}\n";

static void run(const char *helper, const char *slow, const char *src, unsigned med, unsigned max, unsigned total, struct check_result *r)
{
	if (check_run(helper, slow, SIDE, SIDE, med, max, total, src, strlen(src), r)) {
		fprintf(stderr, "cannot run %s\n", helper);
		exit(2);
	}
}

static void show(const char *what, const struct check_result *r)
{
	fprintf(stderr, "  %s: %s exit %d typical %ld max %ld idle %ld draws %ld limit \"%s\" \"%s\"\n", what, r->verdict, r->code, r->typical,
		r->max, r->idle, r->draws, r->limit, r->detail);
}

static int mentions(const char *path, const char *needle)
{
	FILE *f = fopen(path, "rb");
	if (!f)
		return -1;
	size_t cap = 1 << 20, n = 0, k;
	char *b = malloc(cap);
	while ((k = fread(b + n, 1, cap - n, f)) > 0) {
		n += k;
		if (n == cap)
			b = realloc(b, cap *= 2);
	}
	fclose(f);
	int found = 0;
	size_t nl = strlen(needle);
	for (size_t i = 0; i + nl <= n && !found; i++)
		found = !memcmp(b + i, needle, nl);
	free(b);
	return found;
}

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
		// Limits that no program of the corpus is slow by: here the decision is the source's, not the machine's.
		struct check_result r;
		check_run(prod, NULL, 16, 16, 900000, 900000, 60000, src, got, &r);
		free(src);
		if (ok) {
			oks++;
			check(r.code == 0 && !strcmp(r.verdict, "ok") && r.draws == 285, "%s is not taken: %s exit %d draws %ld \"%s\"", n, r.verdict,
			      r.code, r.draws, r.detail);
		} else {
			bads++;
			check(r.code == 10 && !strcmp(r.verdict, "refused") && !strncmp(r.detail, "line ", 5) && r.typical < 0,
			      "%s: %s exit %d \"%s\", want refused, exit 10, with the loader's own reason", n, r.verdict, r.code, r.detail);
		}
	}
	closedir(d);
	check(oks >= 10 && bads >= 30, "the corpus has %d ok and %d bad sources, which is less than it did", oks, bads);
	fprintf(stderr, "  corpus: %d checked ok, %d refused\n", oks, bads);
}

// The render node as echod gives it: the daemon is root and opens it, the check runs as a user that owns nothing and
// cannot (the Echo's node is root:root 0660). Needs root and TECHO5_TEST_NODE, a render node of that kind; else it
// says it was not run. The check with no descriptor is the control: that user has no node of its own, and the line
// says so (node=none), while the same check given the descriptor says node=given and draws on it.
static void node_given(struct check_result *r)
{
	fprintf(stderr, "== a render node given as a descriptor, to a user that may not open it\n");
	const char *node = getenv("TECHO5_TEST_NODE");
	if (!node || geteuid()) {
		fprintf(stderr, "  not run: it needs root and TECHO5_TEST_NODE, a render node that root alone may open\n");
		return;
	}
	struct stat st;
	check(!stat(node, &st) && S_ISCHR(st.st_mode) && !(st.st_mode & 0007) && (!st.st_gid || !(st.st_mode & 0060)), "%s is a render node root alone may open", node);
	int fd = open(node, O_RDWR | O_CLOEXEC);
	check(fd >= 0, "root opens %s: %s", node, strerror(errno));
	check(access(node, R_OK | W_OK) == 0, "root can");
	check_drop_uid = 65534;
	check_node_fd = -1;
	run(prod, NULL, RING, MEDIAN_US, MAX_US, TOTAL_MS, r);
	show("user 65534, no descriptor", r);
	check(r->code == 0 && !strcmp(r->node, "none"), "without the descriptor it has no node: %s exit %d node=%s", r->verdict, r->code, r->node);
	check_node_fd = fd;
	run(prod, NULL, RING, MEDIAN_US, MAX_US, TOTAL_MS, r);
	show("user 65534, the descriptor", r);
	check(r->code == 0 && !strcmp(r->verdict, "ok") && !strcmp(r->node, "given") && r->draws == 15 + 6 * 3 * 5 * 3 && r->renderer[0],
	      "given the descriptor it draws on that node: %s exit %d node=%s draws %ld renderer \"%s\"", r->verdict, r->code, r->node, r->draws, r->renderer);
	// What is not a render node is not taken, whatever the number: a character device that is no GPU, and a pipe.
	int nul = open("/dev/null", O_RDWR | O_CLOEXEC), p[2];
	check(nul >= 0 && !pipe2(p, O_CLOEXEC), "a device and a pipe to give");
	check_node_fd = nul;
	run(prod, NULL, RING, MEDIAN_US, MAX_US, TOTAL_MS, r);
	check(r->code == 13 && !strcmp(r->verdict, "failed"), "/dev/null is not a render node: %s exit %d", r->verdict, r->code);
	check_node_fd = p[0];
	run(prod, NULL, RING, MEDIAN_US, MAX_US, TOTAL_MS, r);
	check(r->code == 13 && !strcmp(r->verdict, "failed"), "a pipe is not a render node: %s exit %d", r->verdict, r->code);
	// Nothing else the process was started with is kept: a file the daemon had open without close-on-exec is
	// closed by the helper at the start (looked at while it runs, after 40 ms, as many times as it takes).
	check_node_fd = fd;
	char leak[64];
	snprintf(leak, sizeof(leak), "/tmp/techo5-check-leak.%d", getpid());
	close(open(leak, O_WRONLY | O_CREAT | O_CLOEXEC, 0644));
	check_leak_path = leak;
	run(prod, NULL, RING, MEDIAN_US, MAX_US, TOTAL_MS, r);
	unlink(leak);
	check(r->code == 0 && !strcmp(r->node, "given") && r->leak_looks >= 3 && !r->leak_seen,
	      "a stray descriptor is closed: exit %d node=%s, looked at %d times, seen %d", r->code, r->node, r->leak_looks, r->leak_seen);
	check_leak_path = NULL;
	check_node_fd = -1;
	check_drop_uid = 0;
	close(fd), close(nul), close(p[0]), close(p[1]);
}

// The control of the check that a stray descriptor is closed: a helper that does not close it (the one before this
// was added, TECHO5_TEST_OLD_HELPER) is seen with it open the same way, so the check above can find what it is for.
static void leak_control(struct check_result *r)
{
	const char *old = getenv("TECHO5_TEST_OLD_HELPER");
	if (!old)
		return;
	fprintf(stderr, "== the control: a helper that keeps what it was started with\n");
	char leak[64];
	snprintf(leak, sizeof(leak), "/tmp/techo5-check-leak.%d", getpid());
	close(open(leak, O_WRONLY | O_CREAT | O_CLOEXEC, 0644));
	check_leak_path = leak;
	run(old, NULL, RING, MEDIAN_US, MAX_US, TOTAL_MS, r);
	unlink(leak);
	check_leak_path = NULL;
	check(r->code == 0 && r->leak_looks >= 3 && r->leak_seen, "the old helper is seen with the stray descriptor: exit %d, looked at %d times, seen %d",
	      r->code, r->leak_looks, r->leak_seen);
}

int main(int argc, char **argv)
{
	if (argc < 3 || argc > 4) {
		fprintf(stderr, "usage: %s <techo5-gpu> <techo5-gpu, test build> [corpus directory]\n", argv[0]);
		return 2;
	}
	prod = argv[1], test_build = argv[2];
	if (argc == 4)
		corpus_dir = argv[3];
	struct check_result r;

	fprintf(stderr, "== the corpus\n");
	corpus();

	fprintf(stderr, "== a program that is fine\n");
	run(prod, NULL, RING, MEDIAN_US, MAX_US, TOTAL_MS, &r);
	show("ring", &r);
	check(r.code == 0 && !strcmp(r.verdict, "ok"), "the ring of the documentation is ok: %s exit %d \"%s\"", r.verdict, r.code, r.detail);
	check(r.draws == 15 + 6 * 3 * 5 * 3, "the draws are the grid's: %ld", r.draws);
	check(r.typical >= 0 && r.max >= r.typical && r.idle >= 0, "typical %ld, max %ld and idle %ld are said", r.typical, r.max, r.idle);
	check(r.renderer[0] != 0, "the renderer is named: \"%s\"", r.renderer);
	check(!r.card_seen && r.fds_seen > 0, "it opened no card, which would be the panel's, in %d looks at its descriptors", r.fds_seen);
	check(!strchr(r.line, '\r') && strchr(r.line, '\t') && r.line[0] != '\t', "one line of tab-separated fields");

	fprintf(stderr, "== sources that are not taken, and requests that are not requests\n");
	run(prod, NULL, "vec4 shade(vec2 p) { return vec3(1.0); }\n", MEDIAN_US, MAX_US, TOTAL_MS, &r);
	show("a type error", &r);
	check(r.code == 11 && !strcmp(r.verdict, "refused") && r.detail[0] && strlen(r.detail) <= 111 && r.typical < 0,
	      "a program the compiler will not take is refused, exit 11, with its complaint (%d \"%s\")", r.code, r.detail);
	run(prod, NULL, "vec4 shade(vec2 p) { return vec4(1.0); }\nvoid more() { undefined_name = 1.0; }\n", MEDIAN_US, MAX_US, TOTAL_MS, &r);
	check(r.code == 11, "an undeclared name is the compiler's, exit 11: %d \"%s\"", r.code, r.detail);
	run(prod, NULL, "uniform float mine;\nvec4 shade(vec2 p) { return vec4(mine); }\n", MEDIAN_US, MAX_US, TOTAL_MS, &r);
	check(r.code == 10 && !strncmp(r.detail, "line 1", 6), "an uniform of its own is the rules', exit 10: %d \"%s\"", r.code, r.detail);
	{
		static const struct {
			const char *name, *req;
			size_t n; // 0: strlen
		} bad[] = {
			{ "an empty request", "", 0 },
			{ "not a request", "hello\n", 0 },
			{ "an old version", "techo5-check-shader 0\nside 8 8\nlimit 1 1 1\nsource 0\n", 0 },
			{ "no side", "techo5-check-shader 1\nlimit 8000 16000 1000\nsource 0\n", 0 },
			{ "a side of 0", "techo5-check-shader 1\nside 0 8\nlimit 8000 16000 1000\nsource 0\n", 0 },
			{ "a side of 601", "techo5-check-shader 1\nside 601 8\nlimit 8000 16000 1000\nsource 0\n", 0 },
			{ "a limit of 0", "techo5-check-shader 1\nside 8 8\nlimit 0 16000 1000\nsource 0\n", 0 },
			{ "a total of 60001 ms", "techo5-check-shader 1\nside 8 8\nlimit 8000 16000 60001\nsource 0\n", 0 },
			{ "a source shorter than it says", "techo5-check-shader 1\nside 8 8\nlimit 8000 16000 1000\nsource 20\nvec4 shade", 0 },
			{ "a source longer than it says", "techo5-check-shader 1\nside 8 8\nlimit 8000 16000 1000\nsource 3\nvec4 shade", 0 },
			{ "a header with no end", "techo5-check-shader 1\nside 8 8\nlimit 8000 16000 1000\nsource 3", 0 },
			{ "a negative length", "techo5-check-shader 1\nside 8 8\nlimit 8000 16000 1000\nsource -1\nabc", 0 },
		};
		for (size_t i = 0; i < sizeof(bad) / sizeof(bad[0]); i++) {
			check_raw(prod, NULL, bad[i].req, bad[i].n ? bad[i].n : strlen(bad[i].req), 20000, &r);
			check(r.code == 2 && !strcmp(r.verdict, "failed") && r.detail[0] && !r.timed_out && r.typical < 0, "%s: %s exit %d (timed out %d) \"%s\", want failed, exit 2",
			      bad[i].name, r.verdict, r.code, r.timed_out, r.detail);
		}
		// A request over any size it may be: not read to its end
		char *big = malloc(200000);
		memset(big, 'a', 200000);
		check_raw(prod, NULL, big, 200000, 20000, &r);
		check(r.code == 2 && !r.timed_out, "a request of 200000 bytes: exit %d", r.code);
		free(big);
		// A source over its size is the rules' (the loader's text), not an input error
		char *src = malloc(9000);
		memset(src, ' ', 9000);
		src[8999] = 0;
		check_run(prod, NULL, 8, 8, MEDIAN_US, MAX_US, TOTAL_MS, src, 8999, &r);
		check(r.code == 10 && strstr(r.detail, "over 8192 bytes"), "a source of 8999 bytes is refused as the loader refuses it: %d \"%s\"", r.code, r.detail);
		// Source that begins with white space is the source's: it is not part of the header
		const char *blank = "\n\n  vec4 shade(vec2 p) { return vec4(0.0); }\n";
		check_run(prod, NULL, 8, 8, MEDIAN_US, MAX_US, TOTAL_MS, blank, strlen(blank), &r);
		check(r.code == 0, "a source that begins with blank lines is taken whole: %d \"%s\"", r.code, r.detail);
		free(src);
	}

	fprintf(stderr, "== the shipped build has no way to be made slow, the test build has\n");
	check(mentions(prod, "TECHO5_GPU_SLOW") == 0 && mentions(prod, "TECHO5_GPU_PROBE_FAIL") == 0, "the shipped helper does not carry the test switches");
	check(mentions(test_build, "TECHO5_GPU_SLOW") == 1 && mentions(test_build, "TECHO5_GPU_PROBE_FAIL") == 1, "the test build does");
	run(prod, "200000", RING, MEDIAN_US, MAX_US, TOTAL_MS, &r);
	show("the shipped helper told to be slow", &r);
	check(r.code == 0 && r.typical < 4000, "it is not made slow by TECHO5_GPU_SLOW: %s exit %d typical %ld", r.verdict, r.code, r.typical);

	fprintf(stderr, "== the three limits, each with a program just under it\n");
	// every draw 4.5 ms slower: under the median limit (8000) and the max limit (16000)
	run(test_build, "4500", RING, MEDIAN_US, MAX_US, TOTAL_MS, &r);
	show("4.5 ms on every draw", &r);
	check(r.code == 0 && r.typical >= 4000 && r.typical < 8000, "4.5 ms more on every draw passes, typical %ld (exit %d)", r.typical, r.code);
	// every draw 12 ms slower: over the median limit, under the max limit
	run(test_build, "12000", RING, MEDIAN_US, MAX_US, TOTAL_MS, &r);
	show("12 ms on every draw", &r);
	check(r.code == 12 && !strcmp(r.verdict, "slow") && !strcmp(r.limit, "median") && r.typical >= 8000 && r.typical < 16000,
	      "12 ms more on every draw is slow by the median: %s exit %d limit \"%s\" typical %ld", r.verdict, r.code, r.limit, r.typical);
	// only the draws of time 3599 (a sixth of them) 12 ms slower: the median holds, and the max is under its limit
	run(test_build, "12000@3599", RING, MEDIAN_US, MAX_US, TOTAL_MS, &r);
	show("12 ms at time 3599", &r);
	check(r.code == 0 && r.typical < 4000 && r.max >= 11000 && r.max < 16000, "12 ms more at one time only passes, typical %ld max %ld (exit %d)", r.typical,
	      r.max, r.code);
	// 20 ms: the median holds, the max is over
	run(test_build, "20000@3599", RING, MEDIAN_US, MAX_US, TOTAL_MS, &r);
	show("20 ms at time 3599", &r);
	check(r.code == 12 && !strcmp(r.verdict, "slow") && !strcmp(r.limit, "max") && r.typical < 8000 && r.max > 16000,
	      "20 ms more at one time only is slow by the max: %s exit %d limit \"%s\" typical %ld max %ld", r.verdict, r.code, r.limit, r.typical, r.max);
	// the limits are the request's: the same program, a median of 20 ms and a max of 40 ms, passes
	run(test_build, "12000", RING, 20000, 40000, TOTAL_MS, &r);
	check(r.code == 0, "the limit is the request's: 12 ms every draw passes a median of 20 ms (exit %d)", r.code);
	// the total: 2 ms on each of the 285 draws is over 100 ms together, and it stops there
	{
		struct timespec a, b;
		clock_gettime(CLOCK_MONOTONIC, &a);
		run(test_build, "2000", RING, MEDIAN_US, MAX_US, 100, &r);
		clock_gettime(CLOCK_MONOTONIC, &b);
		long ms = (b.tv_sec - a.tv_sec) * 1000 + (b.tv_nsec - a.tv_nsec) / 1000000;
		show("2 ms every draw, 100 ms in all", &r);
		check(r.code == 12 && !strcmp(r.limit, "total") && r.draws < 285, "the total limit stops it: %s exit %d limit \"%s\" after %ld draws, %ld ms", r.verdict, r.code,
		      r.limit, r.draws, ms);
		run(test_build, "2000", RING, MEDIAN_US, MAX_US, 5000, &r);
		check(r.code == 0 && r.draws == 285, "and 5000 ms in all is enough for it: exit %d, draws %ld", r.code, r.draws);
	}
	node_given(&r);
	leak_control(&r);
	fprintf(stderr, "%d checks, %d failed\n", checks, failures);
	return failures ? 1 : 0;
}
