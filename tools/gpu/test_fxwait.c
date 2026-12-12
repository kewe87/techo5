// test_fxwait.c - fxwait.h against a panel that flips every 16.67 ms, with no GPU: the helper's loop
// (wait, draw, show() returning at the next flip after the draw was queued) played out as arithmetic, for
// the old grid and for fx_gap_ms. Run: cc -O2 -o /tmp/test_fxwait test_fxwait.c && /tmp/test_fxwait
// (exit 0 when the frames come as they should, a line for each case).
#include <stdio.h>
#include <stdlib.h>
#include "fxwait.h"

#define FRAMES 600

// run plays FRAMES frames of a loop that waits wait(...) ms, draws for `render` ms, queues the flip, and
// is shown at the first panel flip (a multiple of period, plus `phase`) after that. It counts the gaps
// between shown frames that are longer than 1.5 periods, and the longest.
typedef double (*waiter)(double now, double flip, double t0, double every, double period);

static double grid(double now, double flip, double t0, double every, double period)
{
	(void)flip;
	(void)period;
	double next = t0 + every * (double)(long)((now - t0) / every + 1);
	return next > now ? (double)(int)(next - now + 0.999) : 0;
}

static double aligned(double now, double flip, double t0, double every, double period)
{
	(void)t0;
	return (double)(int)(fx_gap_ms(now, flip, every, period) + 0.999);
}

static void run(waiter w, double every, double period, double render, double phase, int *slow, double *longest, double *mean)
{
	double t0 = 0, flip = phase, now = phase, prev = phase, sum = 0;
	*slow = 0;
	*longest = 0;
	for (int i = 0; i < FRAMES; i++) {
		now += w(now, flip, t0, every, period);
		double queued = now + render;
		// the first flip after the draw was queued
		double v = phase + period * (double)((long)((queued - phase) / period) + 1);
		now = flip = v;
		double gap = v - prev;
		prev = v;
		sum += gap;
		if (gap > 1.5 * period)
			(*slow)++;
		if (gap > *longest)
			*longest = gap;
	}
	*mean = sum / FRAMES;
}

int main(void)
{
	const double period = 1000.0 / 60 * 1.0; // 16.667
	int bad = 0;
	struct { const char *name; double every; double render; } cases[] = {
		{ "every 16, a 3 ms draw", 16, 3 }, { "every 16, a 7 ms draw", 16, 7 }, { "every 16, a 1 ms draw", 16, 1 },
		{ "every 8, a 3 ms draw", 8, 3 }, { "every 33, a 3 ms draw", 33, 3 }, { "every 33, a 9 ms draw", 33, 9 },
	};
	for (unsigned i = 0; i < sizeof(cases) / sizeof(cases[0]); i++) {
		int gslow = 0, aslow = 0;
		double glong, along, gmean, amean;
		run(grid, cases[i].every, period, cases[i].render, 3.1, &gslow, &glong, &gmean);
		run(aligned, cases[i].every, period, cases[i].render, 3.1, &aslow, &along, &amean);
		// What the aligned loop should do: a frame every period for an every up to the period, every two
		// for 33, and no frame longer than the one it is asked for plus a period.
		double want = (long)(cases[i].every / period + 0.5) < 1 ? period : (long)(cases[i].every / period + 0.5) * period;
		int ok = amean > want - 0.5 && amean < want + 0.5 && along < want + 0.5;
		printf("%-26s grid: %3d slow of %d (mean %.2f ms, longest %.1f)   aligned: %3d slow (mean %.2f ms, longest %.1f)   %s\n",
		       cases[i].name, gslow, FRAMES, gmean, glong, aslow, amean, along, ok ? "ok" : "FAIL");
		if (!ok)
			bad = 1;
	}
	// A frame never shown, or a panel of no period, waits what it was asked.
	if (fx_gap_ms(100, 0, 16, period) != 16 || fx_gap_ms(100, 90, 16, 0) != 16) {
		puts("no flip or no period: FAIL");
		bad = 1;
	}
	// Never negative, whatever the time.
	if (fx_gap_ms(500, 100, 33, period) != 0) {
		puts("late: FAIL");
		bad = 1;
	}
	return bad;
}
