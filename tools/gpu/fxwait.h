// fxwait.h - when a frame that draws itself is drawn again, as arithmetic on times in ms, so that
// test_fxwait.c can run it without a GPU. Included by techo5-gpu.c.
//
// A frame that moves by itself (OP_FX_PRESENT's a[4], every) used to be drawn again on a grid of its own,
// t0 + n * every, and every is 16 ms against a panel that flips every 16.67: show() returns at a flip, the
// next grid point is then up to 16 ms away, and each time the grid slips a flip behind the draw lands in
// the flip after the next: a frame of 33 ms among those of 16.7 (measured: p95 30 ms, max 34 ms, a third of
// the frames). The grid is gone: the next draw is placed against the last flip, which is the panel's own
// clock.
//
// A draw is queued by show() and shown at the next flip after it was queued, so to be shown n flips after
// the last one it must be queued in the (n-1)th to the nth flip's interval: begun just after the one
// before for n = 1 (the flip then waits for it), a quarter of an interval into the (n-1)th otherwise, which
// leaves most of an interval for the draw to take.

#ifndef FXWAIT_H
#define FXWAIT_H

// fx_gap_ms is how long to wait, from now, to draw again the frame asked to be drawn every `every` ms,
// the last frame having been shown (flipped) at `flip` on a panel whose frame is `period` ms. Never
// negative. A frame never shown (flip <= 0), or a panel of no known period, waits `every`.
static inline double fx_gap_ms(double now, double flip, double every, double period)
{
	if (flip <= 0 || period <= 0)
		return every;
	// How many panel frames each draw is to take: as many as `every` comes nearest to, and one at least.
	double n = (double)(long)(every / period + 0.5);
	if (n < 1)
		n = 1;
	double at = (n - 1) * period + (n > 1 ? 0.25 * period : 0); // from the last flip
	double wait = at - (now - flip);
	return wait > 0 ? wait : 0;
}

#endif
