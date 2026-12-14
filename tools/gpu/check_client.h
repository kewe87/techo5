// check_client.h - what the test clients of tools/gpu share to run `techo5-gpu --check-shader` as echod does:
// the request on its standard input, its one line on its standard output, its exit status. Included by
// test_check.c and test_addon.c, each of which defines what it needs of <stdio.h>, <string.h>, <unistd.h> and
// the rest before it.
#ifndef CHECK_CLIENT_H
#define CHECK_CLIENT_H

#include <dirent.h>
#include <poll.h>
#include <signal.h>
#include <stdlib.h>
#include <sys/wait.h>
#include <time.h>

struct check_result {
	int code;		// the exit status, or -1 when it did not exit
	int sig;		// the signal that ended it, else 0
	int timed_out;		// the client killed it for taking longer than it was given
	int card_seen;		// a /dev/dri/card* was open in the process at some time while it ran
	int fds_seen;		// how many times its descriptors were looked at
	char line[1024];	// its standard output
	char verdict[16];
	char limit[16];
	char renderer[96];
	char detail[160];
	long typical, max, idle, draws;	// -1 when it did not say
};

static char *check_field(const char *line, const char *key)
{
	static char out[2][256];
	static int flip;
	char *dst = out[flip ^= 1];
	size_t kl = strlen(key);
	for (const char *p = line; p && *p;) {
		const char *end = strchr(p, '\t');
		size_t n = end ? (size_t)(end - p) : strlen(p);
		if (n > kl && !strncmp(p, key, kl) && p[kl] == '=') {
			snprintf(dst, sizeof(out[0]), "%.*s", (int)(n - kl - 1), p + kl + 1);
			return dst;
		}
		p = end ? end + 1 : NULL;
	}
	return NULL;
}

static void check_parse(struct check_result *r)
{
	char *nl = strchr(r->line, '\n');
	if (nl)
		*nl = 0;
	size_t vl = strcspn(r->line, "\t");
	snprintf(r->verdict, sizeof(r->verdict), "%.*s", (int)vl, r->line);
	const char *rest = r->line[vl] ? r->line + vl + 1 : "";
	char *v;
	r->typical = (v = check_field(rest, "typical_us")) ? atol(v) : -1;
	r->max = (v = check_field(rest, "max_us")) ? atol(v) : -1;
	r->idle = (v = check_field(rest, "idle_us")) ? atol(v) : -1;
	r->draws = (v = check_field(rest, "draws")) ? atol(v) : -1;
	snprintf(r->limit, sizeof(r->limit), "%s", (v = check_field(rest, "limit")) ? v : "");
	snprintf(r->renderer, sizeof(r->renderer), "%s", (v = check_field(rest, "renderer")) ? v : "");
	snprintf(r->detail, sizeof(r->detail), "%s", (v = check_field(rest, "detail")) ? v : "");
}

// check_raw runs the helper with --check-shader, gives it req (n bytes) and closes its input, and collects what
// it said for up to timeout_ms (it is killed after that). slow, when not NULL, is TECHO5_GPU_SLOW for it.
static int check_raw(const char *helper, const char *slow, const void *req, size_t n, int timeout_ms, struct check_result *r)
{
	memset(r, 0, sizeof(*r));
	r->code = -1;
	int in[2], out[2];
	if (pipe(in) || pipe(out))
		return -1;
	pid_t pid = fork();
	if (pid < 0)
		return -1;
	if (!pid) {
		dup2(in[0], 0);
		dup2(out[1], 1);
		close(in[0]), close(in[1]), close(out[0]), close(out[1]);
		setenv("LIBGL_ALWAYS_SOFTWARE", "1", 1);
		if (slow)
			setenv("TECHO5_GPU_SLOW", slow, 1);
		else
			unsetenv("TECHO5_GPU_SLOW");
		execl(helper, helper, "--check-shader", (char *)NULL);
		_exit(127);
	}
	close(in[0]), close(out[1]);
	signal(SIGPIPE, SIG_IGN);
	// The request is small enough for the pipe: written whole, then closed, as echod does.
	ssize_t wrote = n ? write(in[1], req, n) : 0;
	(void)wrote; // the process may have gone already: what it said is read all the same
	close(in[1]);
	struct timespec t0;
	clock_gettime(CLOCK_MONOTONIC, &t0);
	size_t got = 0;
	char dir[64];
	snprintf(dir, sizeof(dir), "/proc/%d/fd", pid);
	for (;;) {
		struct timespec t1;
		clock_gettime(CLOCK_MONOTONIC, &t1);
		long ms = (t1.tv_sec - t0.tv_sec) * 1000 + (t1.tv_nsec - t0.tv_nsec) / 1000000;
		if (ms > timeout_ms) {
			kill(pid, SIGKILL);
			r->timed_out = 1;
			break;
		}
		// Which files it has open, while it runs: a card would be the panel's.
		DIR *d = opendir(dir);
		if (d) {
			r->fds_seen++;
			for (struct dirent *e; (e = readdir(d));) {
				char link[64], tgt[256];
				snprintf(link, sizeof(link), "%s/%s", dir, e->d_name);
				ssize_t k = readlink(link, tgt, sizeof(tgt) - 1);
				if (k > 0) {
					tgt[k] = 0;
					if (strstr(tgt, "/dev/dri/card"))
						r->card_seen = 1;
				}
			}
			closedir(d);
		}
		struct pollfd p = { out[0], POLLIN, 0 };
		int pr = poll(&p, 1, 15);
		if (pr > 0) {
			ssize_t k = read(out[0], r->line + got, sizeof(r->line) - 1 - got);
			if (k <= 0)
				break;
			got += k;
			if (got >= sizeof(r->line) - 1) {
				kill(pid, SIGKILL);
				break;
			}
		}
	}
	close(out[0]);
	int ws = 0;
	waitpid(pid, &ws, 0);
	if (WIFEXITED(ws))
		r->code = WEXITSTATUS(ws);
	else if (WIFSIGNALED(ws))
		r->sig = WTERMSIG(ws);
	check_parse(r);
	return 0;
}

// check_run asks for src (n bytes) to be checked over a w x h picture, held to the three limits.
static int check_run(const char *helper, const char *slow, unsigned w, unsigned h, unsigned median_us, unsigned max_us,
		     unsigned total_ms, const char *src, size_t n, struct check_result *r)
{
	char head[160];
	int hl = snprintf(head, sizeof(head), "techo5-check-shader 1\nside %u %u\nlimit %u %u %u\nsource %zu\n", w, h, median_us, max_us,
			  total_ms, n);
	char *req = malloc(hl + n);
	memcpy(req, head, hl);
	memcpy(req + hl, src, n);
	int rc = check_raw(helper, slow, req, hl + n, 120000, r);
	free(req);
	return rc;
}

#endif
