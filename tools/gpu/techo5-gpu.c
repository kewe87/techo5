// SPDX-License-Identifier: MIT
//
// techo5-gpu: the GPU for echod on the mainline 2nd gen Show 8 (Mali-G72) and 2nd gen Show 5
// (Mali-T720), and on the 1st gen Show 5's vendor kernel (Mali-T720 behind Arm's kbase driver), through
// Mesa's panfrost. One process owns the GPU and the panel, and echod asks it, over a SOCK_SEQPACKET
// socket on fd 3, for two things:
//
//   - the screen: echod draws its landscape canvas into shared memory as it always has; this uploads
//     it, draws it rotated onto the portrait panel, and shows it with a page flip at vblank (DRM/KMS
//     through GBM, so no tearing and no rotation on the cores). A video frame is drawn the same way,
//     with the canvas's controls blended over it. Where the kernel has no DRM (the 1st gen Show 5's)
//     the panel is the framebuffer device instead: see "the framebuffer's panel" below.
//   - the camera: a packed 10-bit Bayer frame is unpacked, demosaiced (bilinear, edges mirrored) and
//     put through echod's tone tables in a fragment shader, and read back as RGBA, or as YUYV for the
//     Show 8's JPEG encoder.
//
// The shaders are OpenGL ES 2.0, the most the Show 5's Mali-T720 offers. Should this process be
// missing or die, echod draws and develops on the cores as it did before.
//
// Messages are struct req one way and struct rep the other; buffers are memfds passed once, with
// SCM_RIGHTS, and mapped on both sides.

#define _GNU_SOURCE
#include <EGL/egl.h>
#include <EGL/eglext.h>
#include <GLES2/gl2.h>
#include <GLES2/gl2ext.h>
#include <errno.h>
#include <dirent.h>
#include <fcntl.h>
#include <gbm.h>
#include <linux/fb.h>
#include <poll.h>
#include <stdarg.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/ioctl.h>
#include <sys/mman.h>
#include <sys/prctl.h>
#include <sys/resource.h>
#include <sys/socket.h>
#include <sys/stat.h>
#include <math.h>
#include <time.h>
#include <unistd.h>
#include <xf86drm.h>
#include <xf86drmMode.h>
#include "fxwait.h"
#if defined(__aarch64__) || defined(__ARM_NEON)
#include <arm_neon.h>
#endif

enum {
	OP_HELLO = 1,
	OP_DISPLAY_OPEN = 2,	// a[0..2] canvas w, h, rotated; fd: the canvas (w*h*4)
	OP_PRESENT = 3,		// draw the canvas; a[0] bit 0: measure it first, the reply's a[0] then being its
				// brightest red, green or blue value plus 1; bit 1 (without bit 0): answer as soon
				// as the canvas has been copied, which frees echod to draw the next frame while
				// this one is drawn and waits for the panel. The request after it waits for the
				// frame to be on the panel, and is answered with the frame's error in its own
				// place if there was one. Only the framebuffer's panel answers early; elsewhere
				// the bit changes nothing.
	OP_PRESENT_FRAME = 4,	// a[0..1] frame w, h in panel orientation, a[2..5] overlay rect in canvas
				// coordinates (x0, y0, x1, y1), a[6] bit 0: the frame's bytes are B, G, R, A (the
				// framebuffer's order), else R, G, B, A; fd: the frame (w*h*4), passed when it changes
	OP_DEVELOP = 5,		// a[0..4] w, h, bpl, blue first, out; fds: raw, tables (3*2048 bytes), out,
				// passed when they change. out: 0 RGBA (w*h*4) and 1 YUYV (w*h*2) read back into
				// the out buffer; 3 YUV 4:2:0 planes (Y, Cb, Cr: w*h*3/2) read back likewise; 2
				// YUYV left in a linear buffer of the GPU's whose dmabuf the reply carries the
				// first time (a[0] 1 when it does, a[1] its stride), for a JPEG encoder to read in
				// place: on these SoCs the CPU reads GPU memory uncached, about 160 MB/s, so a
				// picture read back costs more than developing it.
	OP_BLANK = 6,		// a[0]: 1 off, 0 on
	OP_COLOR = 8,		// the display pipeline's own color blocks (CCORR and GAMMA, as the CRTC's CTM and
				// GAMMA_LUT): a[0] bit 0 a matrix is given, else the identity; bit 1 curves are given,
				// else none (the identity, should a curve have been set before); fd: struct color,
				// passed when it changes. The reply's a[0] is GAMMA_LUT_SIZE, a[1] bit 0 there is a
				// CTM, bit 1 a GAMMA_LUT. a[0] 0 with no CTM or LUT ever set costs nothing. On the
				// framebuffer's panel there are no such blocks: the matrix is applied where the
				// panel's pixels are drawn (and says so as a CTM), and there are no curves.
	OP_SYNC = 10,		// nothing of its own: answered once a frame presented early is on the panel
	// Effects: frames drawn through a fragment shader of echod's own, over the canvas (see "effects").
	OP_FX_PROGRAM = 11,	// a[0] the program's slot, a[1] 0: a present's, 1: a pass's (OP_FX_PASS), 2:
				// items' (OP_FX_ITEMS), 3: an add-on's (OP_FX_ADDON; only in the slots from
				// ADDON_SLOT0); fd: its source, text. The reply's text is the compiler's when it
				// is refused (-EINVAL).
	OP_FX_TEXTURE = 12,	// a[0] a texture's slot, a[1..2] its w, h, a[3] bit 0: read smoothly between its
				// texels, a[4..5] the rows changed, from and to (0, 0: all); fd: its pixels
				// (w*h*4, bytes R, G, B, A), passed when the buffer is new. Copied now.
	OP_FX_PRESENT = 13,	// draw the canvas through a program: a[0] bit 0: the canvas is as it was last
				// copied (no new copy), bit 1: answer early, as OP_PRESENT's; a[1] the program's
				// slot, a[2] how many of its parameters (vec4s) are given, a[3] the texture slots
				// it reads, a bit each; a[4] if not 0, draw the frame again every a[4] ms, its
				// passes too, for up to a[5] ms or until the next request (an effect that moves by
				// itself: its programs' `since`); a[6] if not 0, the frames from here are
				// counted under that tag (see "frame statistics"); fd: the parameters (floats),
				// passed when the buffer is new
	OP_FX_PASS = 14,	// draw a pass's program into a texture now, for a present's program to read: a[0]
				// the program's slot, a[1] the texture's (one OP_FX_TEXTURE made, not among those
				// read), a[2] how many parameters, a[3] the textures it reads, as OP_FX_PRESENT's;
				// a[4], a[5] the rectangle drawn, x0 | y0 << 16 and x1 | y1 << 16 (0, 0: all of
				// it); fd: the parameters, the same buffer as OP_FX_PRESENT's, taken now
	OP_FX_ITEMS = 15,	// items for the next present to draw over its frame, each a quad of their own
				// program's: a[0] the program's slot, a[1] how many items, a[2] how many
				// parameters, a[3] the textures it reads; a[4] which of FX_ITEMSETS buffers holds
				// them; a[5] bit 0: fd[0] is the items (12 floats each), bit 1: the next fd is the
				// parameters' buffer. The items are copied now.
	OP_FX_ADDON = 20,	// (16 to 19 are the video's, below) the canvas, and an add-on's program drawn over a rectangle of it (see "add-on
				// looks"): a[0] bit 0: the canvas is as it was last copied (no new copy; copied
				// all the same if this helper has none yet), no other bit; a[1] the program's
				// slot (a class 3 one); a[2], a[3] the rectangle in canvas pixels, x0 | y0 << 16
				// and x1 | y1 << 16; a[4] if not 0, draw it again every a[4] ms (at least
				// ADDON_EVERY_MIN) for up to a[5] ms (at most ADDON_FOR_MAX) or until the next
				// request, its times moving on; a[6] the texture slots it reads, a bit each,
				// ADDON_TEX0 and the three above only; fd: ADDON_FLOATS floats (see struct
				// addon_in), passed when the buffer is new. The reply's a[0], a[1] are the every
				// and the for it was drawn with, and a[2] what the meter has seen of the program
				// (ADDON_F_* in the low byte, its last draw in microseconds above them): a
				// program it let go for being slow is unloaded, and a request for it is refused
				// with ECANCELED until the slot is given a program again (see "the meter of an
				// add-on's draws"). There is also techo5-gpu --check-shader, run by itself, not
				// over this socket (see "the check of an add-on's shader").
	OP_FX_SURFACE = 21,	// a small add-on look for the next frame to draw over its picture, up to SURF_MAX
				// of them side by side, whatever the frame is (OP_FX_PRESENT's, with its ring, or
				// OP_PRESENT's, the canvas alone; see "add-on surfaces"): a[0] bits 0 to 7 the
				// surface's own slot, which holds its numbers' buffer, bit 8 instead: drop the ones
				// given and not yet drawn, and say what this helper holds them to (a[0] SURF_MAX, a[1]
				// SURF_PIXELS_MAX, a[2] SURF_BUDGET_US); a[1] to a[6] as OP_FX_ADDON's a[1] to a[6]
				// (program, rectangle, every, for, textures); fd: the numbers, as OP_FX_ADDON's. The
				// reply's a[0], a[1], a[2] are the every and the for it was given and the program's
				// meter, as OP_FX_ADDON's. A helper from before this answers ENOSYS.
	OP_LIFT = 9,		// the gain every present from now draws its pixels with, for a backlight turned down
				// by as much (echod's screen/lift.go): a[0] the gain in 1/65536, 0 or 65536 and
				// under being none; a[1] bit 0: draw the last canvas again with it now, which is
				// -EAGAIN when the last present was not the canvas alone.
	// A hardware-decoded video frame in MM21 (MediaTek 16x32 tiles, Y then NV12 UV), detiled, converted to
	// RGB, cropped, scaled and turned onto the panel by the GPU (see "MM21").
	OP_PRESENT_MM21 = 16,	// a[0] buf w | buf h << 16 (the buffer's, tile-aligned: w % 16, h % 32 == 0),
				// plus in bits 30-31 of a[0]: bit 30 the matrix is BT.709 (else BT.601), bit 31 full
				// range (else limited); a[1] crop x | y << 16, plus bit 31: nearest (else bilinear);
				// a[2] crop w | h << 16; a[3] destination x0 | y0 << 16 and a[4] x1 | y1 << 16, in
				// canvas coordinates (outside it the frame is black); a[5], a[6] the overlay's
				// rectangle as x0 | y0 << 16 and x1 | y1 << 16, as OP_PRESENT_FRAME's a[2..5] (empty:
				// none); fd: the frame, buf w * buf h * 3 / 2 bytes, passed when it changes
	OP_PRESENT_NV12 = 18,	// the same from a frame the CPU already de-tiled: linear NV12, w * h * 3 / 2 bytes (Y,
				// then Cb, Cr interleaved at w * h), a[0] w | h << 16 and the flag bits as op 16's; the
				// crop is inside it (the whole of it, usually); w, h even. Sampled with the GPU's own
				// filtering (a[1] bit 31: nearest, else linear), so it costs a fraction of op 16.
	OP_NV12_CHECK = 19,	// OP_MM21_CHECK for a linear NV12 frame
	OP_MM21_CHECK = 17,	// the same, drawn at the crop's size, 1:1, into a buffer and read back, for
				// comparing with a CPU conversion: a[0..2] as OP_PRESENT_MM21's without the flag
				// bits, a[3] the flags (bit 0 BT.709, bit 1 full range; always nearest); fds: the
				// frame (as OP_PRESENT_MM21's, when new), the out buffer (crop w * h * 4 bytes, R,
				// G, B, A), when new
};

// struct color is OP_COLOR's buffer: a 3x3 matrix applied to the panel's R, G, B (row-major, out =
// m * in, 16.16 fixed point), then one curve a channel, 256 points over the input's range, 0..65535.
struct color {
	int32_t m[9];
	uint16_t curve[3][256];
};

struct req {
	uint32_t op;
	uint32_t a[7];
};

struct rep {
	int32_t status;		// 0, or a negative errno
	uint32_t a[3];
	char text[112];
};

static const char *log_name = "techo5-gpu";
static int debug; // TECHO5_GPU_DEBUG set: time each development's steps on stderr

static double now_ms(void)
{
	struct timespec t;
	clock_gettime(CLOCK_MONOTONIC, &t);
	return t.tv_sec * 1e3 + t.tv_nsec / 1e6;
}
#define say(...) do { fprintf(stderr, "%s: ", log_name); fprintf(stderr, __VA_ARGS__); fputc('\n', stderr); } while (0)

// ---- shared buffers ----

// MAX_SIDE caps every picture's width and height (and a raw frame's bytes a line at twice it), so the
// sizes worked out from a request, done in 64 bits, stay far from overflowing anything.
#define MAX_SIDE 8192

struct shm {
	int fd;
	void *p;
	size_t size;
};

// shm_take puts the memfd *fd, when one was passed, in m's place, and takes it: *fd becomes -1, and
// it is closed here if it cannot be used. Either way m must then hold need bytes. Nothing of m changes
// unless the new buffer is mapped and big enough: a request refused leaves what was there.
static int shm_take(struct shm *m, int *fd, uint64_t need)
{
	if (*fd < 0)
		return m->p && m->size >= need ? 0 : -EINVAL;
	int f = *fd;
	*fd = -1;
	off_t size = lseek(f, 0, SEEK_END);
	if (size <= 0 || (uint64_t)size < need || (uint64_t)size > SIZE_MAX) {
		close(f);
		return -EINVAL;
	}
	void *p = mmap(NULL, size, PROT_READ | PROT_WRITE, MAP_SHARED, f, 0);
	if (p == MAP_FAILED) {
		int err = -errno;
		close(f);
		return err;
	}
	if (m->p)
		munmap(m->p, m->size);
	if (m->fd >= 0)
		close(m->fd);
	m->fd = f, m->p = p, m->size = size;
	return 0;
}

// side_ok is whether a width or height is one a request may ask for.
static int side_ok(uint32_t v) { return v > 0 && v <= MAX_SIDE; }

// ---- GL ----

// gl_log is what the compiler last said against a shader, for a reply to carry.
static char gl_log[1024];

static GLuint shader(GLenum type, const char *src)
{
	GLuint s = glCreateShader(type);
	glShaderSource(s, 1, &src, NULL);
	glCompileShader(s);
	GLint ok;
	glGetShaderiv(s, GL_COMPILE_STATUS, &ok);
	if (!ok) {
		glGetShaderInfoLog(s, sizeof(gl_log), NULL, gl_log);
		say("shader: %s", gl_log);
		glDeleteShader(s);
		return 0;
	}
	return s;
}

// program links vs and fs, fs with defines ("#define ..." lines, or "") ahead of it.
static GLuint program(const char *vs, const char *defines, const char *fs)
{
	char *src = malloc(strlen(defines) + strlen(fs) + 1);
	if (!src)
		return 0;
	strcpy(src, defines);
	strcat(src, fs);
	GLuint v = shader(GL_VERTEX_SHADER, vs), f = shader(GL_FRAGMENT_SHADER, src);
	free(src);
	if (!v || !f) {
		glDeleteShader(v); // 0 is ignored
		glDeleteShader(f);
		return 0;
	}
	GLuint p = glCreateProgram();
	glAttachShader(p, v);
	glAttachShader(p, f);
	glBindAttribLocation(p, 0, "pos");
	glLinkProgram(p);
	// The program keeps what it linked; the shaders go with it when it is deleted.
	glDeleteShader(v);
	glDeleteShader(f);
	GLint ok;
	glGetProgramiv(p, GL_LINK_STATUS, &ok);
	if (!ok) {
		glGetProgramInfoLog(p, sizeof(gl_log), NULL, gl_log);
		say("link: %s", gl_log);
		glDeleteProgram(p);
		return 0;
	}
	return p;
}

// One full-target quad. The fragment shaders work out their pixel from uv, the target's coordinates
// from 0 to 1, bottom-up, interpolated at full precision. Not from gl_FragCoord: OpenGL ES 2.0 gives it
// only medium precision, a 16-bit float on these GPUs, which cannot hold x + 0.5 past 1024, so on the
// Show 8 every odd column beyond 1024 came out as its even neighbor.
//
// flip turns uv upside down, for a target whose first row in memory is the panel's top one (the
// framebuffer's panel): the shaders below go on taking uv as a window's, bottom-up.
static const char *vs_quad =
	"attribute vec2 pos;\n"
	"uniform float flip;\n"
	"varying highp vec2 uv;\n"
	"void main() {\n"
	"  uv = pos * 0.5 + 0.5;\n"
	"  if (flip > 0.5) uv.y = 1.0 - uv.y;\n"
	"  gl_Position = vec4(pos, 0.0, 1.0);\n"
	"}\n";

static void quad(void)
{
	static const GLfloat v[] = { -1, -1, 1, -1, -1, 1, 1, 1 };
	glVertexAttribPointer(0, 2, GL_FLOAT, GL_FALSE, 0, v);
	glEnableVertexAttribArray(0);
	glDrawArrays(GL_TRIANGLE_STRIP, 0, 4);
}

// Rows. GL counts the window's rows from the bottom (gl_FragCoord.y), while the panel scans out from the
// top and textures hold their first uploaded row, the top one, at t = 0. So the panel row from the top
// is panelh - gl_FragCoord.y, and texture coordinates are taken in top-down picture coordinates. (The
// camera passes draw into a texture and read it back in the same row order, so they need no turn.)
//
// The lift: with the backlight turned down to 1/gain^2.2 of what was asked, every pixel is drawn gain
// times as bright, so the panel shows what it would have. Drawn to an 8-bit buffer, a plain gain would
// skip a code every 1/(gain-1) of them, a step that can show in a smooth dark gradient; an ordered dither
// (4x4 Bayer, from the panel pixel p) puts each pixel on one of its two neighboring codes instead, on
// average at the exact value. The code is taken back to its integer first: a sampler's 8-bit value is
// not exactly k/255 on every GPU (llvmpipe's is a little under), and the dither's margin is 1/32. A gain of 1 leaves the pixel exactly as it was. Nothing clips that the
// gain was chosen for (echod keeps the canvas's brightest value times the gain at 255 or under); what is
// over is held at 255.
//
// The two programs that draw the panel's pixels come in variants, picked for each frame by what it
// needs (panel_program): LIFT when the gain is over 1, TONE when a color matrix is applied here, and,
// for the canvas, OVER when it is the controls blended over a frame. A shader that tests for these as
// it runs pays for them on every pixel all the same, a GPU having no cheap branches: on the 1st gen
// Show 5's Mali-T720 the canvas took 12 ms that way and 3 ms with nothing to test.
#define LIFT_GLSL \
	"uniform float gain;\n" \
	"float bayer2(vec2 a) { return 2.0 * a.x + 3.0 * a.y - 4.0 * a.x * a.y; }\n" \
	"vec3 lift(vec3 c, vec2 p) {\n" \
	"  vec2 a = mod(floor(p), 4.0);\n" \
	"  float m = 4.0 * bayer2(mod(a, 2.0)) + bayer2(floor(a / 2.0));\n" \
	"  vec3 k = floor(c * 255.0 + 0.5);\n" \
	"  return min(floor(k * gain + (m + 0.5) / 16.0), 255.0) / 255.0;\n" \
	"}\n"

// The color matrix (OP_COLOR) where the display pipeline has no block for it: applied to what goes to
// the panel, after the lift. It is linear, so the canvas's controls blended over a frame can each be
// put through it before the blend.
#define TONE_GLSL \
	"uniform mat3 ctm;\n" \
	"vec3 tone(vec3 c) { return clamp(ctm * c, 0.0, 1.0); }\n"

// The canvas onto the panel: panel pixel (px, py) shows canvas (py, panelW-1-px) when rotated, as
// hardware/screen's rotate does. The canvas is premultiplied RGBA; the panel has no alpha.
static const char *fs_canvas =
	"precision highp float;\n"
	"varying highp vec2 uv;\n"
	"uniform sampler2D canvas;\n"
	"uniform vec2 csize;\n"		// canvas w, h
	"uniform float panelw;\n"
	"uniform float panelh;\n"
	"uniform float rotated;\n"
	"uniform vec4 clip;\n"		// OVER: canvas x0, y0, x1, y1 to draw, its alpha kept for the blend
	LIFT_GLSL
	TONE_GLSL
	"void main() {\n"
	"  vec2 p = vec2(uv.x * panelw, (1.0 - uv.y) * panelh);\n"
	"  vec2 c = rotated > 0.5 ? vec2(p.y, panelw - p.x) : p;\n"
	"#ifdef OVER\n"
	"  if (c.x < clip.x || c.y < clip.y || c.x >= clip.z || c.y >= clip.w) discard;\n"
	"#endif\n"
	"  vec4 t = texture2D(canvas, c / csize);\n"
	"  vec3 v = t.rgb;\n"
	"#ifdef LIFT\n"
	"#ifdef OVER\n"
	"  v *= gain;\n"
	"#else\n"
	"  v = lift(v, p);\n"
	"#endif\n"
	"#endif\n"
	"#ifdef TONE\n"
	"  v = tone(v);\n"
	"#endif\n"
	"#ifdef OVER\n"
	"  gl_FragColor = vec4(v, t.a);\n"
	"#else\n"
	"  gl_FragColor = vec4(v, 1.0);\n"
	"#endif\n"
	"}\n";

// A video frame, already in the panel's orientation, top row first like the canvas.
static const char *fs_frame =
	"precision highp float;\n"
	"varying highp vec2 uv;\n"
	"uniform sampler2D frame;\n"
	"uniform float panelw;\n"
	"uniform float panelh;\n"
	"uniform float bgra;\n"	// 1: the frame's bytes are B, G, R, A
	LIFT_GLSL
	TONE_GLSL
	"void main() {\n"
	"  vec2 p = vec2(uv.x * panelw, (1.0 - uv.y) * panelh);\n"
	"  vec3 c = texture2D(frame, vec2(uv.x, 1.0 - uv.y)).rgb;\n"
	"  vec3 v = bgra > 0.5 ? c.bgr : c;\n"
	"#ifdef LIFT\n"
	"  v = lift(v, p);\n"
	"#endif\n"
	"#ifdef TONE\n"
	"  v = tone(v);\n"
	"#endif\n"
	"  gl_FragColor = vec4(v, 1.0);\n"
	"}\n";

// The camera, in two passes. Unpack: the raw frame is a LUMINANCE texture of its bytes, bpl wide, four
// 10-bit samples in five bytes, least significant bits first, so sample k of a group is made of bytes k
// and k+1 of it: floor(lo / 4^k) + mod(hi, 4^(k+1)) * 256 / 4^k, with no branch on k. Each sample is
// unpacked once, into an RGBA texture of the frame's size (high eight bits in r, low two in g), rather
// than by every neighbor that reads it.
static const char *fs_unpack =
	"precision highp float;\n"
	"varying highp vec2 uv;\n"
	"uniform sampler2D raw;\n"
	"uniform vec2 size;\n"		// w, h in pixels
	"uniform float bpl;\n"
	"void main() {\n"
	"  float x = floor(uv.x * size.x), y = (floor(uv.y * size.y) + 0.5) / size.y;\n"
	"  float grp = floor(x / 4.0), k = x - grp * 4.0, b = grp * 5.0 + k;\n"
	"  float lo = floor(texture2D(raw, vec2((b + 0.5) / bpl, y)).r * 255.0 + 0.5);\n"
	"  float hi = floor(texture2D(raw, vec2((b + 1.5) / bpl, y)).r * 255.0 + 0.5);\n"
	"  float p = exp2(2.0 * k);\n"
	"  float v = floor(lo / p) + mod(hi, 4.0 * p) * (256.0 / p);\n"
	"  float h8 = floor(v / 4.0);\n"
	"  gl_FragColor = vec4(h8 / 255.0, (v - h8 * 4.0) / 255.0, 0.0, 1.0);\n"
	"}\n";

// Develop: bilinear demosaic of the unpacked samples (edges mirrored, as Full does), then the tone
// tables, a 2048x3 LUMINANCE texture indexed by twice a sample (they run on the 11-bit scale of a
// summed green pair). Nine reads a pixel, and the colors picked by the pixel's place in its Bayer
// cell with arithmetic, not branches: neighboring pixels sit at all four places, and a GPU running
// them together would otherwise pay for every branch on each.
static const char *fs_develop =
	"precision highp float;\n"
	"varying highp vec2 uv;\n"
	"uniform sampler2D samples;\n"
	"uniform sampler2D tables;\n"
	"uniform vec2 size;\n"
	"uniform float bluefirst;\n"
	"float at(float x, float y) {\n"
	"  x = x < 0.0 ? 1.0 : (x >= size.x ? size.x - 2.0 : x);\n"
	"  y = y < 0.0 ? 1.0 : (y >= size.y ? size.y - 2.0 : y);\n"
	"  vec2 t = texture2D(samples, (vec2(x, y) + 0.5) / size).rg;\n"
	"  return floor(t.r * 255.0 + 0.5) * 4.0 + floor(t.g * 255.0 + 0.5);\n"
	"}\n"
	"float lut(float row, float v) { return texture2D(tables, vec2((2.0 * v + 0.5) / 2048.0, (row + 0.5) / 3.0)).r; }\n"
	"void main() {\n"
	"  float x = floor(uv.x * size.x), y = floor(uv.y * size.y);\n"
	"  float c = at(x, y);\n"
	"  float l = at(x - 1.0, y), r = at(x + 1.0, y), u = at(x, y - 1.0), d = at(x, y + 1.0);\n"
	"  float ul = at(x - 1.0, y - 1.0), ur = at(x + 1.0, y - 1.0), dl = at(x - 1.0, y + 1.0), dr = at(x + 1.0, y + 1.0);\n"
	"  float hor = floor((l + r) / 2.0), ver = floor((u + d) / 2.0);\n"
	"  float cross = floor((l + r + u + d) / 4.0), diag = floor((ul + ur + dl + dr) / 4.0);\n"
	"  float ox = mod(x, 2.0), oy = mod(y, 2.0);\n"
	"  float s0 = (1.0 - ox) * (1.0 - oy), s1 = ox * (1.0 - oy), s2 = (1.0 - ox) * oy, s3 = ox * oy;\n"
	// red site: (c, cross, diag); green on a red row: (hor, c, ver); green on a blue row: (ver, c,
	// hor); blue site: (diag, cross, c), before any swap of red and blue.
	"  vec3 rgb = s0 * vec3(c, cross, diag) + s1 * vec3(hor, c, ver) + s2 * vec3(ver, c, hor) + s3 * vec3(diag, cross, c);\n"
	"  if (bluefirst > 0.5) rgb = rgb.bgr;\n"
	"  gl_FragColor = vec4(lut(0.0, rgb.r), lut(1.0, rgb.g), lut(2.0, rgb.b), 1.0);\n"
	"}\n";

// RGBA to YUYV: one output texel per two pixels, (Y0, Cb, Y1, Cr), BT.601 full range as JFIF has it,
// the pair's chroma their average; the bytes read back are the encoder's YUYV as they are.
static const char *fs_yuyv =
	"precision highp float;\n"
	"varying highp vec2 uv;\n"
	"uniform sampler2D rgb;\n"
	"uniform vec2 size;\n"		// the RGBA picture's w, h
	"void main() {\n"
	"  float x = floor(uv.x * size.x * 0.5) * 2.0, y = floor(uv.y * size.y) + 0.5;\n"
	"  vec3 a = texture2D(rgb, vec2((x + 0.5) / size.x, y / size.y)).rgb;\n"
	"  vec3 b = texture2D(rgb, vec2((x + 1.5) / size.x, y / size.y)).rgb;\n"
	"  float y0 = dot(a, vec3(0.299, 0.587, 0.114)), y1 = dot(b, vec3(0.299, 0.587, 0.114));\n"
	"  vec3 m = (a + b) * 0.5;\n"
	"  float cb = dot(m, vec3(-0.168736, -0.331264, 0.5)) + 128.0 / 255.0;\n"
	"  float cr = dot(m, vec3(0.5, -0.418688, -0.081312)) + 128.0 / 255.0;\n"
	"  gl_FragColor = vec4(y0, cb, y1, cr);\n"
	"}\n";

// YUV 4:2:0, one plane a pass: each output texel is four bytes of the plane, so a plane of pw x ph
// bytes is drawn pw/4 x ph and read back as it is. plane 0 is Y; 1 and 2 are Cb and Cr, each the
// average of a 2x2 block of pixels. BT.601 full range, as JFIF has it.
static const char *fs_planar =
	"precision highp float;\n"
	"varying highp vec2 uv;\n"
	"uniform sampler2D rgb;\n"
	"uniform vec2 size;\n"		// the RGBA picture's w, h
	"uniform float plane;\n"
	"vec3 px(float x, float y) { return texture2D(rgb, (vec2(x, y) + 0.5) / size).rgb; }\n"
	"float value(vec3 c) {\n"
	"  if (plane < 0.5) return dot(c, vec3(0.299, 0.587, 0.114));\n"
	"  if (plane < 1.5) return dot(c, vec3(-0.168736, -0.331264, 0.5)) + 128.0 / 255.0;\n"
	"  return dot(c, vec3(0.5, -0.418688, -0.081312)) + 128.0 / 255.0;\n"
	"}\n"
	"void main() {\n"
	"  vec4 o;\n"
	"  if (plane < 0.5) {\n"
	"    float x = floor(uv.x * size.x / 4.0) * 4.0, y = floor(uv.y * size.y);\n"
	"    o = vec4(value(px(x, y)), value(px(x + 1.0, y)), value(px(x + 2.0, y)), value(px(x + 3.0, y)));\n"
	"  } else {\n"
	"    float x = floor(uv.x * size.x / 8.0) * 8.0, y = floor(uv.y * size.y / 2.0) * 2.0;\n"
	"    vec4 v;\n"
	"    for (int i = 0; i < 4; i++) {\n"
	"      float cx = x + float(i) * 2.0;\n"
	"      v[i] = value((px(cx, y) + px(cx + 1.0, y) + px(cx, y + 1.0) + px(cx + 1.0, y + 1.0)) * 0.25);\n"
	"    }\n"
	"    o = v;\n"
	"  }\n"
	"  gl_FragColor = o;\n"
	"}\n";

// What an effect may have: programs, textures (its samplers t0 to t7) and parameters (vec4s, p[]).
#define FX_PROGRAMS 16
#define FX_TEXTURES 10
#define FX_PARAMS 32
#define FX_PASSES 4
#define FX_ITEMSETS 4
#define FX_ITEMS 4096

// What an add-on's look may have (OP_FX_ADDON), whatever the daemon says: this process holds each of its
// requests to these itself. Its programs go in the slots from ADDON_SLOT0 up (the effects of echod's own use
// the first ones), and the pictures it reads in the texture slots from ADDON_TEX0 up, which its program
// sees as t0 to t3.
#define ADDON_SLOT0 12
#define ADDON_TEX0 6
#define ADDON_TEXS 4
#define ADDON_SRC_MAX 8192	// bytes of source
#define ADDON_SIDE_MAX 600	// pixels, a side of its rectangle
#define ADDON_TEX_SIDE 1024	// pixels, a side of one of its pictures
#define ADDON_TEX_BYTES (6 << 20) // all of its pictures together
#define ADDON_EVERY_MIN 33	// ms: it is drawn again no oftener than that
#define ADDON_FOR_MAX 300	// ms: and for no longer than that after a request
#define ADDON_BANDS 18
#define ADDON_PARAMS 16
#define ADDON_AGE_MAX 3600.0f	// seconds: time and the ages of the beat and the flash wrap or stop here

// How long an add-on's program may keep the GPU, as this process holds it to once it is drawing (see "the
// meter of an add-on's draws"). Proposals, none measured on a device yet: they are to be set from what the
// Show 8 does, and they are all here and nowhere else (echod's gpu/check.go says the same of the figures
// that go with --check-shader, which it passes in).
#define ADDON_BUDGET_US 8000		// a draw (the program's own, glFinish to glFinish) over this is a slow one
#define ADDON_SLOW_COUNT 5		// the soft threshold: this many slow draws among
#define ADDON_SLOW_WINDOW 30		// the last this many of a program's draws, and it is let go
#define ADDON_HARD_US 100000		// the hard threshold: one draw over this, and it is let go at once

// A reply to OP_FX_ADDON carries, in its a[2], what this process has seen of the program asked for: these
// flags in the low byte and the program's last draw in microseconds above them (ADDON_LAST_SHIFT, at most
// 2^24 - 1).
#define ADDON_F_SLOW 1			// the soft threshold was reached: the program is unloaded
#define ADDON_F_HARD 2			// the hard threshold was reached: unloaded, and the GPU answered a probe
#define ADDON_LAST_SHIFT 8

// What surfaces may be (OP_FX_SURFACE; see "add-on surfaces"): how many a frame has, how many pixels they cover
// together, and how long the draws of all of them together may keep the GPU in one frame. Their program, their
// rectangle's sides, their numbers, every and for are held to the same limits as OP_FX_ADDON's. Proposals, none
// measured on a device yet, and kept here and nowhere else (echod's gpu has the same figures, which a test holds
// to these).
#define SURF_MAX 3
#define SURF_PIXELS_MAX 360000	// 600 x 600 in all
#define SURF_BUDGET_US 8000	// the sum of the draws of one frame's surfaces; the ring is not counted
#define SURF_REQ_CLEAR 0x100	// OP_FX_SURFACE's a[0]: drop what was given
#define SURF_SKIP_SHIFT 8	// in the second word of a surface's record of a reply: the skipped redraws, above the state
// How a surface's record of a reply says the frame went (its low byte): drawn; left out, the frame's surfaces
// having used the budget; not drawn because its program is gone (let go for being slow, or taken away)
enum { SF_DRAWN = 0, SF_SKIPPED = 1, SF_GONE = 2, SF_NONE = 3 };

// What the meter of one program has seen. One per program slot, and a program's own: another program's
// draws neither count against it nor are counted for it. It begins again when its slot is given a program.
struct addon_meter {
	uint32_t draws;		// drawn since it was loaded
	uint32_t slow;		// bit i (0 the latest): the i'th latest counted draw was a slow one
	uint32_t last_us;	// the latest draw's time, saturated
	uint32_t flags;		// ADDON_F_*, kept until the slot is given another program
};

// addon_in is OP_FX_ADDON's buffer, floats, as the program is given them (see "add-on looks").
struct addon_in {
	float time, level, phase, fade;
	float since_beat, since_flash, reserved0, reserved1; // the last two are 0
	float bands[ADDON_BANDS + 2];			    // the last two are 0
	float prm[ADDON_PARAMS];
};
#define ADDON_FLOATS (sizeof(struct addon_in) / sizeof(float))

// A surface: one add-on look of a frame's up to SURF_MAX, as it was asked for (OP_FX_SURFACE), and how the frame in
// hand has gone with it.
struct surface {
	int used;		// given (in the pending ones), or in the frame in hand
	int off;		// its program is gone: it is not drawn, and the frame's record says so
	uint32_t prog;		// the program's slot
	uint32_t reads, x0, y0, x1, y1, every, dur;
	struct addon_in in;
	double t0;		// when the frame was asked for: the numbers' times go on from here
	uint32_t state;		// SF_*, as the frame's latest draw left it
	uint32_t us;		// its own latest draw in microseconds, or its program's last if it was left out
};

// Extension entry points, looked up at start: the libraries do not export them to link against.
static PFNEGLCREATEIMAGEKHRPROC create_image;
static PFNEGLDESTROYIMAGEKHRPROC destroy_image;
static PFNGLEGLIMAGETARGETTEXTURE2DOESPROC image_texture;

static struct {
	EGLDisplay dpy;
	EGLContext ctx;
	EGLConfig cfg;
	struct gbm_device *gbm;
	int drm;
	char gpu[64];

	// screen
	int open;
	uint32_t pw, ph;	// the panel's size
	drmModeModeInfo mode;
	uint32_t conn, crtc;
	struct gbm_surface *surf;
	EGLSurface esurf;
	struct gbm_bo *shown;
	uint32_t shown_fb;
	int crtc_set;
	struct shm canvas;
	GLuint canvas_tex;
	uint32_t cw, ch, rotated;
	GLuint p_panel[2][8]; // the canvas's and the frame's programs, by variant (panel_program)
	struct shm frame;
	GLuint frame_tex;
	uint32_t fw, fh;
	// MM21 frames: the buffer, the textures of its Y and UV planes (as tiles, see "MM21"), the geometry
	// they were made for, the programs by variant, and the check's target
	struct shm mm, mmk, mm_out; // the present's frame, the check's own (a check must not take the present's slot), the check's out
	GLuint mm_ytex, mm_uvtex, p_mm21[8], mmc_tex, mmc_fbo;
	uint32_t mm_bw, mm_bh, mm_k, mm_th;
	// linear NV12 frames: the planes' textures, their size and filter, the programs by variant
	GLuint nv_ytex, nv_uvtex, p_nv12[16];
	uint32_t nv_w, nv_h;
	int nv_nearest;
	// the CRTC's color properties (0 when it has none), and whether either was ever set
	uint32_t ctm_prop, lut_prop, lut_size;
	int ctm_set, lut_set;
	struct shm color;
	// the lift's gain (OP_LIFT), and whether the last present was the canvas alone, which OP_LIFT
	// can draw again from its texture
	float gain;
	int canvas_shown;

	// the framebuffer's panel, where there is no DRM: the device (-1 on DRM), its pages mapped, a
	// line's bytes, how many pages and which is on show, and whether its bytes are B, G, R, A
	int fb;
	struct fb_var_screeninfo fb_var;
	uint8_t *fb_mem;
	size_t fb_size;
	uint32_t fb_line, fb_pages, fb_page;
	int fb_bgra, fb_test;
	// the picture the panel's pixels are drawn into, and the texture and framebuffer object it is
	// to GL; page_img when the GPU draws into its memory where it is, else it is read back
	struct shm page;
	EGLImageKHR page_img;
	GLuint page_tex, page_fbo;
	// the frame as an image the GPU reads where it is (nothing is uploaded), or none
	EGLImageKHR frame_img;
	// the color matrix (OP_COLOR), column by column as GL takes it, where the shaders apply it
	float ctm[9];
	int ctm_on;

	// the canvas texture holds a copy of the canvas (display_open empties it, canvas_take fills it)
	int canvas_has;
	// an add-on's look in hand (OP_FX_ADDON): its numbers as they were asked for, its program, its
	// rectangle and the texture slots it reads, when it was asked for, whether it is drawn again by
	// itself (fx_every), the numbers' buffer and the picture its samplers are given when it reads none
	struct shm ad_mem;
	struct addon_in ad_in;
	uint32_t ad_slot, ad_reads, ad_x0, ad_y0, ad_x1, ad_y1;
	double ad_t0;
	int ad_live;
	GLuint ad_dummy;
	struct addon_meter ad_meter[FX_PROGRAMS]; // a program's draws, by its slot (see "the meter ...")
	// surfaces (OP_FX_SURFACE), by their own slot: each one's numbers' buffer, those given for the next frame, those
	// of the frame in hand (and whether it is the canvas alone, and was just asked for), how many frames in a row each
	// was left out (what the next frame puts first) and how many of its redraws by itself since a request told, and
	// the clock of those that move (like fx_every: 0 is none)
	struct shm sf_mem[SURF_MAX];
	struct surface sf_pend[SURF_MAX], sf[SURF_MAX];
	int sf_npend, sf_n, sf_plain, sf_fresh, sf_ndraw;
	uint32_t sf_streak[SURF_MAX], sf_skips[SURF_MAX];
	double sf_every, sf_until;

	// effects: each program's source and its variants (by V_LIFT and V_TONE), the textures and their
	// pixels, the parameters' buffer, and the frame in hand: its program, its parameters as they were
	// when it was asked for, and the textures it reads
	char *fx_src[FX_PROGRAMS];
	int fx_pass[FX_PROGRAMS]; // a pass's program: its one variant is fx_prog[][0]
	GLuint fx_prog[FX_PROGRAMS][4];
	GLuint fx_fbo;
	struct shm fx_mem[FX_TEXTURES];
	GLuint fx_tex[FX_TEXTURES];
	uint32_t fx_w[FX_TEXTURES], fx_h[FX_TEXTURES];
	struct shm fx_params;
	float fx_p[FX_PARAMS * 4];
	uint32_t fx_slot, fx_n, fx_reads;
	// the passes asked for since the last present, and the frame's own, drawn again while it moves by
	// itself: when it was asked for (`since` counts from then), how often, and until when
	struct fx_pass {
		uint32_t slot, to, n, reads, x0, y0, x1, y1;
		float p[FX_PARAMS * 4];
	} fx_asked[FX_PASSES], fx_passes[FX_PASSES];
	int fx_nasked, fx_npasses;
	// the items asked for since the last present, and the frame's own, by set; each set's vertex buffer
	struct fx_items {
		uint32_t slot, n, reads, set, count;
		float p[FX_PARAMS * 4];
	} fx_iasked[FX_ITEMSETS], fx_items[FX_ITEMSETS];
	int fx_niasked, fx_nitems;
	GLuint fx_vbo[FX_ITEMSETS];
	uint32_t fx_vbo_count[FX_ITEMSETS]; // the items each vertex buffer holds now
	struct shm fx_imem[FX_ITEMSETS];
	double fx_t0, fx_every, fx_until;
	double fx_flip; // when the last frame of the effects was shown: what a frame that draws itself waits on

	// camera
	GLuint p_unpack, p_develop, p_yuyv, p_planar;
	struct shm raw, tables, out;
	GLuint raw_tex, tab_tex, smp_tex, rgb_tex, yuyv_tex, smp_fbo, rgb_fbo, yuyv_fbo;
	GLuint plane_tex[3], plane_fbo[3];
	uint32_t plw, plh; // the size the plane targets were made for
	// the dmabuf YUYV target, for its size
	struct gbm_bo *dma_bo;
	EGLImageKHR dma_img;
	GLuint dma_tex, dma_fbo;
	uint32_t dma_w, dma_h;
	uint32_t dw, dh, dbpl;
} g = { .drm = -1, .canvas.fd = -1, .frame.fd = -1, .mm.fd = -1, .mmk.fd = -1, .mm_out.fd = -1, .raw.fd = -1, .tables.fd = -1, .out.fd = -1,
	.color.fd = -1, .gain = 1, .fb = -1, .page.fd = -1, .fx_params.fd = -1, .ad_mem.fd = -1,
	.sf_mem = { { .fd = -1 }, { .fd = -1 }, { .fd = -1 } },
	.fx_mem = { { .fd = -1 }, { .fd = -1 }, { .fd = -1 }, { .fd = -1 }, { .fd = -1 }, { .fd = -1 }, { .fd = -1 }, { .fd = -1 }, { .fd = -1 }, { .fd = -1 } },
	.fx_imem = { { .fd = -1 }, { .fd = -1 }, { .fd = -1 }, { .fd = -1 } } };

static GLuint texture(void)
{
	GLuint t;
	glGenTextures(1, &t);
	glBindTexture(GL_TEXTURE_2D, t);
	glTexParameteri(GL_TEXTURE_2D, GL_TEXTURE_MIN_FILTER, GL_NEAREST);
	glTexParameteri(GL_TEXTURE_2D, GL_TEXTURE_MAG_FILTER, GL_NEAREST);
	glTexParameteri(GL_TEXTURE_2D, GL_TEXTURE_WRAP_S, GL_CLAMP_TO_EDGE);
	glTexParameteri(GL_TEXTURE_2D, GL_TEXTURE_WRAP_T, GL_CLAMP_TO_EDGE);
	return t;
}

// The panel's DRM device: the card with a connected connector. GBM on it is Mesa's kmsro, which
// renders on panfrost and allocates buffers the display can scan out.
static int open_card(void)
{
	char path[32];
	for (int i = 0; i < 8; i++) {
		snprintf(path, sizeof(path), "/dev/dri/card%d", i);
		int fd = open(path, O_RDWR | O_CLOEXEC);
		if (fd < 0)
			continue;
		drmModeRes *res = drmModeGetResources(fd);
		int found = 0;
		for (int c = 0; res && c < res->count_connectors && !found; c++) {
			drmModeConnector *conn = drmModeGetConnector(fd, res->connectors[c]);
			if (conn && conn->connection == DRM_MODE_CONNECTED && conn->count_modes > 0)
				found = 1;
			drmModeFreeConnector(conn);
		}
		drmModeFreeResources(res);
		if (found)
			return fd;
		close(fd);
	}
	return -ENODEV;
}

// panel_program is the program that draws the canvas (frame 0) or a video frame (1) onto the panel
// for what the frame needs now: the lift, the color matrix, and over, the canvas as controls over a
// frame. Each variant is compiled the first time it is asked for; 0 when it cannot be.
enum { V_LIFT = 1, V_TONE = 2, V_OVER = 4 };

static GLuint panel_program(int frame, int over)
{
	int v = (g.gain > 1 ? V_LIFT : 0) | (g.ctm_on ? V_TONE : 0) | (over && !frame ? V_OVER : 0);
	if (!g.p_panel[frame][v]) {
		char defines[64];
		snprintf(defines, sizeof(defines), "%s%s%s", v & V_LIFT ? "#define LIFT\n" : "",
			 v & V_TONE ? "#define TONE\n" : "", v & V_OVER ? "#define OVER\n" : "");
		g.p_panel[frame][v] = program(vs_quad, defines, frame ? fs_frame : fs_canvas);
	}
	return g.p_panel[frame][v];
}

static int fb_start(void);
static void clock_up(void);
static void clock_down(void);

static int gl_start(void)
{
	PFNEGLGETPLATFORMDISPLAYEXTPROC get = (void *)eglGetProcAddress("eglGetPlatformDisplayEXT");
	// A test's framebuffer is the panel wherever this runs: on a desk too, whose own screen is not
	// to be taken.
	g.drm = getenv("TECHO5_GPU_FB_TEST") ? -ENODEV : open_card();
	if (g.drm < 0 && !getenv("TECHO5_GPU_FB_TEST") && access("/dev/mali0", F_OK)) {
		// No DRM card and no kbase either: nothing to draw with, and the cores draw (a DRM board whose
		// card failed to probe stays on them rather than taking its fbdev emulation).
		say("no DRM card with a panel, and no Mali behind kbase");
		return -ENODEV;
	}
	if (g.drm < 0) {
		// No DRM: the framebuffer's panel, and GL with no window system under it.
		int err = fb_start();
		if (err) {
			say("no DRM card with a panel, and no framebuffer to draw one on");
			return err;
		}
		clock_up();
		g.dpy = get ? get(EGL_PLATFORM_SURFACELESS_MESA, EGL_DEFAULT_DISPLAY, NULL) : EGL_NO_DISPLAY;
	} else {
		g.gbm = gbm_create_device(g.drm);
		if (!g.gbm)
			return -ENODEV;
		g.dpy = get ? get(EGL_PLATFORM_GBM_KHR, g.gbm, NULL) : eglGetDisplay((EGLNativeDisplayType)g.gbm);
	}
	if (g.dpy == EGL_NO_DISPLAY || !eglInitialize(g.dpy, NULL, NULL))
		return -ENODEV;
	eglBindAPI(EGL_OPENGL_ES_API);
	EGLint attrs[] = { EGL_SURFACE_TYPE, g.fb >= 0 ? EGL_PBUFFER_BIT : EGL_WINDOW_BIT, EGL_RED_SIZE, 8, EGL_GREEN_SIZE, 8,
		EGL_BLUE_SIZE, 8, EGL_ALPHA_SIZE, 0, EGL_RENDERABLE_TYPE, EGL_OPENGL_ES2_BIT, EGL_NONE };
	EGLConfig cfgs[64];
	EGLint n = 0;
	eglChooseConfig(g.dpy, attrs, cfgs, 64, &n);
	// The config whose native visual is the scanout format; with no window system, where everything
	// is drawn into textures, any will do.
	for (int i = 0; i < n; i++) {
		EGLint id;
		eglGetConfigAttrib(g.dpy, cfgs[i], EGL_NATIVE_VISUAL_ID, &id);
		if (id == GBM_FORMAT_XRGB8888 || g.fb >= 0) {
			g.cfg = cfgs[i];
			break;
		}
	}
	if (!g.cfg)
		return -ENODEV;
	EGLint cattrs[] = { EGL_CONTEXT_CLIENT_VERSION, 2, EGL_NONE };
	g.ctx = eglCreateContext(g.dpy, g.cfg, EGL_NO_CONTEXT, cattrs);
	if (g.ctx == EGL_NO_CONTEXT || !eglMakeCurrent(g.dpy, EGL_NO_SURFACE, EGL_NO_SURFACE, g.ctx))
		return -ENODEV;
	create_image = (void *)eglGetProcAddress("eglCreateImageKHR");
	destroy_image = (void *)eglGetProcAddress("eglDestroyImageKHR");
	image_texture = (void *)eglGetProcAddress("glEGLImageTargetTexture2DOES");
	glPixelStorei(GL_UNPACK_ALIGNMENT, 1);
	glPixelStorei(GL_PACK_ALIGNMENT, 1);
	g.p_unpack = program(vs_quad, "", fs_unpack);
	g.p_develop = program(vs_quad, "", fs_develop);
	g.p_yuyv = program(vs_quad, "", fs_yuyv);
	g.p_planar = program(vs_quad, "", fs_planar);
	if (!panel_program(0, 0) || !panel_program(1, 0) || !g.p_unpack || !g.p_develop || !g.p_yuyv || !g.p_planar)
		return -EINVAL;
	// The lift's variants now, not at its first step: a step has half a second (echod's liftWait), and a
	// compile on a cold shader cache on the T720 can take a good part of that. A failure here is left to
	// panel_program, which tries again when a frame asks.
	g.p_panel[0][V_LIFT] = program(vs_quad, "#define LIFT\n", fs_canvas);
	g.p_panel[0][V_LIFT | V_TONE] = program(vs_quad, "#define LIFT\n#define TONE\n", fs_canvas);
	snprintf(g.gpu, sizeof(g.gpu), "%s", (const char *)glGetString(GL_RENDERER));
	return 0;
}

// ---- the screen ----

static void flip_done(int fd, unsigned int seq, unsigned int s, unsigned int us, void *data)
{
	*(int *)data = 0;
}

static uint32_t bo_fb(struct gbm_bo *bo)
{
	uint32_t *fb = gbm_bo_get_user_data(bo);
	if (fb)
		return *fb;
	fb = malloc(sizeof(*fb));
	if (!fb)
		return 0;
	uint32_t handles[4] = { gbm_bo_get_handle(bo).u32 }, pitches[4] = { gbm_bo_get_stride(bo) }, offsets[4] = { 0 };
	if (drmModeAddFB2(g.drm, gbm_bo_get_width(bo), gbm_bo_get_height(bo), GBM_FORMAT_XRGB8888,
			  handles, pitches, offsets, fb, 0)) {
		free(fb);
		return 0;
	}
	gbm_bo_set_user_data(bo, fb, NULL);
	return *fb;
}

static void color_props(void);
static int set_color(uint32_t flags, const struct color *c);

// kms_open finds the panel's connector, CRTC and mode, and makes the window the panel is drawn in.
static int kms_open(void)
{
	drmModeRes *res = drmModeGetResources(g.drm);
	if (!res)
		return -ENODEV;
	drmModeConnector *conn = NULL;
	for (int c = 0; c < res->count_connectors; c++) {
		conn = drmModeGetConnector(g.drm, res->connectors[c]);
		if (conn && conn->connection == DRM_MODE_CONNECTED && conn->count_modes)
			break;
		drmModeFreeConnector(conn);
		conn = NULL;
	}
	if (!conn) {
		drmModeFreeResources(res);
		return -ENODEV;
	}
	drmModeEncoder *enc = conn->encoder_id ? drmModeGetEncoder(g.drm, conn->encoder_id) : NULL;
	uint32_t crtc = enc && enc->crtc_id ? enc->crtc_id : res->count_crtcs > 0 ? res->crtcs[0] : 0;
	drmModeFreeEncoder(enc);
	if (!crtc) {
		drmModeFreeConnector(conn);
		drmModeFreeResources(res);
		return -ENODEV;
	}
	g.mode = conn->modes[0];
	for (int m = 0; m < conn->count_modes; m++)
		if (conn->modes[m].type & DRM_MODE_TYPE_PREFERRED)
			g.mode = conn->modes[m];
	g.conn = conn->connector_id;
	g.crtc = crtc;
	drmModeFreeConnector(conn);
	drmModeFreeResources(res);
	g.surf = gbm_surface_create(g.gbm, g.mode.hdisplay, g.mode.vdisplay, GBM_FORMAT_XRGB8888,
				    GBM_BO_USE_SCANOUT | GBM_BO_USE_RENDERING);
	if (!g.surf)
		return -ENOMEM;
	g.esurf = eglCreateWindowSurface(g.dpy, g.cfg, (EGLNativeWindowType)g.surf, NULL);
	if (g.esurf == EGL_NO_SURFACE) {
		gbm_surface_destroy(g.surf);
		g.surf = NULL;
		return -ENOMEM;
	}
	g.pw = g.mode.hdisplay, g.ph = g.mode.vdisplay;
	return 0;
}

static int fb_open(void);
static int panel(void);
static int target(GLuint *tex, GLuint *fbo, uint32_t w, uint32_t h);
static EGLImageKHR image_of(int fd, uint32_t w, uint32_t h, int bgra);

// The canvas is drawn from a copy taken at each present, its texture's own storage, never from echod's
// memory where it is, on the framebuffer's panel either. echod goes on drawing the next frame while
// this one is on its way to the panel (an early present), and the lift draws the last one again from
// the copy. And the kernel driver there (kbase) ends a job by dropping whatever the processor has
// written, and not yet let out of its caches, to memory it lent the GPU for the job: strokes echod
// made meanwhile would be lost from the canvas itself. A copy into a buffer of this process's own for
// the GPU to read in place was tried and is no quicker than the upload (2.3 ms against 2.1 for the
// Show 5's canvas).
static void canvas_take(void)
{
	glBindTexture(GL_TEXTURE_2D, g.canvas_tex);
	glTexSubImage2D(GL_TEXTURE_2D, 0, 0, 0, g.cw, g.ch, GL_RGBA, GL_UNSIGNED_BYTE, g.canvas.p);
	g.canvas_has = 1;
}

static int display_open(struct req *r, int *fd, struct rep *out)
{
	uint32_t w = r->a[0], h = r->a[1];
	if (!side_ok(w) || !side_ok(h))
		return -EINVAL;
	int err = shm_take(&g.canvas, fd, (uint64_t)w * h * 4);
	if (err)
		return err;
	if (!g.open) {
		if ((err = g.fb >= 0 ? fb_open() : kms_open()))
			return err;
		g.canvas_tex = texture();
		g.open = 1;
		if (g.fb < 0) {
			color_props();
			if (g.ctm_set || g.lut_set)
				set_color(0, NULL);
		}
	}
	g.cw = w, g.ch = h, g.rotated = r->a[2] & 1;
	if ((err = panel()))
		return err;
	if (g.fb >= 0 && !g.fb_test) {
		// echod may have shown pages of its own since this last did.
		struct fb_var_screeninfo v;
		if (!ioctl(g.fb, FBIOGET_VSCREENINFO, &v))
			g.fb_page = v.yoffset / g.ph < g.fb_pages ? v.yoffset / g.ph : 0;
	}
	glBindTexture(GL_TEXTURE_2D, g.canvas_tex);
	glTexImage2D(GL_TEXTURE_2D, 0, GL_RGBA, g.cw, g.ch, 0, GL_RGBA, GL_UNSIGNED_BYTE, NULL);
	g.canvas_shown = 0;
	g.canvas_has = 0;
	// What was given for a frame of the canvas before is not for this one's.
	memset(g.sf_pend, 0, sizeof(g.sf_pend)), memset(g.sf, 0, sizeof(g.sf));
	g.sf_npend = g.sf_n = g.sf_plain = g.sf_fresh = 0;
	g.sf_every = 0;
	out->a[0] = g.pw, out->a[1] = g.ph, out->a[2] = g.fb >= 0 ? 60 : g.mode.vrefresh;
	return 0;
}

// vblank_running is whether the CRTC's vblank counter moves: three frames' time and more at 60 Hz.
// A driver without the sequence ioctl is taken at its word.
static int vblank_running(void)
{
	uint64_t a, b, ns;
	if (drmCrtcGetSequence(g.drm, g.crtc, &a, &ns))
		return 1;
	usleep(60000);
	if (drmCrtcGetSequence(g.drm, g.crtc, &b, &ns))
		return 1;
	return b != a;
}

// show swaps the drawn buffer onto the panel: the first time with a mode set, after that with a page
// flip, waiting for it so the caller is paced by the panel and the buffer it frees is truly free.
static int fb_show(void);

static int show(void)
{
	if (g.fb >= 0)
		return fb_show();
	if (!eglSwapBuffers(g.dpy, g.esurf))
		return -EIO;
	struct gbm_bo *bo = gbm_surface_lock_front_buffer(g.surf);
	if (!bo)
		return -EIO;
	uint32_t fb = bo_fb(bo);
	if (!fb) {
		gbm_surface_release_buffer(g.surf, bo);
		return -EIO;
	}
	int err;
	if (!g.crtc_set) {
		err = drmModeSetCrtc(g.drm, g.crtc, fb, 0, 0, &g.conn, 1, &g.mode) ? -errno : 0;
		// Said, for the log: a pipeline that never starts (the Show 5's DSI could stall at the first
		// enable after the bootloader's handover, before patches/0016) shows here first. Turning the
		// CRTC off and on does not bring it back, so nothing more is tried.
		if (!err && !vblank_running())
			say("no vblank after the first modeset: the display pipeline has not started");
		g.crtc_set = !err;
	} else {
		static int pending; // static: a flip's event can come after this frame has given up on it
		drmEventContext ev = { .version = 2, .page_flip_handler = flip_done };
		pending = 1;
		err = drmModePageFlip(g.drm, g.crtc, fb, DRM_MODE_PAGE_FLIP_EVENT, &pending) ? -errno : 0;
		while (!err && pending) {
			struct pollfd p = { .fd = g.drm, .events = POLLIN };
			if (poll(&p, 1, 200) <= 0)
				break;
			drmHandleEvent(g.drm, &ev);
		}
	}
	if (g.shown)
		gbm_surface_release_buffer(g.surf, g.shown);
	g.shown = bo;
	return err;
}

// panel makes the panel's pixels what is drawn on next: the window on DRM, else the page's picture.
static int panel(void)
{
	if (g.fb >= 0) {
		if (!eglMakeCurrent(g.dpy, EGL_NO_SURFACE, EGL_NO_SURFACE, g.ctx))
			return -EIO;
		glBindFramebuffer(GL_FRAMEBUFFER, g.page_fbo);
	} else {
		if (!eglMakeCurrent(g.dpy, g.esurf, g.esurf, g.ctx))
			return -EIO;
		glBindFramebuffer(GL_FRAMEBUFFER, 0);
	}
	glViewport(0, 0, g.pw, g.ph);
	glDisable(GL_BLEND);
	return 0;
}

// panel_uniforms gives prog, one of the two that draw the panel's pixels, what both take.
// A variant has only the uniforms it uses; the others' locations are -1, which GL ignores.
static void panel_uniforms(GLuint prog)
{
	glUniform1f(glGetUniformLocation(prog, "panelw"), g.pw);
	glUniform1f(glGetUniformLocation(prog, "panelh"), g.ph);
	glUniform1f(glGetUniformLocation(prog, "gain"), g.gain);
	glUniform1f(glGetUniformLocation(prog, "flip"), g.fb >= 0);
	glUniformMatrix3fv(glGetUniformLocation(prog, "ctm"), 1, GL_FALSE, g.ctm);
}

// draw_canvas draws the canvas onto the panel: all of it, or, with over, its rectangle x0, y0 to x1, y1
// with its alpha, for the blend over a frame. False if the program could not be made.
static int draw_canvas(int over, float x0, float y0, float x1, float y1)
{
	GLuint prog = panel_program(0, over);
	if (!prog)
		return 0;
	glUseProgram(prog);
	glActiveTexture(GL_TEXTURE0);
	glBindTexture(GL_TEXTURE_2D, g.canvas_tex);
	glUniform1i(glGetUniformLocation(prog, "canvas"), 0);
	glUniform2f(glGetUniformLocation(prog, "csize"), g.cw, g.ch);
	glUniform1f(glGetUniformLocation(prog, "rotated"), g.rotated);
	glUniform4f(glGetUniformLocation(prog, "clip"), x0, y0, x1, y1);
	panel_uniforms(prog);
	quad();
	return 1;
}

// brightest is the highest red, green or blue value of n RGBA pixels: what the lift may raise to 255.
// 0.6 ms for the Show 8's 1280x800 canvas and about 0.9 ms for the Show 5's 960x480, read at about
// the memory's speed; only while the lift is on.
static unsigned brightest(const uint8_t *p, size_t n)
{
	size_t i = 0, bytes = n * 4;
	unsigned top = 0;
#if defined(__aarch64__) || defined(__ARM_NEON)
	static const uint8_t rgb[16] = { 255, 255, 255, 0, 255, 255, 255, 0, 255, 255, 255, 0, 255, 255, 255, 0 };
	uint8x16_t m0 = vdupq_n_u8(0), m1 = m0, m2 = m0, m3 = m0;
	for (; i + 64 <= bytes; i += 64) {
		m0 = vmaxq_u8(m0, vld1q_u8(p + i));
		m1 = vmaxq_u8(m1, vld1q_u8(p + i + 16));
		m2 = vmaxq_u8(m2, vld1q_u8(p + i + 32));
		m3 = vmaxq_u8(m3, vld1q_u8(p + i + 48));
	}
	m0 = vandq_u8(vmaxq_u8(vmaxq_u8(m0, m1), vmaxq_u8(m2, m3)), vld1q_u8(rgb));
#if defined(__aarch64__)
	top = vmaxvq_u8(m0);
#else
	uint8_t each[16]; // 32-bit NEON has no maximum across a vector
	vst1q_u8(each, m0);
	for (int k = 0; k < 16; k++)
		if (each[k] > top)
			top = each[k];
#endif
#endif
	for (; i < bytes; i++)
		if (i % 4 != 3 && p[i] > top)
			top = p[i];
	return top;
}

// later is what a request already answered still has to do (an early present's drawing), run before
// the next request is read.
static int (*later)(void);

// redraw draws the canvas last presented again, from its texture, with the gain as it is now.
static int redraw(void)
{
	if (!g.open || !g.canvas_shown)
		return -EAGAIN;
	if (panel())
		return -EIO;
	if (!draw_canvas(0, 0, 0, g.cw, g.ch))
		return -EINVAL;
	return show();
}

static int lift(struct req *r)
{
	uint32_t q = r->a[0];
	if (q > 4 * 65536)
		return -EINVAL;
	g.gain = q > 65536 ? q / 65536.0f : 1.0f;
	return (r->a[1] & 1) ? redraw() : 0;
}

static int sf_present(struct rep *out);

static int present(struct req *r, struct rep *out)
{
	if (!g.open)
		return -ENODEV;
	if (panel())
		return -EIO;
	if (r->a[0] & 1)
		out->a[0] = brightest(g.canvas.p, (size_t)g.cw * g.ch) + 1;
	g.canvas_shown = 1;
	canvas_take();
	// Surfaces given for this frame (OP_FX_SURFACE) are drawn over it, and it is answered once they are (the
	// reply says how they went); with none, the frame is as it always was.
	if (g.sf_npend)
		return sf_present(out);
	g.sf_n = g.sf_plain = 0;
	if (g.fb >= 0 && (r->a[0] & 3) == 2) {
		later = redraw;
		return 0;
	}
	if (!draw_canvas(0, 0, 0, g.cw, g.ch))
		return -EINVAL;
	return show();
}

static int present_frame(struct req *r, int *fd)
{
	if (!g.open)
		return -ENODEV;
	uint32_t w = r->a[0], h = r->a[1];
	if (!side_ok(w) || !side_ok(h))
		return -EINVAL;
	int had = g.frame.fd;
	int err = shm_take(&g.frame, fd, (uint64_t)w * h * 4);
	if (err)
		return err;
	if (panel())
		return -EIO;
	// The frame where it is, as the canvas is, when its buffer or size is new; else uploaded.
	if (g.frame.fd != had || w != g.fw || h != g.fh) {
		if (g.frame_tex)
			glDeleteTextures(1, &g.frame_tex);
		g.frame_tex = texture();
		if (g.frame_img != EGL_NO_IMAGE_KHR)
			destroy_image(g.dpy, g.frame_img);
		g.frame_img = g.fb >= 0 ? image_of(g.frame.fd, w, h, 0) : EGL_NO_IMAGE_KHR;
		if (g.frame_img != EGL_NO_IMAGE_KHR) {
			image_texture(GL_TEXTURE_2D, g.frame_img);
			if (glGetError() != GL_NO_ERROR) {
				destroy_image(g.dpy, g.frame_img);
				g.frame_img = EGL_NO_IMAGE_KHR;
			}
		}
		if (g.frame_img == EGL_NO_IMAGE_KHR)
			glTexImage2D(GL_TEXTURE_2D, 0, GL_RGBA, w, h, 0, GL_RGBA, GL_UNSIGNED_BYTE, NULL);
		g.fw = w, g.fh = h;
	}
	glBindTexture(GL_TEXTURE_2D, g.frame_tex);
	if (g.frame_img == EGL_NO_IMAGE_KHR)
		glTexSubImage2D(GL_TEXTURE_2D, 0, 0, 0, w, h, GL_RGBA, GL_UNSIGNED_BYTE, g.frame.p);
	GLuint prog = panel_program(1, 0);
	if (!prog)
		return -EINVAL;
	glUseProgram(prog);
	glUniform1i(glGetUniformLocation(prog, "frame"), 0);
	glUniform1f(glGetUniformLocation(prog, "bgra"), r->a[6] & 1);
	panel_uniforms(prog);
	g.canvas_shown = 0;
	quad();
	if (r->a[4] > r->a[2] && r->a[5] > r->a[3]) {
		// The controls: the canvas's rectangle, premultiplied, over the frame.
		canvas_take();
		glEnable(GL_BLEND);
		glBlendFunc(GL_ONE, GL_ONE_MINUS_SRC_ALPHA);
		int drawn = draw_canvas(1, r->a[2], r->a[3], r->a[4], r->a[5]);
		glDisable(GL_BLEND);
		if (!drawn)
			return -EINVAL;
	}
	return show();
}


// ---- MM21 ----
//
// The decoder's frame is MM21: the Y plane is a raster of tiles 16 bytes wide and 32 rows tall (512 bytes,
// a tile's rows one after the other), laid out row by row across the buffer; the UV plane follows at
// buf w * buf h, NV12 (Cb, Cr) in tiles 16 bytes wide and 16 rows tall (256 bytes, 8 chroma pixels
// across), the same number of tiles as the Y plane, in the same order.
//
// Uploaded as it is, the planes' bytes are one run of nt tiles, nt = (buf w / 16) * (buf h / 32). Cut
// into rows of k tiles that run is a texture of k * 512 texels by ceil(nt / k) rows for Y
// (GL_LUMINANCE), k * 128 by the same rows for UV (GL_LUMINANCE_ALPHA, a texel being Cb, Cr): texel
// (x, row) holds the byte at (row * k * 512 + x), so the upload is a plain copy of rows, no
// rearranging, and k is the least power of two that keeps the rows within GL_MAX_TEXTURE_SIZE (1 for
// 1080p when the limit is 4096: 120 * 34 = 4080 rows of 512).
//
// The shader finds the byte of luma pixel (px, py) as
//	t   = floor(py / 32) * tpr + floor(px / 16)	tile number, tpr = buf w / 16 tiles a row
//	row = floor(t / k), tk = t - k * row		its texture row, its place in the row
//	x   = tk * 512 + (py mod 32) * 16 + (px mod 16)
// and a chroma pixel (cx, cy) as
//	t   = floor(cy / 16) * tpr + floor(cx / 8), x = tk * 128 + (cy mod 16) * 8 + (cx mod 8).
// Exact on a highp float (24-bit mantissa, as the T720's fragment unit has): every value above is an
// integer under 2^17 (tile numbers under 2^13, x under 2^13 times k), the divisions are by powers of two,
// so floor() of them is exact, and k is a power of two too. The sample's coordinate is
// (x + 0.5) / width, (row + 0.5) / rows: half a texel from any edge, where an error of 1e-7 of a texel
// is nothing next to the half a texel nearest sampling has to spare.
// Not a texture's size but the GPU's own fixed-point sampling of it is what could be off, by 1/256 of a
// texel on a Mali, far under the half.
static const char *fs_mm21 =
	"precision highp float;\n"
	"varying highp vec2 uv;\n"
	"uniform sampler2D ytex, uvtex;\n"
	"uniform float panelw, panelh, rotated;\n"
	"uniform vec4 dst;\n"		// the destination's x0, y0, x1, y1 in canvas pixels
	"uniform vec4 crop;\n"		// the crop's x, y, w, h in source pixels
	"uniform vec2 scale;\n"	// source pixels a canvas pixel
	"uniform vec4 geo;\n"		// tiles a row, tiles a texture row (k), Y texture width, rows
	"uniform vec4 csc;\n"		// luma's multiplier and offset, chroma's multiplier and offset
	"uniform vec4 coef;\n"		// Cr into R, Cb into G, Cr into G, Cb into B
	LIFT_GLSL
	TONE_GLSL
	"vec2 tile(vec2 q, vec2 size) {\n"	// q the pixel, size the tile's: the tile's x in the texture, row
	"  vec2 t = floor(q / size);\n"
	"  float n = t.y * geo.x + t.x;\n"
	"  float row = floor(n / geo.y);\n"
	"  return vec2(n - geo.y * row, row);\n"
	"}\n"
	"float ys(vec2 q) {\n"
	"  vec2 t = tile(q, vec2(16.0, 32.0));\n"
	"  vec2 r = q - floor(q / vec2(16.0, 32.0)) * vec2(16.0, 32.0);\n"
	"  float x = t.x * 512.0 + r.y * 16.0 + r.x;\n"
	"  return texture2D(ytex, vec2((x + 0.5) / geo.z, (t.y + 0.5) / geo.w)).r;\n"
	"}\n"
	"vec2 cs(vec2 q) {\n"
	"  vec2 t = tile(q, vec2(8.0, 16.0));\n"
	"  vec2 r = q - floor(q / vec2(8.0, 16.0)) * vec2(8.0, 16.0);\n"
	"  float x = t.x * 128.0 + r.y * 8.0 + r.x;\n"
	"  return texture2D(uvtex, vec2((x + 0.5) / (geo.z * 0.25), (t.y + 0.5) / geo.w)).ra;\n"
	"}\n"
	"void main() {\n"
	"  vec2 p = vec2(uv.x * panelw, (1.0 - uv.y) * panelh);\n"
	"  vec2 c = rotated > 0.5 ? vec2(p.y, panelw - p.x) : p;\n"
	"  if (c.x < dst.x || c.y < dst.y || c.x >= dst.z || c.y >= dst.w) {\n"
	"    gl_FragColor = vec4(0.0, 0.0, 0.0, 1.0);\n"
	"    return;\n"
	"  }\n"
	"  vec2 s = crop.xy + (c - dst.xy) * scale;\n"
	"  vec2 lo = crop.xy, hi = crop.xy + crop.zw - 1.0;\n"
	"  vec2 clo = floor(lo * 0.5), chi = floor(hi * 0.5);\n"
	"#ifdef NEAREST\n"
	"  float y = ys(clamp(floor(s), lo, hi));\n"
	"  vec2 k = cs(clamp(floor(s * 0.5), clo, chi));\n"
	"#else\n"
	"  vec2 u = s - 0.5, i = floor(u), f = u - i;\n"
	"  vec2 a = clamp(i, lo, hi), b = clamp(i + 1.0, lo, hi);\n"
	"  float y = mix(mix(ys(a), ys(vec2(b.x, a.y)), f.x), mix(ys(vec2(a.x, b.y)), ys(b), f.x), f.y);\n"
	"  vec2 cu = s * 0.5 - 0.5, ci = floor(cu), cf = cu - ci;\n"
	"  vec2 ca = clamp(ci, clo, chi), cb = clamp(ci + 1.0, clo, chi);\n"
	"  vec2 k = mix(mix(cs(ca), cs(vec2(cb.x, ca.y)), cf.x), mix(cs(vec2(ca.x, cb.y)), cs(cb), cf.x), cf.y);\n"
	"#endif\n"
	"  float l = y * csc.x + csc.y;\n"
	"  float cb2 = k.x * csc.z + csc.w, cr2 = k.y * csc.z + csc.w;\n"
	"  vec3 v = clamp(vec3(l + coef.x * cr2, l + coef.y * cb2 + coef.z * cr2, l + coef.w * cb2), 0.0, 1.0);\n"
	"#ifdef LIFT\n"
	"  v = lift(v, p);\n"
	"#endif\n"
	"#ifdef TONE\n"
	"  v = tone(v);\n"
	"#endif\n"
	"  gl_FragColor = vec4(v, 1.0);\n"
	"}\n";

enum { MM_709 = 1, MM_FULL = 2, MM_NEAREST = 4 };

struct mm21 {
	uint32_t bw, bh, cx, cy, cw, ch, flags;
	int nv12; // linear NV12 (bw x bh, even), not MM21
	const uint8_t *src; // the frame's bytes
};

// mm21_args reads the geometry common to both ops from a[0..2], and checks it.
static int mm21_args(const uint32_t *a, struct mm21 *m, int nv12)
{
	m->nv12 = nv12;
	m->bw = a[0] & 0xffff, m->bh = (a[0] >> 16) & 0x3fff;
	m->cx = a[1] & 0xffff, m->cy = (a[1] >> 16) & 0x7fff;
	m->cw = a[2] & 0xffff, m->ch = a[2] >> 16;
	if (!side_ok(m->bw) || !side_ok(m->bh) || (nv12 ? (m->bw | m->bh) % 2 : (m->bw % 16 || m->bh % 32)) || !m->cw || !m->ch ||
	    m->cx + m->cw > m->bw || m->cy + m->ch > m->bh)
		return -EINVAL;
	return 0;
}

static GLuint nv12_program(int v);
static int nv12_clamp_needed(const struct mm21 *m);
static int nv12_load(const struct mm21 *m);
static void nv12_draw(GLuint prog, const struct mm21 *m, const float *dst);

// mm21_load puts the frame in g.mm on the GPU: new textures when the buffer's size is new, then the
// planes' rows. Needs the GL context.
static int mm21_load(const struct mm21 *m)
{
	if (m->nv12)
		return nv12_load(m);
	uint32_t nt = m->bw / 16 * (m->bh / 32);
	if (m->bw != g.mm_bw || m->bh != g.mm_bh) {
		GLint max = 0;
		glGetIntegerv(GL_MAX_TEXTURE_SIZE, &max);
		if (getenv("TECHO5_GPU_MM21_MAXTEX")) // a test's smaller limit, to take the paths a small GPU takes
			max = atoi(getenv("TECHO5_GPU_MM21_MAXTEX"));
		uint32_t k = 1;
		g.mm_bw = 0; // not valid until both textures are made
		while ((nt + k - 1) / k > (uint32_t)max)
			k *= 2;
		if (k * 512 > (uint32_t)max)
			return -EINVAL;
		uint32_t th = (nt + k - 1) / k;
		if (!g.mm_ytex) {
			g.mm_ytex = texture();
			g.mm_uvtex = texture();
		}
		glGetError(); // anything left from before is not this frame's
		glActiveTexture(GL_TEXTURE0);
		glBindTexture(GL_TEXTURE_2D, g.mm_ytex);
		glTexImage2D(GL_TEXTURE_2D, 0, GL_LUMINANCE, k * 512, th, 0, GL_LUMINANCE, GL_UNSIGNED_BYTE, NULL);
		glBindTexture(GL_TEXTURE_2D, g.mm_uvtex);
		glTexImage2D(GL_TEXTURE_2D, 0, GL_LUMINANCE_ALPHA, k * 128, th, 0, GL_LUMINANCE_ALPHA, GL_UNSIGNED_BYTE, NULL);
		if (glGetError() != GL_NO_ERROR)
			return -ENOMEM;
		g.mm_bw = m->bw, g.mm_bh = m->bh, g.mm_k = k, g.mm_th = th;
	}
	glGetError();
	uint32_t k = g.mm_k, full = nt / k, rest = nt % k;
	const uint8_t *y = m->src, *uvp = y + (size_t)m->bw * m->bh;
	glActiveTexture(GL_TEXTURE0);
	glBindTexture(GL_TEXTURE_2D, g.mm_ytex);
	if (full)
		glTexSubImage2D(GL_TEXTURE_2D, 0, 0, 0, k * 512, full, GL_LUMINANCE, GL_UNSIGNED_BYTE, y);
	if (rest)
		glTexSubImage2D(GL_TEXTURE_2D, 0, 0, full, rest * 512, 1, GL_LUMINANCE, GL_UNSIGNED_BYTE,
				y + (size_t)full * k * 512);
	glBindTexture(GL_TEXTURE_2D, g.mm_uvtex);
	if (full)
		glTexSubImage2D(GL_TEXTURE_2D, 0, 0, 0, k * 128, full, GL_LUMINANCE_ALPHA, GL_UNSIGNED_BYTE, uvp);
	if (rest)
		glTexSubImage2D(GL_TEXTURE_2D, 0, 0, full, rest * 128, 1, GL_LUMINANCE_ALPHA, GL_UNSIGNED_BYTE,
				uvp + (size_t)full * k * 256);
	return glGetError() == GL_NO_ERROR ? 0 : -EIO;
}

// mm21_program is the shader for a variant: V_LIFT and V_TONE as the panel's, 4 for nearest sampling.
static GLuint mm21_program(const struct mm21 *m, int v)
{
	if (m->nv12)
		return nv12_program((v & 3) | (nv12_clamp_needed(m) ? 8 : 0));
	if (!g.p_mm21[v]) {
		char defines[64];
		snprintf(defines, sizeof(defines), "%s%s%s", v & V_LIFT ? "#define LIFT\n" : "",
			 v & V_TONE ? "#define TONE\n" : "", v & 4 ? "#define NEAREST\n" : "");
		g.p_mm21[v] = program(vs_quad, defines, fs_mm21);
	}
	return g.p_mm21[v];
}

// mm21_draw sets prog's uniforms for the frame m drawn into dst (x0, y0, x1, y1, in canvas pixels) and
// draws a quad. The panel's own uniforms (panel_uniforms) are the caller's.
static void mm21_draw(GLuint prog, const struct mm21 *m, const float *dst)
{
	if (m->nv12) {
		nv12_draw(prog, m, dst);
		return;
	}
	int full = m->flags & MM_FULL;
	// BT.709 and BT.601 (Kr, Kb): R = Y + 2(1-Kr) Cr, B = Y + 2(1-Kb) Cb, G = Y - (2 Kb(1-Kb)/Kg) Cb - (2 Kr(1-Kr)/Kg) Cr.
	static const float c709[4] = { 1.5748f, -0.187324f, -0.468124f, 1.8556f };
	static const float c601[4] = { 1.402f, -0.344136f, -0.714136f, 1.772f };
	const float *cf = m->flags & MM_709 ? c709 : c601;
	glUseProgram(prog);
	glActiveTexture(GL_TEXTURE0);
	glBindTexture(GL_TEXTURE_2D, g.mm_ytex);
	glActiveTexture(GL_TEXTURE1);
	glBindTexture(GL_TEXTURE_2D, g.mm_uvtex);
	glUniform1i(glGetUniformLocation(prog, "ytex"), 0);
	glUniform1i(glGetUniformLocation(prog, "uvtex"), 1);
	glUniform4f(glGetUniformLocation(prog, "dst"), dst[0], dst[1], dst[2], dst[3]);
	glUniform4f(glGetUniformLocation(prog, "crop"), m->cx, m->cy, m->cw, m->ch);
	glUniform2f(glGetUniformLocation(prog, "scale"), m->cw / (dst[2] - dst[0]), m->ch / (dst[3] - dst[1]));
	glUniform4f(glGetUniformLocation(prog, "geo"), m->bw / 16, g.mm_k, g.mm_k * 512, g.mm_th);
	if (full)
		glUniform4f(glGetUniformLocation(prog, "csc"), 1, 0, 1, -128.0f / 255);
	else
		glUniform4f(glGetUniformLocation(prog, "csc"), 255.0f / 219, -16.0f / 219, 255.0f / 224, -128.0f / 224);
	glUniform4f(glGetUniformLocation(prog, "coef"), cf[0], cf[1], cf[2], cf[3]);
	glActiveTexture(GL_TEXTURE0);
	quad();
}

// ---- linear NV12 ----
//
// The CPU de-tiled the frame while it copied it (tools/vdec's mm21_to_nv12_fast), so the GPU takes it as it
// takes any picture: Y a GL_LUMINANCE texture w x h, UV a GL_LUMINANCE_ALPHA one w/2 x h/2 (a texel Cb,
// Cr), read with the texture unit's own linear filtering: one fetch each, no address work. A chroma
// texel's middle is the middle of its 2x2 luma pixels, so the luma position s / size is the chroma's too.
// The picture is clamped half a pixel inside the crop, so a filter never reads past it.
static const char *fs_nv12 =
	"precision highp float;\n"
	"varying highp vec2 uv;\n"
	"uniform sampler2D ytex, uvtex;\n"
	"uniform float panelw, panelh, rotated;\n"
	"uniform vec4 dst;\n"
	"uniform vec4 crop;\n"
	"uniform vec2 scale;\n"
	"uniform vec2 size;\n"		// the frame's w, h
	"uniform vec4 ylim, climit;\n"	// CLAMP: luma's and chroma's lowest and highest coordinate, in their texels
	"uniform vec4 isz;\n"		// 1 / luma size, 1 / chroma size
	"uniform vec4 csc;\n"
	"uniform vec4 coef;\n"
	LIFT_GLSL
	TONE_GLSL
	"void main() {\n"
	"  vec2 p = vec2(uv.x * panelw, (1.0 - uv.y) * panelh);\n"
	"  vec2 c = rotated > 0.5 ? vec2(p.y, panelw - p.x) : p;\n"
	"  if (c.x < dst.x || c.y < dst.y || c.x >= dst.z || c.y >= dst.w) {\n"
	"    gl_FragColor = vec4(0.0, 0.0, 0.0, 1.0);\n"
	"    return;\n"
	"  }\n"
	"  vec2 s0 = crop.xy + (c - dst.xy) * scale;\n"
	"#ifdef CLAMP\n"
	"  vec2 s = clamp(s0, ylim.xy, ylim.zw) * isz.xy;\n"
	// Chroma is half the resolution: its own clamp, to the centers of the first and last chroma texels of the crop,
	// or a bilinear read at the edge would blend in the texel past it (padding, or rows not uploaded).
	"  vec2 cs = clamp(s0 * 0.5, climit.xy, climit.zw) * isz.zw;\n"
	"#else\n"
	// The crop is the whole texture: the sampler's own clamp to the edge is exact there.
	"  vec2 s = s0 * isz.xy;\n"
	"  vec2 cs = s;\n"
	"#endif\n"
	"  float l = texture2D(ytex, s).r * csc.x + csc.y;\n"
	"  vec2 k = texture2D(uvtex, cs).ra * csc.z + csc.w;\n"
	"  vec3 v = clamp(vec3(l + coef.x * k.y, l + coef.y * k.x + coef.z * k.y, l + coef.w * k.x), 0.0, 1.0);\n"
	"#ifdef LIFT\n"
	"  v = lift(v, p);\n"
	"#endif\n"
	"#ifdef TONE\n"
	"  v = tone(v);\n"
	"#endif\n"
	"  gl_FragColor = vec4(v, 1.0);\n"
	"}\n";

// The clamp to the crop is needed only when the crop is less than the whole texture: a frame de-tiled to its crop
// (what echod sends) needs none, and the clamp costs ~1.3 ms a draw on the T720.
static int nv12_clamp_needed(const struct mm21 *m)
{
	return m->cx || m->cy || m->cw != m->bw || m->ch != m->bh;
}

static GLuint nv12_program(int v)
{
	if (!g.p_nv12[v]) {
		char defines[80];
		snprintf(defines, sizeof(defines), "%s%s%s", v & V_LIFT ? "#define LIFT\n" : "", v & V_TONE ? "#define TONE\n" : "",
			 v & 8 ? "#define CLAMP\n" : "");
		g.p_nv12[v] = program(vs_quad, defines, fs_nv12);
	}
	return g.p_nv12[v];
}

// nv12_load puts the crop's rows of the frame in g.mm on the GPU: textures made once per size, a size
// change the only time they are allocated, and only the rows the crop shows sent. TECHO5_GPU_UPLOAD=image
// sends them with glTexImage2D instead (a fresh storage each time), to compare what the driver likes.
static int nv12_load(const struct mm21 *m)
{
	int nearest = m->flags & MM_NEAREST;
	if (m->bw != g.nv_w || m->bh != g.nv_h || !g.nv_ytex) {
		GLint max = 0;
		glGetIntegerv(GL_MAX_TEXTURE_SIZE, &max);
		if (m->bw > (uint32_t)max || m->bh > (uint32_t)max)
			return -EINVAL;
		if (!g.nv_ytex) {
			g.nv_ytex = texture();
			g.nv_uvtex = texture();
		}
		g.nv_w = g.nv_h = 0; // not valid until both textures are made
		g.nv_nearest = -1;
		glGetError(); // anything left from before is not this frame's
		glActiveTexture(GL_TEXTURE0);
		glBindTexture(GL_TEXTURE_2D, g.nv_ytex);
		glTexImage2D(GL_TEXTURE_2D, 0, GL_LUMINANCE, m->bw, m->bh, 0, GL_LUMINANCE, GL_UNSIGNED_BYTE, NULL);
		glBindTexture(GL_TEXTURE_2D, g.nv_uvtex);
		glTexImage2D(GL_TEXTURE_2D, 0, GL_LUMINANCE_ALPHA, m->bw / 2, m->bh / 2, 0, GL_LUMINANCE_ALPHA,
			     GL_UNSIGNED_BYTE, NULL);
		if (glGetError() != GL_NO_ERROR)
			return -ENOMEM;
		g.nv_w = m->bw, g.nv_h = m->bh;
	}
	glGetError();
	if (nearest != g.nv_nearest) {
		GLint f = nearest ? GL_NEAREST : GL_LINEAR;
		glBindTexture(GL_TEXTURE_2D, g.nv_ytex);
		glTexParameteri(GL_TEXTURE_2D, GL_TEXTURE_MIN_FILTER, f);
		glTexParameteri(GL_TEXTURE_2D, GL_TEXTURE_MAG_FILTER, f);
		glBindTexture(GL_TEXTURE_2D, g.nv_uvtex);
		glTexParameteri(GL_TEXTURE_2D, GL_TEXTURE_MIN_FILTER, f);
		glTexParameteri(GL_TEXTURE_2D, GL_TEXTURE_MAG_FILTER, f);
		g.nv_nearest = nearest;
	}
	const uint8_t *y = m->src, *uvp = y + (size_t)m->bw * m->bh;
	uint32_t y0 = m->cy, y1 = m->cy + m->ch, c0 = y0 / 2, c1 = (y1 + 1) / 2;
	// A partial update of a texture took about 3x the time of a whole one on the T720 (5.3 ms against 1.95 for
	// 960x544 with a 960x540 crop). So the crop's rows are sent alone only when they are under half of it; else
	// the whole texture, one call a plane. M3 sends cropped frames (crop = the whole frame), the fast case; a crop
	// narrower than the frame is no slower here (rows are whole), but it is not the case the frame path is for.
	if (m->ch * 2 >= m->bh)
		y0 = 0, y1 = m->bh, c0 = 0, c1 = m->bh / 2;
	static int whole = -1;
	if (whole < 0) {
		const char *u = getenv("TECHO5_GPU_UPLOAD");
		whole = u && !strcmp(u, "image");
	}
	glActiveTexture(GL_TEXTURE0);
	glBindTexture(GL_TEXTURE_2D, g.nv_ytex);
	if (whole)
		glTexImage2D(GL_TEXTURE_2D, 0, GL_LUMINANCE, m->bw, m->bh, 0, GL_LUMINANCE, GL_UNSIGNED_BYTE, y);
	else
		glTexSubImage2D(GL_TEXTURE_2D, 0, 0, y0, m->bw, y1 - y0, GL_LUMINANCE, GL_UNSIGNED_BYTE, y + (size_t)y0 * m->bw);
	glBindTexture(GL_TEXTURE_2D, g.nv_uvtex);
	if (whole)
		glTexImage2D(GL_TEXTURE_2D, 0, GL_LUMINANCE_ALPHA, m->bw / 2, m->bh / 2, 0, GL_LUMINANCE_ALPHA,
			     GL_UNSIGNED_BYTE, uvp);
	else
		glTexSubImage2D(GL_TEXTURE_2D, 0, 0, c0, m->bw / 2, c1 - c0, GL_LUMINANCE_ALPHA, GL_UNSIGNED_BYTE,
				uvp + (size_t)c0 * m->bw);
	return glGetError() == GL_NO_ERROR ? 0 : -EIO;
}

static void nv12_draw(GLuint prog, const struct mm21 *m, const float *dst)
{
	static const float c709[4] = { 1.5748f, -0.187324f, -0.468124f, 1.8556f };
	static const float c601[4] = { 1.402f, -0.344136f, -0.714136f, 1.772f };
	const float *cf = m->flags & MM_709 ? c709 : c601;
	glUseProgram(prog);
	glActiveTexture(GL_TEXTURE0);
	glBindTexture(GL_TEXTURE_2D, g.nv_ytex);
	glActiveTexture(GL_TEXTURE1);
	glBindTexture(GL_TEXTURE_2D, g.nv_uvtex);
	glUniform1i(glGetUniformLocation(prog, "ytex"), 0);
	glUniform1i(glGetUniformLocation(prog, "uvtex"), 1);
	glUniform4f(glGetUniformLocation(prog, "dst"), dst[0], dst[1], dst[2], dst[3]);
	glUniform4f(glGetUniformLocation(prog, "crop"), m->cx, m->cy, m->cw, m->ch);
	glUniform2f(glGetUniformLocation(prog, "scale"), m->cw / (dst[2] - dst[0]), m->ch / (dst[3] - dst[1]));
	glUniform2f(glGetUniformLocation(prog, "size"), m->bw, m->bh);
	if (nv12_clamp_needed(m)) {
		// the centers of the crop's first and last texels, luma and chroma (a chroma texel covers 2x2 luma)
		glUniform4f(glGetUniformLocation(prog, "ylim"), m->cx + 0.5f, m->cy + 0.5f, m->cx + m->cw - 0.5f, m->cy + m->ch - 0.5f);
		glUniform4f(glGetUniformLocation(prog, "climit"), floorf(m->cx * 0.5f) + 0.5f, floorf(m->cy * 0.5f) + 0.5f,
			    floorf((m->cx + m->cw - 1) * 0.5f) + 0.5f, floorf((m->cy + m->ch - 1) * 0.5f) + 0.5f);
	}
	glUniform4f(glGetUniformLocation(prog, "isz"), 1.0f / m->bw, 1.0f / m->bh, 2.0f / m->bw, 2.0f / m->bh);
	if (m->flags & MM_FULL)
		glUniform4f(glGetUniformLocation(prog, "csc"), 1, 0, 1, -128.0f / 255);
	else
		glUniform4f(glGetUniformLocation(prog, "csc"), 255.0f / 219, -16.0f / 219, 255.0f / 224, -128.0f / 224);
	glUniform4f(glGetUniformLocation(prog, "coef"), cf[0], cf[1], cf[2], cf[3]);
	glActiveTexture(GL_TEXTURE0);
	quad();
}

static int present_mm21(struct req *r, int *fd, int nv12)
{
	if (!g.open)
		return -ENODEV;
	struct mm21 m;
	int err = mm21_args(r->a, &m, nv12);
	if (err)
		return err;
	m.flags = (r->a[0] >> 30 & 1 ? MM_709 : 0) | (r->a[0] >> 31 ? MM_FULL : 0) | (r->a[1] >> 31 ? MM_NEAREST : 0);
	float d[4] = { r->a[3] & 0xffff, r->a[3] >> 16, r->a[4] & 0xffff, r->a[4] >> 16 };
	if (d[2] <= d[0] || d[3] <= d[1] || d[2] > g.cw || d[3] > g.ch)
		return -EINVAL;
	if ((err = shm_take(&g.mm, fd, (uint64_t)m.bw * m.bh * 3 / 2)))
		return err;
	m.src = g.mm.p;
	if (panel())
		return -EIO;
	if ((err = mm21_load(&m)))
		return err;
	GLuint prog = mm21_program(&m, (g.gain > 1 ? V_LIFT : 0) | (g.ctm_on ? V_TONE : 0) | (m.flags & MM_NEAREST ? 4 : 0));
	if (!prog)
		return -EINVAL;
	glUseProgram(prog);
	panel_uniforms(prog);
	glUniform1f(glGetUniformLocation(prog, "rotated"), g.rotated);
	g.canvas_shown = 0;
	mm21_draw(prog, &m, d);
	uint32_t x0 = r->a[5] & 0xffff, y0 = r->a[5] >> 16, x1 = r->a[6] & 0xffff, y1 = r->a[6] >> 16;
	if (x1 > x0 && y1 > y0) {
		// The controls: the canvas's rectangle, premultiplied, over the frame.
		canvas_take();
		glEnable(GL_BLEND);
		glBlendFunc(GL_ONE, GL_ONE_MINUS_SRC_ALPHA);
		int drawn = draw_canvas(1, x0, y0, x1, y1);
		glDisable(GL_BLEND);
		if (!drawn)
			return -EINVAL;
	}
	return show();
}

// mm21_render draws the frame in g.mm, crop m, 1:1 into a target of the crop's size and reads it back
// as R, G, B, A into out (crop w * h * 4 bytes); with no out, as many times as times says, and the
// time of that is given (ms): the frame's load, and its drawing alone. For the check and the bench.
static int mm21_render(const struct mm21 *m, uint32_t pw, uint32_t ph, int rot, const float *dst,
		       uint8_t *out, int times, double *load_ms, double *draw_ms)
{
	if (!eglMakeCurrent(g.dpy, EGL_NO_SURFACE, EGL_NO_SURFACE, g.ctx))
		return -EIO;
	int err = target(&g.mmc_tex, &g.mmc_fbo, pw, ph);
	if (err)
		return err;
	GLuint prog = mm21_program(m, m->flags & MM_NEAREST ? 4 : 0);
	if (!prog)
		return -EINVAL;
	glDisable(GL_BLEND);
	glBindFramebuffer(GL_FRAMEBUFFER, g.mmc_fbo);
	glViewport(0, 0, pw, ph);
	double tl = 0, td = 0;
	for (int i = 0; i < (times ? times : 1); i++) {
		double t0 = now_ms();
		if ((err = mm21_load(m)))
			return err;
		glFinish();
		double t1 = now_ms();
		glUseProgram(prog);
		glUniform1f(glGetUniformLocation(prog, "panelw"), pw);
		glUniform1f(glGetUniformLocation(prog, "panelh"), ph);
		glUniform1f(glGetUniformLocation(prog, "rotated"), rot);
		// Row 0 of the read-back is the picture's top row.
		glUniform1f(glGetUniformLocation(prog, "flip"), 1);
		mm21_draw(prog, m, dst);
		glFinish();
		tl += t1 - t0, td += now_ms() - t1;
	}
	if (load_ms)
		*load_ms = tl / (times ? times : 1), *draw_ms = td / (times ? times : 1);
	if (out)
		glReadPixels(0, 0, pw, ph, GL_RGBA, GL_UNSIGNED_BYTE, out);
	return glGetError() == GL_NO_ERROR ? 0 : -EIO;
}

static int mm21_check(struct req *r, int *fds, int nv12)
{
	struct mm21 m;
	int err = mm21_args(r->a, &m, nv12);
	if (err)
		return err;
	m.flags = (r->a[3] & 7) | MM_NEAREST; // 1:1, where bilinear chroma would only blur it
	if ((err = shm_take(&g.mmk, &fds[0], (uint64_t)m.bw * m.bh * 3 / 2)) ||
	    (err = shm_take(&g.mm_out, &fds[1], (uint64_t)m.cw * m.ch * 4)))
		return err;
	m.src = g.mmk.p;
	float d[4] = { 0, 0, m.cw, m.ch };
	return mm21_render(&m, m.cw, m.ch, 0, d, g.mm_out.p, 0, NULL, NULL);
}

// nv12_split times the draw of a frame (the load not counted) in variants that tell its fixed cost from what
// the textures and the pixels cost; each is the average of iters draws with a glFinish after each.
static int nv12_split(const struct mm21 *m, uint32_t dw, uint32_t dh, int rot, const float *d, int iters)
{
	uint32_t pw = rot ? dh : dw, ph = rot ? dw : dh;
	if (!eglMakeCurrent(g.dpy, EGL_NO_SURFACE, EGL_NO_SURFACE, g.ctx) || target(&g.mmc_tex, &g.mmc_fbo, pw, ph))
		return -EIO;
	GLuint prog = mm21_program(m, m->flags & MM_NEAREST ? 4 : 0);
	int err = prog ? mm21_load(m) : -EINVAL;
	if (err)
		return err;
	glDisable(GL_BLEND);
	glBindFramebuffer(GL_FRAMEBUFFER, g.mmc_fbo);
	glViewport(0, 0, pw, ph);
	// 2x2 textures stand in for the frame's, a frame's coordinates then reading a corner of them
	GLuint ty = texture(), tuv = texture();
	static const uint8_t px[8] = { 90, 120, 150, 180, 128, 128, 128, 128 };
	glActiveTexture(GL_TEXTURE0);
	glBindTexture(GL_TEXTURE_2D, ty);
	glTexImage2D(GL_TEXTURE_2D, 0, GL_LUMINANCE, 2, 2, 0, GL_LUMINANCE, GL_UNSIGNED_BYTE, px);
	glBindTexture(GL_TEXTURE_2D, tuv);
	glTexImage2D(GL_TEXTURE_2D, 0, GL_LUMINANCE_ALPHA, 1, 1, 0, GL_LUMINANCE_ALPHA, GL_UNSIGNED_BYTE, px + 4);
	GLuint real_y = g.nv_ytex, real_uv = g.nv_uvtex;
	float tiny[4] = { 0, 0, 1, 1 };
	// the unturned draw is into a target of the other orientation, the same pixels
	struct { const char *name; int variant; } v[] = { { "frame's textures, as asked", 0 }, { "2x2 textures", 1 },
		{ "frame's textures, no turn (target w x h as the canvas)", 2 }, { "frame's textures, all but 1 pixel cut by the destination", 3 },
		{ "clear only", 4 } };
	for (unsigned i = 0; i < sizeof(v) / sizeof(v[0]); i++) {
		int turn = v[i].variant == 2 ? 0 : rot;
		uint32_t tw = turn ? dh : dw, th = turn ? dw : dh;
		if (tw != pw || th != ph) {
			if (target(&g.mmc_tex, &g.mmc_fbo, tw, th))
				return -EIO;
			glViewport(0, 0, tw, th);
			pw = tw, ph = th;
		}
		g.nv_ytex = v[i].variant == 1 ? ty : real_y, g.nv_uvtex = v[i].variant == 1 ? tuv : real_uv;
		double t = 0;
		for (int k = 0; k < iters; k++) {
			double t0 = now_ms();
			if (v[i].variant == 4) {
				glClearColor(0, 0, 0, 1);
				glClear(GL_COLOR_BUFFER_BIT);
			} else {
				glUseProgram(prog);
				glUniform1f(glGetUniformLocation(prog, "panelw"), tw);
				glUniform1f(glGetUniformLocation(prog, "panelh"), th);
				glUniform1f(glGetUniformLocation(prog, "rotated"), turn);
				glUniform1f(glGetUniformLocation(prog, "flip"), 1);
				nv12_draw(prog, m, v[i].variant == 3 ? tiny : d);
			}
			glFinish();
			t += now_ms() - t0;
		}
		printf("split: %-62s %.2f ms\n", v[i].name, t / iters);
	}
	g.nv_ytex = real_y, g.nv_uvtex = real_uv;
	return glGetError() == GL_NO_ERROR ? 0 : -EIO;
}

// mm21_cli is `techo5-gpu --mm21 check|bench frame.mm21 buf_w buf_h x y w h flags ...`, to try the
// shader on its own, with no echod and nothing drawn on the panel (the GL context has no window):
//	split ... flags dw dh rot [iters]	(--nv12) where a draw's time goes: the same draw with the frame's textures,
//						with 2x2 ones, with no turn, with all but one pixel cut by the destination, and
//						a clear alone
//	check ... flags out.rgba		the crop at 1:1, written as R, G, B, A (compare with tools/gpu/mm21ref.py)
//	bench ... flags dw dh rot iters [out.rgba]	the crop fitted in a canvas of dw x dh (rot 1: on a panel dh x dw
//						turned a quarter), loaded and drawn iters times, the times printed
// `--nv12` is the same for a linear NV12 file of buf_w x buf_h (the crop is inside it).
// flags: 1 BT.709 (else 601), 2 full range, 4 nearest sampling (a check always is).
static int mm21_cli(int argc, char **argv, int nv12)
{
	if (argc < 4)
		goto usage;
	int split = !strcmp(argv[2], "split"), bench = split || !strcmp(argv[2], "bench");
	if (!bench && strcmp(argv[2], "check"))
		goto usage;
	if (argc < (bench ? 14 : 12))
		goto usage;
	uint32_t v[7];
	for (int i = 0; i < 7; i++)
		v[i] = strtoul(argv[4 + i], NULL, 0);
	struct req q = { 0 };
	q.a[0] = v[0] | v[1] << 16, q.a[1] = v[2] | v[3] << 16, q.a[2] = v[4] | v[5] << 16;
	struct mm21 m;
	if (mm21_args(q.a, &m, nv12)) {
		say("a buffer %ux%u (width a multiple of 16, height of 32) and a crop inside it", v[0], v[1]);
		return 1;
	}
	m.flags = v[6] & 7;
	if (!bench)
		m.flags |= MM_NEAREST; // a check is 1:1, where bilinear chroma would only blur it
	FILE *f = fopen(argv[3], "rb");
	size_t need = (size_t)m.bw * m.bh * 3 / 2;
	uint8_t *buf = malloc(need);
	if (!f || !buf || fread(buf, 1, need, f) != need) {
		say("%s: not %zu bytes of frame", argv[3], need);
		return 1;
	}
	fclose(f);
	m.src = buf;
	int err = gl_start();
	if (err) {
		say("no GL: %s", strerror(-err));
		return 1;
	}
	say("%s", g.gpu);
	if (nv12)
		say("nv12 clamp: %s", nv12_clamp_needed(&m) ? "yes (crop is less than the frame)" : "no (crop is the whole frame)");
	if (!bench) {
		uint8_t *out = malloc((size_t)m.cw * m.ch * 4);
		float d[4] = { 0, 0, m.cw, m.ch };
		err = out ? mm21_render(&m, m.cw, m.ch, 0, d, out, 0, NULL, NULL) : -ENOMEM;
		if (!err) {
			f = fopen(argv[11], "wb");
			if (!f || fwrite(out, 1, (size_t)m.cw * m.ch * 4, f) != (size_t)m.cw * m.ch * 4)
				err = -EIO;
			if (f)
				fclose(f);
		}
		if (err)
			say("check failed: %s", strerror(-err));
		return err ? 1 : 0;
	}
	uint32_t dw = strtoul(argv[11], NULL, 0), dh = strtoul(argv[12], NULL, 0);
	int rot = strtoul(argv[13], NULL, 0) & 1, iters = argc > 14 ? atoi(argv[14]) : 30;
	if (!side_ok(dw) || !side_ok(dh) || iters < 1)
		goto usage;
	// Fitted in the canvas, centered, as a player shows it.
	float sc = (float)dw / m.cw < (float)dh / m.ch ? (float)dw / m.cw : (float)dh / m.ch;
	float fw = floorf(m.cw * sc), fh = floorf(m.ch * sc);
	float d[4] = { floorf((dw - fw) / 2), floorf((dh - fh) / 2), 0, 0 };
	d[2] = d[0] + fw, d[3] = d[1] + fh;
	double lm = 0, dm = 0;
	if (split) {
		if (!nv12) {
			say("split is for --nv12");
			return 2;
		}
		return nv12_split(&m, dw, dh, rot, d, iters) ? 1 : 0;
	}
	size_t pn = (size_t)dw * dh * 4;
	uint8_t *pix = argc > 15 ? malloc(pn) : NULL;
	err = mm21_render(&m, rot ? dh : dw, rot ? dw : dh, rot, d, pix, iters, &lm, &dm);
	if (err) {
		say("bench failed: %s", strerror(-err));
		return 1;
	}
	// Read the target once so the work is known to have reached it.
	uint8_t px[4];
	glReadPixels(0, 0, 1, 1, GL_RGBA, GL_UNSIGNED_BYTE, px);
	printf("%s bench %ux%u crop %ux%u -> %ux%u rot %d %s: load %.2f ms, draw %.2f ms (avg of %d, glFinish after each)\n",
	       nv12 ? "nv12" : "mm21", m.bw, m.bh, m.cw, m.ch, (unsigned)fw, (unsigned)fh, rot, m.flags & MM_NEAREST ? "nearest" : "bilinear", lm, dm, iters);
	if (pix && (f = fopen(argv[15], "wb"))) {
		fwrite(pix, 1, pn, f); // the panel's picture, dh x dw when turned
		fclose(f);
	}
	return 0;
usage:
	fprintf(stderr, "usage: %s --mm21|--nv12 check frame.mm21 buf_w buf_h x y w h flags out.rgba\n"
			"       %s --mm21|--nv12 bench frame.mm21 buf_w buf_h x y w h flags dw dh rot [iters [out.rgba]]\n", argv[0], argv[0]);
	return 2;
}

static int blank(int off)
{
	if (!g.open)
		return -ENODEV;
	if (g.fb >= 0)
		return -ENOSYS; // the framebuffer's panel is echod's to switch, as it was
	drmModeConnector *conn = drmModeGetConnector(g.drm, g.conn);
	if (!conn)
		return -ENODEV;
	int err = -ENOENT;
	for (int i = 0; i < conn->count_props; i++) {
		drmModePropertyRes *p = drmModeGetProperty(g.drm, conn->props[i]);
		if (p && !strcmp(p->name, "DPMS"))
			err = drmModeConnectorSetProperty(g.drm, g.conn, p->prop_id,
							  off ? DRM_MODE_DPMS_OFF : DRM_MODE_DPMS_ON) ? -errno : 0;
		drmModeFreeProperty(p);
	}
	drmModeFreeConnector(conn);
	return err;
}

// ---- effects ----
//
// A frame echod has more to than its canvas: a light moving over the page, a card of frosted glass, a
// page pushed aside. Drawn on the cores those are most of what a moving screen costs (the Rainbow turn
// screen takes three of the Show 5's four cores); here they are a fragment shader of echod's own, run
// for every pixel of the panel over the canvas, which then holds the page alone and is copied only
// when the page changes. This knows nothing of any one effect: echod gives the shader's source, the
// pictures it reads and its numbers, and the look stays where the screen's code is.
//
// A program's source defines
//
//	vec3 fx(vec2 c)
//
// the color of the canvas's pixel at c (in canvas pixels, x across and y down, a pixel's middle at .5).
// It has page(c), the canvas there, read smoothly between pixels; csize, the canvas's size; p[], its
// parameters; and t0 to t7, its textures. Turning the canvas onto the panel, the lift and the color
// matrix are done round it here, as for a plain canvas.
//
// What need not be worked out at every pixel of the panel can be drawn first into a texture at a size
// of its own, by a pass: a program whose source defines
//
//	vec4 pass(vec2 c)
//
// the texture's pixel at c (in its pixels, x across and y down from its first row, a pixel's middle
// at .5), with the same page(c), csize (the canvas's), p[] and textures. A frame's passes are drawn as
// they are asked for, before its present.
static const char *fs_fx_head =
	"precision highp float;\n"
	"varying highp vec2 uv;\n"
	"uniform sampler2D canvas, t0, t1, t2, t3, t4, t5, t6, t7, t8, t9;\n"
	"uniform vec2 csize;\n"
	"uniform float panelw, panelh, rotated;\n"
	"uniform vec4 p[32];\n"
	"uniform float since;\n"
	LIFT_GLSL
	TONE_GLSL
	"vec3 page(vec2 c) { return texture2D(canvas, c / csize).rgb; }\n"
	"#line 1\n";

static const char *fs_pass_tail =
	"\nvoid main() {\n"
	"  gl_FragColor = pass(gl_FragCoord.xy);\n"
	"}\n";

static const char *fs_fx_tail =
	"\nvoid main() {\n"
	"  vec2 pp = vec2(uv.x * panelw, (1.0 - uv.y) * panelh);\n"
	"  vec2 c = rotated > 0.5 ? vec2(pp.y, panelw - pp.x) : pp;\n"
	"  vec3 v = fx(c);\n"
	"#ifdef LIFT\n"
	"  v = lift(v, pp);\n"
	"#endif\n"
	"#ifdef TONE\n"
	"  v = tone(v);\n"
	"#endif\n"
	"  gl_FragColor = vec4(v, 1.0);\n"
	"}\n";

// Items: quads drawn over a frame, each placed by its program's vertex half from its own numbers and
// `since`, and colored by its fragment half, premultiplied, laid over what is there. One source has
// both halves, the vertex one under #ifdef VERTEX; it defines void item(), which sets gl_Position (at(c)
// is where the canvas's pixel c is, for it) and whatever it hands on, and vec4 color(). Each item is four
// vec4s: corner (0 or 1 each way, the same for the item's four corners otherwise) and a0 to a2, its own.
static const char *vs_items_head =
	"precision highp float;\n"
	"attribute vec2 corner;\n"
	"attribute vec4 a0, a1, a2;\n"
	"uniform vec2 csize;\n"
	"uniform float panelw, panelh, rotated, flip, since;\n"
	"uniform vec4 p[32];\n"
	"vec4 at(vec2 c) {\n"
	"  vec2 pp = rotated > 0.5 ? vec2(panelw - c.y, c.x) : c;\n"
	"  return vec4(2.0 * pp.x / panelw - 1.0, flip > 0.5 ? 2.0 * pp.y / panelh - 1.0 : 1.0 - 2.0 * pp.y / panelh, 0.0, 1.0);\n"
	"}\n"
	"#define VERTEX\n"
	"#line 1\n";

static const char *vs_items_tail = "\nvoid main() { item(); }\n";

static const char *fs_items_tail =
	"\nvoid main() {\n"
	"  vec4 c = color();\n"
	// Laid over a lifted frame, lifted as the canvas's controls are over one (fs_canvas's OVER).
	"#ifdef LIFT\n"
	"  c.rgb *= gain;\n"
	"#endif\n"
	"#ifdef TONE\n"
	"  c.rgb = tone(c.rgb);\n"
	"#endif\n"
	"  gl_FragColor = c;\n"
	"}\n";

static GLuint items_program(const char *src, int v)
{
	size_t nv = strlen(vs_items_head) + strlen(src) + strlen(vs_items_tail) + 1;
	size_t nf = strlen("#define LIFT\n#define TONE\n") + strlen(fs_fx_head) + strlen(src) + strlen(fs_items_tail) + 1;
	char *vs = malloc(nv), *fs = malloc(nf);
	GLuint p = 0;
	if (vs && fs) {
		snprintf(vs, nv, "%s%s%s", vs_items_head, src, vs_items_tail);
		snprintf(fs, nf, "%s%s%s%s%s", v & V_LIFT ? "#define LIFT\n" : "", v & V_TONE ? "#define TONE\n" : "",
			 fs_fx_head, src, fs_items_tail);
		GLuint a = shader(GL_VERTEX_SHADER, vs), b = shader(GL_FRAGMENT_SHADER, fs);
		if (a && b) {
			p = glCreateProgram();
			glAttachShader(p, a);
			glAttachShader(p, b);
			glBindAttribLocation(p, 0, "corner");
			glBindAttribLocation(p, 1, "a0");
			glBindAttribLocation(p, 2, "a1");
			glBindAttribLocation(p, 3, "a2");
			glLinkProgram(p);
			GLint ok;
			glGetProgramiv(p, GL_LINK_STATUS, &ok);
			if (!ok) {
				glGetProgramInfoLog(p, sizeof(gl_log), NULL, gl_log);
				say("link: %s", gl_log);
				glDeleteProgram(p);
				p = 0;
			}
		}
	}
	free(vs);
	free(fs);
	return p;
}

static GLuint addon_program(const char *src, int v);
static int addon_source_ok(const char *src, size_t n, char *why, size_t room);

// fx_program is slot's program for the lift and the color matrix as they are now, compiled the first
// time each is needed; 0 when it cannot be.
static GLuint fx_program(uint32_t slot)
{
	int v = g.fx_pass[slot] == 1 ? 0 : (g.gain > 1 ? V_LIFT : 0) | (g.ctm_on ? V_TONE : 0);
	if (!g.fx_src[slot])
		return 0;
	if (g.fx_pass[slot] == 2) {
		// Its compiler's complaint stays in gl_log for the reply: nothing else is tried.
		if (!g.fx_prog[slot][v])
			g.fx_prog[slot][v] = items_program(g.fx_src[slot], v);
		return g.fx_prog[slot][v];
	}
	if (g.fx_pass[slot] == 3) {
		if (!g.fx_prog[slot][v])
			g.fx_prog[slot][v] = addon_program(g.fx_src[slot], v);
		return g.fx_prog[slot][v];
	}
	if (!g.fx_prog[slot][v]) {
		const char *tail = g.fx_pass[slot] ? fs_pass_tail : fs_fx_tail;
		size_t n = strlen(fs_fx_head) + strlen(g.fx_src[slot]) + strlen(tail) + 1;
		char *src = malloc(n);
		if (!src)
			return 0;
		snprintf(src, n, "%s%s%s", fs_fx_head, g.fx_src[slot], tail);
		g.fx_prog[slot][v] = program(vs_quad, v & V_LIFT ? (v & V_TONE ? "#define LIFT\n#define TONE\n" : "#define LIFT\n")
								 : (v & V_TONE ? "#define TONE\n" : ""), src);
		free(src);
	}
	return g.fx_prog[slot][v];
}

// fx_current makes GL's context current for work that draws nothing on the panel.
static int fx_current(void)
{
	if (g.open)
		return panel();
	return eglMakeCurrent(g.dpy, EGL_NO_SURFACE, EGL_NO_SURFACE, g.ctx) ? 0 : -EIO;
}

static int fx_set_program(struct req *r, int *fd, struct rep *out)
{
	uint32_t slot = r->a[0];
	if (slot >= FX_PROGRAMS || *fd < 0)
		return -EINVAL;
	off_t size = lseek(*fd, 0, SEEK_END);
	if (size <= 0 || size > 1 << 20)
		return -EINVAL;
	if (r->a[1] == 3 && (slot < ADDON_SLOT0 || size > ADDON_SRC_MAX)) {
		snprintf(out->text, sizeof(out->text), "an add-on's program goes in slot %d or above, %d bytes at most",
			 ADDON_SLOT0, ADDON_SRC_MAX);
		return -EINVAL;
	}
	char *src = malloc(size + 1);
	if (!src)
		return -ENOMEM;
	ssize_t n = pread(*fd, src, size, 0);
	if (n != size) {
		free(src);
		return -EIO;
	}
	src[size] = 0;
	// An add-on's source is held to the bytes and words its program may be made of before it goes near
	// the compiler, whatever was checked before it was sent.
	if (r->a[1] == 3 && !addon_source_ok(src, size, out->text, sizeof(out->text))) {
		free(src);
		return -EINVAL;
	}
	if (fx_current()) {
		free(src);
		return -EIO;
	}
	for (int v = 0; v < 4; v++)
		if (g.fx_prog[slot][v]) {
			glDeleteProgram(g.fx_prog[slot][v]);
			g.fx_prog[slot][v] = 0;
		}
	free(g.fx_src[slot]);
	g.fx_src[slot] = src;
	g.fx_pass[slot] = r->a[1] <= 3 ? r->a[1] : 0;
	memset(&g.ad_meter[slot], 0, sizeof(g.ad_meter[slot])); // a program of its own is not judged by the last one's draws
	// Compiled now, so that a shader this GPU's compiler will not take is refused here, with what
	// the compiler said, and not at the first frame it is wanted for.
	gl_log[0] = 0;
	if (!fx_program(slot)) {
		snprintf(out->text, sizeof(out->text), "%s", gl_log);
		free(g.fx_src[slot]);
		g.fx_src[slot] = NULL;
		return -EINVAL;
	}
	return 0;
}

static int fx_set_texture(struct req *r, int *fd)
{
	uint32_t slot = r->a[0], w = r->a[1], h = r->a[2], y0 = r->a[4], y1 = r->a[5];
	if (slot >= FX_TEXTURES || !side_ok(w) || !side_ok(h) || y0 > y1 || y1 > h)
		return -EINVAL;
	// The slots an add-on's pictures go in are held to a size each and to a sum, which the other
	// slots are not: this is refused before anything is mapped or uploaded.
	if (slot >= ADDON_TEX0 && slot < ADDON_TEX0 + ADDON_TEXS) {
		uint64_t sum = (uint64_t)w * h * 4;
		for (uint32_t i = ADDON_TEX0; i < ADDON_TEX0 + ADDON_TEXS; i++)
			if (i != slot)
				sum += (uint64_t)g.fx_w[i] * g.fx_h[i] * 4;
		if (w > ADDON_TEX_SIDE || h > ADDON_TEX_SIDE || sum > ADDON_TEX_BYTES)
			return -E2BIG;
	}
	int err = shm_take(&g.fx_mem[slot], fd, (uint64_t)w * h * 4);
	if (err)
		return err;
	if (fx_current())
		return -EIO;
	int fresh = !g.fx_tex[slot] || w != g.fx_w[slot] || h != g.fx_h[slot];
	if (!g.fx_tex[slot])
		g.fx_tex[slot] = texture();
	glBindTexture(GL_TEXTURE_2D, g.fx_tex[slot]);
	GLint filter = r->a[3] & 1 ? GL_LINEAR : GL_NEAREST;
	glTexParameteri(GL_TEXTURE_2D, GL_TEXTURE_MIN_FILTER, filter);
	glTexParameteri(GL_TEXTURE_2D, GL_TEXTURE_MAG_FILTER, filter);
	const uint8_t *px = g.fx_mem[slot].p;
	if (fresh)
		glTexImage2D(GL_TEXTURE_2D, 0, GL_RGBA, w, h, 0, GL_RGBA, GL_UNSIGNED_BYTE, px);
	else if (y1 == 0)
		glTexSubImage2D(GL_TEXTURE_2D, 0, 0, 0, w, h, GL_RGBA, GL_UNSIGNED_BYTE, px);
	else if (y1 > y0)
		glTexSubImage2D(GL_TEXTURE_2D, 0, 0, y0, w, y1 - y0, GL_RGBA, GL_UNSIGNED_BYTE, px + (size_t)y0 * w * 4);
	g.fx_w[slot] = w, g.fx_h[slot] = h;
	return glGetError() == GL_NO_ERROR ? 0 : -EIO;
}

// ---- add-on looks ----
//
// A look an add-on gives, a fragment program of its own (echod's addonapi checks the text before it is sent,
// and this checks it again: nothing here trusts that). It is the same kind of work as the effects above and
// nothing else of them: a class of program of its own (OP_FX_PROGRAM's a[1] 3), drawn by OP_FX_ADDON, with
//
//   - a head and a tail of this process's own. The source defines one function,
//
//	vec4 shade(vec2 p)
//
//     the color of the pixel p of its rectangle (p in canvas pixels from the rectangle's top left corner, x
//     across and y down, a pixel's middle at .5), premultiplied RGBA; it declares nothing and has no main. The
//     head gives it size, time, level, phase, sinceBeat, sinceFlash, bands[18], prm0 to prm3 and t0 to t3, and
//     nothing else; the tail clamps its color to 0 to 1, takes it by the fade it was asked with, and puts the
//     lift and the color matrix on it as an item's are (fs_items_tail), and the blend is over the page.
//   - no vertex program of its own: the rectangle is this process's quad, and the scissor is set to it too,
//     so what it draws cannot leave it either way.
//   - no canvas: its program has no sampler for it, and unit 0 holds a 1x1 clear picture while it draws, as
//     does every one of t0 to t3 it does not read. It reads the pictures in slots ADDON_TEX0 and up only.
//   - what it is linked to checked: any uniform, sampler or attribute the program has that is not in the
//     lists below refuses it, however it came there.
//
// A look is drawn over the canvas as the page left it (the page, the cue, the captions), by the program of
// the plain canvas, then the look, then shown. It is drawn again by itself on the clock of OP_FX_PRESENT's, the
// numbers' times (time, sinceBeat, sinceFlash) moving on, at most ADDON_FOR_MAX ms after a request and no
// oftener than every ADDON_EVERY_MIN ms: how long the shader of an add-on may keep this process from
// drawing the clock or an alarm.

#define STR_(x) #x
#define STR(x) STR_(x)

static const char *vs_addon =
	"attribute vec2 pos;\n"
	"uniform vec4 rect;\n"		// x0, y0, x1, y1 in canvas pixels
	"uniform float panelw, panelh, rotated, flip;\n"
	"varying highp vec2 ad_p;\n"
	"void main() {\n"
	"  vec2 q = pos * 0.5 + 0.5;\n"
	"  vec2 c = rect.xy + q * (rect.zw - rect.xy);\n"
	"  vec2 pp = rotated > 0.5 ? vec2(panelw - c.y, c.x) : c;\n"
	"  ad_p = c - rect.xy;\n"
	"  gl_Position = vec4(2.0 * pp.x / panelw - 1.0, flip > 0.5 ? 2.0 * pp.y / panelh - 1.0 : 1.0 - 2.0 * pp.y / panelh, 0.0, 1.0);\n"
	"}\n";

static const char *fs_addon_head =
	"precision highp float;\n"
	"varying highp vec2 ad_p;\n"
	"uniform vec2 size;\n"
	"uniform float time, level, phase, sinceBeat, sinceFlash;\n"
	"uniform float bands[" STR(ADDON_BANDS) "];\n"
	"uniform vec4 prm0, prm1, prm2, prm3;\n"
	"uniform sampler2D t0, t1, t2, t3;\n"
	"#line 1\n";

static const char *fs_addon_tail =
	"\nuniform float tail_fade;\n"
	"#ifdef LIFT\n"
	"uniform float gain;\n"
	"#endif\n"
	"#ifdef TONE\n"
	"uniform mat3 ctm;\n"
	"#endif\n"
	"void main() {\n"
	"  vec4 c = clamp(shade(ad_p), 0.0, 1.0) * tail_fade;\n"
	"#ifdef LIFT\n"
	"  c.rgb *= gain;\n"
	"#endif\n"
	"#ifdef TONE\n"
	"  c.rgb = clamp(ctm * c.rgb, 0.0, 1.0);\n"
	"#endif\n"
	"  gl_FragColor = c;\n"
	"}\n";

// ---- the check of an add-on's source ----
//
// An add-on's source is held to what a program of its kind may be before it goes near the compiler, and
// nothing here takes it as read that echod checked it: this is a second writing of addonapi.ValidTurnShader
// (echod/pkg/addonapi/shader.go), made to refuse all that one refuses and, where it is simpler, more.
// tools/gpu/shader-corpus/ is the set of sources both are tested with. A tokenizer and a few passes over
// its tokens, none of them recursive but the cost's, which goes no deeper than ADDON_FUNCS levels:
//
//   - the bytes: ASCII, no preprocessor (nothing after a # or a backslash could be told from the program's
//     own lines), no NUL, no carriage return that is not before a line feed; comments are left out as the
//     compiler leaves them out;
//   - the words: no while or do, no uniform, out or inout, none of the compiler's own names (gl_), a
//     picture is read as texture2D(t0, uv) only;
//   - one function vec4 shade(vec2 p), at most ADDON_FUNCS defined, and no recursion;
//   - the loops. A for is held to one form, for (int i = 0; i < 8; i++): a whole number to start, < or <= and a
//     whole number or a global const int as its bound, ++ or += a whole number, at most ADDON_LOOP_MAX runs
//     and a body in braces. The compiler holds a loop to nothing of the kind (Mesa takes a bound that is a
//     variable), so the names a loop depends on are held to a list of what may stand beside them rather than
//     to a list of the ways to change a name: in the loop's body its variable, and anywhere in the source a
//     const that bounds a loop (which is declared once, at the top), may stand only where the value is
//     read (ac_read_only). The runs of all the loops together, each times those of the loops round it, are
//     at most ADDON_LOOP_WEIGHT;
//   - the cost: each operator and call counts 1, the dear built-ins 4, texture2D 8, a call of the source's
//     own function what its body costs, all times the runs of the loops round it, at most ADDON_COST_MAX.
//     That is what holds a chain of functions that call one another in loops, or a fan of calls with no
//     loop at all, to the same bound as one loop.
//
// The sums are 64 bits wide and a product stops at a cap: this runs on 32-bit ARM, where long is 32 bits.
#define ADDON_LOOP_MAX 32
#define ADDON_LOOP_WEIGHT 256
#define ADDON_COST_MAX 2000
#define ADDON_TOKENS 3000
#define ADDON_LOOPS 256
#define ADDON_FUNCS 16		// defined; more may be declared, up to ADDON_DECLS
#define ADDON_DECLS 128
#define ADDON_CONSTS 64
#define ADDON_NAME_MAX 32
#define ADDON_PARENS 16		// ( and [ nested
#define ADDON_BLOCKS 8		// { nested
#define ADDON_COST_CAP ((int64_t)1 << 40)

enum { TK_IDENT, TK_NUM, TK_OP, TK_PUNCT };

struct addon_tok {
	int kind, line, num; // num: the value of a whole number of up to six digits, else -1
	size_t at, len;
};

struct addon_fn {
	int name, ret, open, close, pfrom, pto; // tokens; open is -1 for a declaration; the parameters are pfrom to pto - 1
	int busy, done;
	int64_t cost;
};

struct addon_loop {
	int at, open, end, iters, var, bound; // tokens; bound is the const that bounds it (an index in k), or -1
};

struct addon_const {
	int at, val; // the token of the name at its first declaration, and its value
};

static struct addon_chk {
	const char *src;
	size_t bytes;
	char *why;
	size_t room;
	int failed;
	char reason[96];
	int n, nf, nk, nl;
	struct addon_tok t[ADDON_TOKENS];
	int match[ADDON_TOKENS], inner[ADDON_TOKENS];
	int64_t weight[ADDON_TOKENS];
	struct addon_fn f[ADDON_DECLS];
	struct addon_const k[ADDON_CONSTS];
	struct addon_loop l[ADDON_LOOPS];
} ac;

// ac_no keeps the first reason of a source, with its line, in why, and answers 0: return ac_no(line, "...").
static int ac_refuse(int line, int unused)
{
	(void)unused;
	if (!ac.failed)
		snprintf(ac.why, ac.room, "line %d: %s", line, ac.reason);
	ac.failed = 1;
	return 0;
}
#define ac_no(line, ...) ac_refuse(line, snprintf(ac.reason, sizeof(ac.reason), __VA_ARGS__))

static int ac_idstart(int c) { return c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z'); }
static int ac_digit(int c) { return c >= '0' && c <= '9'; }
static int ac_idchar(int c) { return ac_idstart(c) || ac_digit(c); }

// ac_is is whether the token's text is s; ac_same whether two tokens' texts are the same; ac_in whether
// the token's text is one of a list that ends in NULL.
static int ac_is(const struct addon_tok *t, const char *s)
{
	size_t n = strlen(s);
	return t->len == n && !strncmp(ac.src + t->at, s, n);
}

static int ac_same(const struct addon_tok *a, const struct addon_tok *b)
{
	return a->len == b->len && !strncmp(ac.src + a->at, ac.src + b->at, a->len);
}

static int ac_in(const struct addon_tok *t, const char *const *list)
{
	for (; *list; list++)
		if (ac_is(t, *list))
			return 1;
	return 0;
}

// ac_width is how much of a token's text a message names, as the width for %.*s.
static int ac_width(const struct addon_tok *t) { return t->len > ADDON_NAME_MAX ? ADDON_NAME_MAX : (int)t->len; }

// ac_raw refuses the bytes no program needs, anywhere in the text, comments too.
static int ac_raw(void)
{
	int line = 1;
	for (size_t i = 0; i < ac.bytes; i++) {
		unsigned char c = ac.src[i];
		if (c == '\n')
			line++;
		else if (c == '\r' && (i + 1 >= ac.bytes || ac.src[i + 1] != '\n'))
			return ac_no(line, "a carriage return that is not before a line feed is not allowed");
		else if (c == '#')
			return ac_no(line, "\"#\" is not allowed: there is no preprocessor");
		else if (c == '\\')
			return ac_no(line, "a backslash is not allowed");
		else if ((c < 0x20 && c != '\n' && c != '\t' && c != '\r') || c >= 0x7f)
			return ac_no(line, "the byte 0x%02x is not allowed: a shader is ASCII", c);
	}
	return 1;
}

// ac_number reads the number at src[i] as GLSL ES 1.00 writes them: decimal, octal or hex integers and
// floats, none with a suffix. It answers where the text it read ends and, in *ok, whether it was a number
// (not "1x", "1.0f", "0x", an octal with an 8); *num is the value of a decimal whole number of up to six
// digits, which is all that a bound or a step may be, else -1.
static size_t ac_number(size_t i, int *num, int *ok)
{
	const char *s = ac.src;
	size_t n = ac.bytes, j = i;
	int fl = 0, hex = 0;
	*num = -1;
	*ok = 1;
	if (s[j] == '0' && j + 1 < n && (s[j + 1] == 'x' || s[j + 1] == 'X')) {
		hex = 1;
		j += 2;
		while (j < n && (ac_digit(s[j]) || (s[j] >= 'a' && s[j] <= 'f') || (s[j] >= 'A' && s[j] <= 'F')))
			j++;
		if (j == i + 2) {
			*ok = 0;
			return j;
		}
	} else {
		while (j < n && ac_digit(s[j]))
			j++;
		if (j < n && s[j] == '.') {
			fl = 1;
			j++;
			while (j < n && ac_digit(s[j]))
				j++;
		}
		if (j < n && (s[j] == 'e' || s[j] == 'E')) {
			size_t q = j + 1;
			if (q < n && (s[q] == '+' || s[q] == '-'))
				q++;
			if (q < n && ac_digit(s[q])) {
				while (q < n && ac_digit(s[q]))
					q++;
				fl = 1;
				j = q;
			}
		}
	}
	if (j < n && ac_idchar(s[j])) {
		while (j < n && ac_idchar(s[j]))
			j++;
		*ok = 0;
		return j;
	}
	if (!fl && !hex) {
		int whole = 1, v = 0;
		for (size_t q = i; q < j; q++)
			whole &= ac_digit(s[q]);
		if (whole && j - i > 1 && s[i] == '0') {
			for (size_t q = i; q < j; q++)
				if (s[q] == '8' || s[q] == '9')
					*ok = 0; // an octal: no 8 or 9 in it, and it is not a decimal whole number
		} else if (whole && j - i <= 6) {
			for (size_t q = i; q < j; q++)
				v = v * 10 + (s[q] - '0');
			*num = v;
		}
	}
	return j;
}

static int ac_push(int kind, size_t at, size_t len, int line, int num)
{
	if (ac.n >= ADDON_TOKENS)
		return ac_no(line, "more than %d tokens", ADDON_TOKENS);
	ac.t[ac.n++] = (struct addon_tok){ kind, line, num, at, len };
	return 1;
}

// ac_lex cuts the text into tokens, comments left out as a compiler leaves them out (// to the end of the
// line, /* to the next */), and refuses what is not a token of the language.
static int ac_lex(void)
{
	static const char *const ops3[] = { "<<=", ">>=", NULL };
	static const char *const ops2[] = { "++", "--", "+=", "-=", "*=", "/=", "%=", "==", "!=", "<=", ">=", "&&",
					    "||", "^^", "<<", ">>", "&=", "|=", "^=", NULL };
	const char *s = ac.src;
	size_t n = ac.bytes;
	int line = 1;
	for (size_t i = 0; i < n;) {
		unsigned char c = s[i];
		if (c == '\n') {
			line++;
			i++;
		} else if (c == ' ' || c == '\t' || c == '\r') {
			i++;
		} else if (c == '/' && i + 1 < n && s[i + 1] == '/') {
			while (i < n && s[i] != '\n')
				i++;
		} else if (c == '/' && i + 1 < n && s[i + 1] == '*') {
			size_t j = i + 2;
			while (j + 1 < n && !(s[j] == '*' && s[j + 1] == '/'))
				j++;
			if (j + 1 >= n)
				return ac_no(line, "a comment is never closed");
			for (size_t q = i; q < j; q++)
				line += s[q] == '\n';
			i = j + 2;
		} else if (ac_idstart(c)) {
			size_t j = i + 1;
			while (j < n && ac_idchar(s[j]))
				j++;
			if (!ac_push(TK_IDENT, i, j - i, line, -1))
				return 0;
			i = j;
		} else if (ac_digit(c) || (c == '.' && i + 1 < n && ac_digit(s[i + 1]))) {
			int num, ok;
			size_t j = ac_number(i, &num, &ok);
			if (!ok)
				return ac_no(line, "\"%.*s\" is not a number", (int)(j - i > 12 ? 12 : j - i), s + i);
			if (!ac_push(TK_NUM, i, j - i, line, num))
				return 0;
			i = j;
		} else {
			size_t len = 0;
			for (int q = 0; ops3[q]; q++)
				if (!len && i + 3 <= n && !strncmp(s + i, ops3[q], 3))
					len = 3;
			for (int q = 0; ops2[q]; q++)
				if (!len && i + 2 <= n && !strncmp(s + i, ops2[q], 2))
					len = 2;
			if (!len && strchr("+-*/%<>=!&|^~?:", c))
				len = 1;
			if (len) {
				if (!ac_push(TK_OP, i, len, line, -1))
					return 0;
			} else if (strchr("()[]{},;.", c)) {
				len = 1;
				if (!ac_push(TK_PUNCT, i, 1, line, -1))
					return 0;
			} else {
				return ac_no(line, "\"%c\" is not part of the language", c);
			}
			i += len;
		}
	}
	return 1;
}

// ac_match pairs every bracket with its partner, and holds the nesting to its limits.
static int ac_match(void)
{
	int stack[ADDON_PARENS + ADDON_BLOCKS + 1], sp = 0, paren = 0, block = 0;
	if (!ac.n)
		return ac_no(1, "the source is empty");
	for (int i = 0; i < ac.n; i++) {
		const struct addon_tok *t = &ac.t[i];
		char c = t->kind == TK_PUNCT ? ac.src[t->at] : 0;
		ac.match[i] = -1;
		if (c == '(' || c == '[' || c == '{') {
			if (c == '{' ? ++block > ADDON_BLOCKS : ++paren > ADDON_PARENS)
				return ac_no(t->line, "brackets are nested more than %d deep", c == '{' ? ADDON_BLOCKS : ADDON_PARENS);
			stack[sp++] = i;
		} else if (c == ')' || c == ']' || c == '}') {
			if (!sp)
				return ac_no(t->line, "\"%c\" closes nothing", c);
			int o = stack[--sp];
			char oc = ac.src[ac.t[o].at];
			if ((oc == '(' ? ')' : oc == '[' ? ']' : '}') != c)
				return ac_no(t->line, "\"%c\" does not close the \"%c\" of line %d", c, oc, ac.t[o].line);
			ac.match[o] = i, ac.match[i] = o;
			if (c == '}')
				block--;
			else
				paren--;
		}
	}
	if (sp)
		return ac_no(ac.t[stack[sp - 1]].line, "\"%c\" is never closed", ac.src[ac.t[stack[sp - 1]].at]);
	return 1;
}

// ac_words holds each word to the rules that need no structure: the words that are not allowed, the length
// of names, and how pictures are read.
static int ac_words(void)
{
	static const char *const banned[] = {
		"while", "do", "uniform", "attribute", "varying", "precision", "main", "out", "inout", "canvas", "csize", "page",
		"texture2DProj", "texture2DLod", "texture2DProjLod", "texture2DGrad", "texture2DProjGrad", "textureCube",
		"textureCubeLod", "textureCubeProj", "textureCubeGrad", "texture3D", "texture3DLod", "texture3DProj", "texture",
		"textureLod", "textureProj", "textureGrad", "textureOffset", "textureSize", "texelFetch", "dFdx", "dFdy", "fwidth",
		"dock", "fade", NULL, // dock and fade are kept for a later level of the API
	};
	for (int i = 0; i < ac.n; i++) {
		const struct addon_tok *t = &ac.t[i];
		if (t->kind != TK_IDENT)
			continue;
		if (ac_in(t, banned) || (t->len >= 3 && !strncmp(ac.src + t->at, "gl_", 3)))
			return ac_no(t->line, "\"%.*s\" is not allowed", ac_width(t), ac.src + t->at);
		if (t->len > ADDON_NAME_MAX)
			return ac_no(t->line, "the name \"%.*s\"... is longer than %d characters", ADDON_NAME_MAX, ac.src + t->at, ADDON_NAME_MAX);
		if (ac_is(t, "texture2D") &&
		    !(i + 3 < ac.n && ac_is(&ac.t[i + 1], "(") && ac.t[i + 2].len == 2 && ac.src[ac.t[i + 2].at] == 't' &&
		      ac.src[ac.t[i + 2].at + 1] >= '0' && ac.src[ac.t[i + 2].at + 1] <= '3' && ac_is(&ac.t[i + 3], ",")))
			return ac_no(t->line, "texture2D reads one of t0 to t3 only: texture2D(t0, uv)");
	}
	return 1;
}

// ac_top finds what stands outside any function body: the functions, defined or only declared, and the
// global constant integers (const int N = 8;) a loop may be bounded by. A const of a name already declared
// is not entered: it is the first that a bound reads, and the second is found by ac_names.
static int ac_top(void)
{
	for (int i = 0; i < ac.n;) {
		const struct addon_tok *t = &ac.t[i];
		if (ac_is(t, "const") && i + 5 < ac.n && ac_is(&ac.t[i + 1], "int") && ac.t[i + 2].kind == TK_IDENT &&
		    ac_is(&ac.t[i + 3], "=") && ac.t[i + 4].kind == TK_NUM && ac.t[i + 4].num >= 0 && ac_is(&ac.t[i + 5], ";")) {
			int again = 0;
			for (int q = 0; q < ac.nk; q++)
				again |= ac_same(&ac.t[ac.k[q].at], &ac.t[i + 2]);
			if (!again) {
				if (ac.nk >= ADDON_CONSTS)
					return ac_no(t->line, "more than %d consts", ADDON_CONSTS);
				ac.k[ac.nk].at = i + 2, ac.k[ac.nk++].val = ac.t[i + 4].num;
			}
			i += 6;
		} else if (t->kind == TK_IDENT && i + 1 < ac.n && ac_is(&ac.t[i + 1], "(") && ac.match[i + 1] + 1 < ac.n &&
			   (ac_is(&ac.t[ac.match[i + 1] + 1], "{") || ac_is(&ac.t[ac.match[i + 1] + 1], ";"))) {
			// A name, its parameters and a body or a semicolon: whatever stands before the name (a struct's
			// closing brace, in a definition that is also a function's return type) the body is a function's
			// and is costed as one.
			int cl = ac.match[i + 1];
			if (ac.nf >= ADDON_DECLS)
				return ac_no(t->line, "more than %d functions are declared", ADDON_DECLS);
			struct addon_fn *f = &ac.f[ac.nf++];
			f->ret = i - 1, f->name = i, f->pfrom = i + 2, f->pto = cl, f->open = f->close = -1;
			if (ac_is(&ac.t[cl + 1], "{")) {
				f->open = cl + 1, f->close = ac.match[cl + 1];
				i = f->close + 1;
			} else {
				i = cl + 2;
			}
		} else if (ac_is(t, "{")) {
			i = ac.match[i] + 1;
		} else {
			i++;
		}
	}
	return 1;
}

// ac_funcs holds the functions to their count and the one shade to its place: exactly one definition of
// vec4 shade(vec2 p).
static int ac_funcs(void)
{
	int defs = 0, shades = 0, defined = 0, first = 0;
	for (int q = 0; q < ac.nf; q++) {
		const struct addon_fn *f = &ac.f[q];
		if (f->open >= 0 && ++defs > ADDON_FUNCS)
			return ac_no(ac.t[f->name].line, "more than %d functions are defined", ADDON_FUNCS);
		if (!ac_is(&ac.t[f->name], "shade"))
			continue;
		if (!shades++)
			first = ac.t[f->name].line;
		if (f->open >= 0 && ++defined > 1)
			return ac_no(ac.t[f->name].line, "shade is defined twice");
		if (f->ret < 0 || !ac_is(&ac.t[f->ret], "vec4") || f->pto - f->pfrom != 2 || !ac_is(&ac.t[f->pfrom], "vec2") ||
		    ac.t[f->pfrom + 1].kind != TK_IDENT)
			return ac_no(ac.t[f->name].line, "shade is vec4 shade(vec2 p): it takes the pixel and returns the colour");
	}
	if (!shades)
		return ac_no(1, "no function vec4 shade(vec2 p) is defined");
	if (!defined)
		return ac_no(first, "shade is only declared, never defined");
	return 1;
}

// ac_for reads the for at token i into the loops, or says why not.
static int ac_for(int i)
{
	const int line = ac.t[i].line;
	const char form[] = "a for loop is for (int i = 0; i < 8; i++), a whole number or a global const int for its bound, its body in braces";
	if (i + 1 >= ac.n || !ac_is(&ac.t[i + 1], "("))
		return ac_no(line, "%s", form);
	const int cl = ac.match[i + 1], hn = cl - (i + 2);
	const struct addon_tok *h = &ac.t[i + 2];
	if (hn < 11 || !ac_is(&h[0], "int") || h[1].kind != TK_IDENT || !ac_is(&h[2], "=") || h[3].num < 0 || !ac_is(&h[4], ";") ||
	    !ac_same(&h[5], &h[1]) || (!ac_is(&h[6], "<") && !ac_is(&h[6], "<=")) || !ac_is(&h[8], ";") || !ac_same(&h[9], &h[1]))
		return ac_no(line, "%s", form);
	int bound = -1, bconst = -1, step = 1;
	if (h[7].kind == TK_NUM && h[7].num >= 0) {
		bound = h[7].num;
	} else if (h[7].kind == TK_IDENT) {
		for (int q = 0; q < ac.nk && bconst < 0; q++)
			if (ac_same(&ac.t[ac.k[q].at], &h[7]))
				bound = ac.k[q].val, bconst = q;
	}
	if (hn == 11 && ac_is(&h[10], "++")) {
	} else if (hn == 12 && ac_is(&h[10], "+=") && h[11].num >= 1) {
		step = h[11].num;
	} else {
		return ac_no(line, "%s", form);
	}
	if (bound < 0 || cl + 1 >= ac.n || !ac_is(&ac.t[cl + 1], "{"))
		return ac_no(line, "%s", form);
	const int from = h[3].num;
	int iters = 0;
	if (ac_is(&h[6], "<") && bound > from)
		iters = (bound - from + step - 1) / step;
	else if (ac_is(&h[6], "<=") && bound >= from)
		iters = (bound - from) / step + 1;
	if (iters > ADDON_LOOP_MAX)
		return ac_no(line, "this loop runs %d times, and at most %d is allowed", iters, ADDON_LOOP_MAX);
	if (ac.nl >= ADDON_LOOPS)
		return ac_no(line, "more than %d loops", ADDON_LOOPS);
	struct addon_loop *l = &ac.l[ac.nl++];
	l->at = i, l->open = cl + 1, l->end = ac.match[cl + 1], l->iters = iters > 1 ? iters : 1, l->var = i + 3, l->bound = bconst;
	return 1;
}

static int64_t ac_add(int64_t a, int64_t b) { return a + b < ADDON_COST_CAP ? a + b : ADDON_COST_CAP; }
static int64_t ac_mul(int64_t a, int64_t b)
{
	if (a <= 0 || b <= 0)
		return 0;
	return a > ADDON_COST_CAP / b ? ADDON_COST_CAP : a * b;
}

// ac_read_only is whether the name at token k stands where its value is read and nowhere it could be set
// or declared. It is a list of what may stand either side of the name, not a list of the ways to change a
// name: before it an operator, an opening bracket, a comma in a call's arguments (in a declaration a comma
// would be one name declared beside another), a semicolon or a block's brace, or return; after it an
// operator that does not set, a closing bracket, a comma or a semicolon. A name beside a type is a new
// variable of that name, one beside ++ or = is a change, a name with a . is a field, and a lone (name) is
// allowed only as a call's argument, where it is no place to assign to (a function takes no out or inout).
static int ac_read_only(int k)
{
	static const char *const before[] = { "(", "[", ",", "+", "-", "*", "/", "%", "<", ">", "<=", ">=", "==", "!=", "&&", "||",
					      "^^", "?", ":", "=", "+=", "-=", "*=", "/=", "%=", ";", "{", "}", "return", NULL };
	static const char *const after[] = { "+", "-", "*", "/", "%", "<", ">", "<=", ">=", "==", "!=", "&&", "||", "^^", "?", ":",
					     ";", ",", ")", "]", NULL };
	static const char *const keywords[] = { "if", "else", "for", "while", "do", "return", "switch", NULL };
	if (k == 0 || k + 1 >= ac.n)
		return 0;
	const struct addon_tok *prev = &ac.t[k - 1], *next = &ac.t[k + 1];
	if (!ac_in(prev, before) || !ac_in(next, after) || (prev->kind == TK_IDENT && !ac_is(prev, "return")))
		return 0;
	if (ac_is(prev, ",") && (ac.inner[k] < 0 || !ac_is(&ac.t[ac.inner[k]], "(") || ac_is(next, ";")))
		return 0;
	if (ac_is(prev, "(") && ac_is(next, ")") && (k < 2 || ac.t[k - 2].kind != TK_IDENT || ac_in(&ac.t[k - 2], keywords)))
		return 0;
	return 1;
}

// ac_names holds every loop's variable to its body and every const that bounds a loop to the one place it
// is declared, as ac_read_only says.
static int ac_names(void)
{
	int stack[ADDON_PARENS + ADDON_BLOCKS + 1], sp = 0, done[ADDON_CONSTS] = { 0 };
	for (int i = 0; i < ac.n; i++) { // ac.inner[i] is the bracket round token i, -1 for none
		char c = ac.t[i].kind == TK_PUNCT ? ac.src[ac.t[i].at] : 0;
		if ((c == ')' || c == ']' || c == '}') && sp > 0)
			sp--;
		ac.inner[i] = sp > 0 ? stack[sp - 1] : -1;
		if (c == '(' || c == '[' || c == '{')
			stack[sp++] = i;
	}
	for (int a = 0; a < ac.nl; a++) {
		const struct addon_loop *l = &ac.l[a];
		for (int k = l->open + 1; k < l->end; k++)
			if (ac.t[k].kind == TK_IDENT && ac_same(&ac.t[k], &ac.t[l->var]) && !ac_read_only(k))
				return ac_no(ac.t[k].line, "the loop variable \"%.*s\" is changed or declared again inside its loop",
					     ac_width(&ac.t[k]), ac.src + ac.t[k].at);
	}
	for (int a = 0; a < ac.nl; a++) {
		const int b = ac.l[a].bound;
		if (b < 0 || done[b])
			continue;
		done[b] = 1;
		for (int k = 0; k < ac.n; k++)
			if (ac.t[k].kind == TK_IDENT && k != ac.k[b].at && ac_same(&ac.t[k], &ac.t[ac.k[b].at]) && !ac_read_only(k))
				return ac_no(ac.t[k].line, "the const \"%.*s\" bounds a loop, so it is declared once at the top and only read",
					     ac_width(&ac.t[k]), ac.src + ac.t[k].at);
	}
	return 1;
}

// ac_loops holds each for loop to its one form, weighs them, and sets ac.weight, which is how many times
// each token runs for the loops round it.
static int ac_loops(void)
{
	for (int i = 0; i < ac.n; i++)
		ac.weight[i] = 1;
	for (int i = 0; i < ac.n; i++)
		if (ac.t[i].kind == TK_IDENT && ac_is(&ac.t[i], "for") && !ac_for(i))
			return 0;
	for (int a = 0; a < ac.nl; a++)
		for (int k = ac.l[a].open + 1; k < ac.l[a].end; k++)
			ac.weight[k] = ac_mul(ac.weight[k], ac.l[a].iters);
	if (!ac_names())
		return 0;
	int64_t total = 0;
	for (int a = 0; a < ac.nl; a++)
		total = ac_add(total, ac_mul(ac.weight[ac.l[a].at], ac.l[a].iters));
	if (total > ADDON_LOOP_WEIGHT)
		return ac_no(ac.t[0].line, "the loops weigh %lld, and at most %d is allowed", (long long)total, ADDON_LOOP_WEIGHT);
	return 1;
}

static int64_t ac_fn_cost(struct addon_fn *f);

// ac_defined is whether a function of that name is defined; ac_call what a call of it costs, the dearest
// of its definitions if it is overloaded.
static int ac_defined(const struct addon_tok *name)
{
	for (int q = 0; q < ac.nf; q++)
		if (ac.f[q].open >= 0 && ac_same(&ac.t[ac.f[q].name], name))
			return 1;
	return 0;
}

static int64_t ac_call(const struct addon_tok *name)
{
	int64_t worst = 0;
	for (int q = 0; q < ac.nf; q++)
		if (ac.f[q].open >= 0 && ac_same(&ac.t[ac.f[q].name], name)) {
			int64_t c = ac_fn_cost(&ac.f[q]);
			worst = c > worst ? c : worst;
		}
	return worst;
}

// ac_fn_cost is what a call of the function costs, as the comment at the top of the section says.
static int64_t ac_fn_cost(struct addon_fn *f)
{
	static const char *const heavy[] = { "sin", "cos", "tan", "asin", "acos", "atan", "pow", "exp", "exp2", "log", "log2",
					     "sqrt", "inversesqrt", "normalize", "length", "distance", "mod", NULL };
	static const char *const notcall[] = { "if", "for", "while", "return", "switch", NULL };
	if (f->done)
		return f->cost;
	if (f->busy) {
		ac_no(ac.t[f->name].line, "%.*s calls itself, directly or through another function; recursion is not allowed",
		      ac_width(&ac.t[f->name]), ac.src + ac.t[f->name].at);
		return 0;
	}
	f->busy = 1;
	int64_t sum = 0;
	for (int k = f->open + 1; k < f->close; k++) {
		const struct addon_tok *t = &ac.t[k];
		if (t->kind == TK_OP) {
			sum = ac_add(sum, ac.weight[k]);
		} else if (t->kind == TK_IDENT && k + 1 < ac.n && ac_is(&ac.t[k + 1], "(") && !ac_in(t, notcall)) {
			int64_t unit = 1, builtin = ac_is(t, "texture2D") ? 8 : ac_in(t, heavy) ? 4 : 1;
			if (ac_defined(t)) { // an overload of a built-in's name does not make a call of the built-in cheaper
				unit = ac_call(t);
				unit = builtin > 1 && unit < builtin ? builtin : unit;
			} else {
				unit = builtin;
			}
			sum = ac_add(sum, ac_mul(unit, ac.weight[k]));
		}
	}
	f->busy = 0, f->done = 1, f->cost = sum;
	return sum;
}

static int ac_cost(void)
{
	for (int q = 0; q < ac.nf; q++)
		if (ac.f[q].open >= 0 && ac_is(&ac.t[ac.f[q].name], "shade")) {
			int64_t total = ac_fn_cost(&ac.f[q]);
			if (ac.failed)
				return 0;
			if (total > ADDON_COST_MAX)
				return ac_no(ac.t[ac.f[q].name].line, "the estimated cost is %lld, and at most %d is allowed", (long long)total,
					     ADDON_COST_MAX);
		}
	return 1;
}

// addon_source_ok says whether the text is made of what a program of an add-on's may be, as the comment at
// the top of the section says. It fills why, with a line, when it says no.
static int addon_source_ok(const char *src, size_t n, char *why, size_t room)
{
	if (n > ADDON_SRC_MAX) {
		snprintf(why, room, "the source is over %d bytes", ADDON_SRC_MAX);
		return 0;
	}
	memset(&ac, 0, sizeof(ac));
	ac.src = src, ac.bytes = n, ac.why = why, ac.room = room;
	return ac_raw() && ac_lex() && ac_match() && ac_words() && ac_top() && ac_funcs() && ac_loops() && ac_cost() && !ac.failed;
}

// addon_allowed says whether a linked program has only what an add-on's has: the uniforms and the one
// attribute of the head, the tail and the vertex program, by name, type and size.
static int addon_allowed(GLuint p)
{
	static const struct {
		const char *name;
		GLenum type;
		GLint size;
	} ok[] = {
		{ "rect", GL_FLOAT_VEC4, 1 }, { "panelw", GL_FLOAT, 1 }, { "panelh", GL_FLOAT, 1 },
		{ "rotated", GL_FLOAT, 1 }, { "flip", GL_FLOAT, 1 }, { "size", GL_FLOAT_VEC2, 1 },
		{ "time", GL_FLOAT, 1 }, { "level", GL_FLOAT, 1 }, { "phase", GL_FLOAT, 1 },
		{ "sinceBeat", GL_FLOAT, 1 }, { "sinceFlash", GL_FLOAT, 1 }, { "bands", GL_FLOAT, ADDON_BANDS },
		{ "prm0", GL_FLOAT_VEC4, 1 }, { "prm1", GL_FLOAT_VEC4, 1 }, { "prm2", GL_FLOAT_VEC4, 1 },
		{ "prm3", GL_FLOAT_VEC4, 1 }, { "t0", GL_SAMPLER_2D, 1 }, { "t1", GL_SAMPLER_2D, 1 },
		{ "t2", GL_SAMPLER_2D, 1 }, { "t3", GL_SAMPLER_2D, 1 }, { "tail_fade", GL_FLOAT, 1 },
		{ "gain", GL_FLOAT, 1 }, { "ctm", GL_FLOAT_MAT3, 1 },
	};
	GLint n = 0;
	glGetProgramiv(p, GL_ACTIVE_UNIFORMS, &n);
	for (GLint i = 0; i < n; i++) {
		char name[64];
		GLint size = 0;
		GLenum type = 0;
		glGetActiveUniform(p, i, sizeof(name), NULL, &size, &type, name);
		size_t len = strlen(name);
		if (len > 3 && !strcmp(name + len - 3, "[0]"))
			name[len - 3] = 0;
		int found = 0;
		for (size_t k = 0; k < sizeof(ok) / sizeof(ok[0]) && !found; k++)
			found = !strcmp(name, ok[k].name) && type == ok[k].type && size <= ok[k].size;
		if (!found) {
			snprintf(gl_log, sizeof(gl_log), "the uniform %.40s is not one an add-on's program has", name);
			say("addon: %s", gl_log);
			return 0;
		}
	}
	glGetProgramiv(p, GL_ACTIVE_ATTRIBUTES, &n);
	for (GLint i = 0; i < n; i++) {
		char name[64];
		GLint size = 0;
		GLenum type = 0;
		glGetActiveAttrib(p, i, sizeof(name), NULL, &size, &type, name);
		if (strcmp(name, "pos") || type != GL_FLOAT_VEC2 || size != 1) {
			snprintf(gl_log, sizeof(gl_log), "the attribute %.40s is not one an add-on's program has", name);
			say("addon: %s", gl_log);
			return 0;
		}
	}
	return 1;
}

// addon_program builds an add-on's source for the lift and the color matrix as v says (V_LIFT, V_TONE),
// or 0 with the compiler's complaint in gl_log, which is also so when what it linked has more than it may.
static GLuint addon_program(const char *src, int v)
{
	const char *defs = v & V_LIFT ? (v & V_TONE ? "#define LIFT\n#define TONE\n" : "#define LIFT\n")
				      : (v & V_TONE ? "#define TONE\n" : "");
	size_t n = strlen(defs) + strlen(fs_addon_head) + strlen(src) + strlen(fs_addon_tail) + 1;
	char *fs = malloc(n);
	if (!fs)
		return 0;
	snprintf(fs, n, "%s%s%s%s", defs, fs_addon_head, src, fs_addon_tail);
	GLuint a = shader(GL_VERTEX_SHADER, vs_addon), b = shader(GL_FRAGMENT_SHADER, fs);
	free(fs);
	if (!a || !b) {
		glDeleteShader(a);
		glDeleteShader(b);
		return 0;
	}
	GLuint p = glCreateProgram();
	glAttachShader(p, a);
	glAttachShader(p, b);
	glBindAttribLocation(p, 0, "pos");
	glLinkProgram(p);
	glDeleteShader(a);
	glDeleteShader(b);
	GLint ok;
	glGetProgramiv(p, GL_LINK_STATUS, &ok);
	if (!ok) {
		glGetProgramInfoLog(p, sizeof(gl_log), NULL, gl_log);
		say("link: %s", gl_log);
		glDeleteProgram(p);
		return 0;
	}
	if (!addon_allowed(p)) {
		glDeleteProgram(p);
		return 0;
	}
	return p;
}

static int num_ok(float x) { return x == x && x - x == 0; }

// addon_in_ok holds a request's numbers to what they may be, and puts the finite ones that are over in
// range: a number that is not a number, a phase that is not 0 to 4 whole, a number meant to be 0 that is not
// refuse it all.
static int addon_in_ok(struct addon_in *in)
{
	float *f = (float *)in;
	for (size_t i = 0; i < ADDON_FLOATS; i++)
		if (!num_ok(f[i]))
			return 0;
	if (in->phase < 0 || in->phase > 4 || in->phase != (float)(int)in->phase)
		return 0;
	if (in->reserved0 != 0 || in->reserved1 != 0 || in->bands[ADDON_BANDS] != 0 || in->bands[ADDON_BANDS + 1] != 0)
		return 0;
#define CLAMP(x, lo, hi) ((x) < (lo) ? (lo) : (x) > (hi) ? (hi) : (x))
	in->time = CLAMP(in->time, 0, ADDON_AGE_MAX);
	in->since_beat = CLAMP(in->since_beat, 0, ADDON_AGE_MAX);
	in->since_flash = CLAMP(in->since_flash, 0, ADDON_AGE_MAX);
	in->level = CLAMP(in->level, 0, 1);
	in->fade = CLAMP(in->fade, 0, 1);
	for (int i = 0; i < ADDON_BANDS; i++)
		in->bands[i] = CLAMP(in->bands[i], 0, 1);
	for (int i = 0; i < ADDON_PARAMS; i++)
		in->prm[i] = CLAMP(in->prm[i], -1000, 1000);
#undef CLAMP
	return 1;
}

// addon_bind makes prog, an add-on's program, ready to draw the look in hand (g.ad_in over the rectangle g.ad_x0
// to g.ad_y1, and the pictures g.ad_reads) at the times tm, sb and sf: its numbers and its pictures, and
// nothing of the canvas. The check of a shader (--check-shader) draws with it too, on a picture of its own.
static void addon_bind(GLuint prog, float tm, float sb, float sf)
{
	if (!g.ad_dummy) {
		static const uint8_t clear[4];
		g.ad_dummy = texture();
		glTexImage2D(GL_TEXTURE_2D, 0, GL_RGBA, 1, 1, 0, GL_RGBA, GL_UNSIGNED_BYTE, clear);
	}
	const struct addon_in *in = &g.ad_in;
	glUseProgram(prog);
	// Nothing of the canvas is bound: unit 0 and each of the program's pictures it does not read are one
	// clear pixel.
	glActiveTexture(GL_TEXTURE0);
	glBindTexture(GL_TEXTURE_2D, g.ad_dummy);
	for (uint32_t i = 0; i < ADDON_TEXS; i++) {
		char name[4] = { 't', '0' + i, 0 };
		glActiveTexture(GL_TEXTURE1 + i);
		glBindTexture(GL_TEXTURE_2D, g.ad_reads >> (ADDON_TEX0 + i) & 1 ? g.fx_tex[ADDON_TEX0 + i] : g.ad_dummy);
		glUniform1i(glGetUniformLocation(prog, name), 1 + i);
	}
	glActiveTexture(GL_TEXTURE0);
	glUniform4f(glGetUniformLocation(prog, "rect"), g.ad_x0, g.ad_y0, g.ad_x1, g.ad_y1);
	glUniform1f(glGetUniformLocation(prog, "rotated"), g.rotated);
	panel_uniforms(prog);
	glUniform2f(glGetUniformLocation(prog, "size"), g.ad_x1 - g.ad_x0, g.ad_y1 - g.ad_y0);
	glUniform1f(glGetUniformLocation(prog, "time"), tm);
	glUniform1f(glGetUniformLocation(prog, "level"), in->level);
	glUniform1f(glGetUniformLocation(prog, "phase"), in->phase);
	glUniform1f(glGetUniformLocation(prog, "sinceBeat"), sb);
	glUniform1f(glGetUniformLocation(prog, "sinceFlash"), sf);
	glUniform1f(glGetUniformLocation(prog, "tail_fade"), in->fade);
	glUniform1fv(glGetUniformLocation(prog, "bands"), ADDON_BANDS, in->bands);
	glUniform4f(glGetUniformLocation(prog, "prm0"), in->prm[0], in->prm[1], in->prm[2], in->prm[3]);
	glUniform4f(glGetUniformLocation(prog, "prm1"), in->prm[4], in->prm[5], in->prm[6], in->prm[7]);
	glUniform4f(glGetUniformLocation(prog, "prm2"), in->prm[8], in->prm[9], in->prm[10], in->prm[11]);
	glUniform4f(glGetUniformLocation(prog, "prm3"), in->prm[12], in->prm[13], in->prm[14], in->prm[15]);
}

// ---- the meter of an add-on's draws ----
//
// A program is let to draw as long as it keeps to what the Show 8 can spare (echod's own canvas, the clock and
// an alarm are drawn by the same GPU, in the same process), and this is where it is held to that, whatever the
// check of its shader (--check-shader) found: its draw is timed, glFinish to glFinish, each time it is drawn,
// by this process, not echod. Two thresholds, each its program's own (struct addon_meter):
//
//   - soft: ADDON_SLOW_COUNT of its last ADDON_SLOW_WINDOW draws took more than ADDON_BUDGET_US;
//   - hard: one draw took more than ADDON_HARD_US. The GPU is then asked for a 1x1 picture of a color known
//     beforehand (alive_probe), and should it not give it, this process ends (70, as the kbase patch does),
//     which echod sees and draws on the cores for.
//
// Either way the program is unloaded, and no longer drawn by itself: the reply of the request that did it
// says so (ADDON_F_*), and so does that of any that asks for the program after, which is refused (ECANCELED).
// A program's first draw is timed and told but counts for neither: the driver builds the draw's own state
// then, which says nothing of the program (the check of the shader ran it before, and the kernel's own job
// timeout is behind this).
//
// Test builds only (-DTECHO5_GPU_TEST): TECHO5_GPU_SLOW=<us>[@<time>] has each draw of a program wait that many
// microseconds more, inside the timed part, when the program's time is at least <time> seconds (0: all);
// TECHO5_GPU_PROBE_FAIL set has alive_probe say the GPU did not answer; TECHO5_GPU_NOMETER set has the meter let go of
// no program (a test of something else is not to depend on how busy the machine is); TECHO5_GPU_NOBUDGET set has the
// surfaces' budget (below) off.

#ifdef TECHO5_GPU_TEST
static void test_slow(float tm)
{
	const char *s = getenv("TECHO5_GPU_SLOW");
	if (!s)
		return;
	char *at = NULL;
	double us = strtod(s, &at), from = *at == '@' ? strtod(at + 1, NULL) : 0;
	if (us > 0 && tm >= from)
		usleep((useconds_t)us);
}
#define TEST_SLOW(tm) test_slow(tm)
#else
#define TEST_SLOW(tm) ((void)0)
#endif

// meter_note takes one draw of m's program, us microseconds, and says which thresholds it reached now.
static uint32_t meter_note(struct addon_meter *m, double us)
{
	m->last_us = us >= (1 << 24) - 1 ? (1 << 24) - 1 : us < 0 ? 0 : (uint32_t)us;
	if (m->draws++ == 0)
		return 0;
#ifdef TECHO5_GPU_TEST
	if (getenv("TECHO5_GPU_NOMETER"))
		return 0;
#endif
	m->slow = (m->slow << 1 | (us > ADDON_BUDGET_US)) & (uint32_t)((1ull << ADDON_SLOW_WINDOW) - 1);
	uint32_t f = 0;
	if (us > ADDON_HARD_US)
		f |= ADDON_F_HARD;
	else if (__builtin_popcount(m->slow) >= ADDON_SLOW_COUNT)
		f |= ADDON_F_SLOW;
	m->flags |= f;
	return f;
}

// meter_word is what a reply's a[2] says of m.
static uint32_t meter_word(const struct addon_meter *m)
{
	return m->flags | m->last_us << ADDON_LAST_SHIFT;
}

static const char *fs_probe =
	"precision mediump float;\n"
	"void main() { gl_FragColor = vec4(0.25, 0.5, 0.75, 1.0); }\n";

// alive_probe is whether the GPU still draws: a 1x1 picture of a color it is read back as. It makes the
// context's framebuffer something else, so the caller makes the panel its target again.
static int alive_probe(void)
{
#ifdef TECHO5_GPU_TEST
	if (getenv("TECHO5_GPU_PROBE_FAIL"))
		return 0;
#endif
	GLuint prog = program(vs_quad, "", fs_probe), tex, fbo;
	if (!prog)
		return 0;
	glGenTextures(1, &tex);
	glBindTexture(GL_TEXTURE_2D, tex);
	glTexImage2D(GL_TEXTURE_2D, 0, GL_RGBA, 1, 1, 0, GL_RGBA, GL_UNSIGNED_BYTE, NULL);
	glGenFramebuffers(1, &fbo);
	glBindFramebuffer(GL_FRAMEBUFFER, fbo);
	glFramebufferTexture2D(GL_FRAMEBUFFER, GL_COLOR_ATTACHMENT0, GL_TEXTURE_2D, tex, 0);
	uint8_t px[4] = { 0 };
	int ok = glCheckFramebufferStatus(GL_FRAMEBUFFER) == GL_FRAMEBUFFER_COMPLETE;
	if (ok) {
		glViewport(0, 0, 1, 1);
		glDisable(GL_SCISSOR_TEST);
		glDisable(GL_BLEND);
		glUseProgram(prog);
		glUniform1f(glGetUniformLocation(prog, "flip"), 0);
		quad();
		glReadPixels(0, 0, 1, 1, GL_RGBA, GL_UNSIGNED_BYTE, px);
		ok = glGetError() == GL_NO_ERROR && abs(px[0] - 64) <= 2 && abs(px[1] - 128) <= 2 && abs(px[2] - 191) <= 2 && px[3] == 255;
	}
	glBindFramebuffer(GL_FRAMEBUFFER, 0);
	glDeleteFramebuffers(1, &fbo);
	glDeleteTextures(1, &tex);
	glDeleteProgram(prog);
	return ok;
}

static void sf_unloaded(uint32_t slot);

// addon_unload lets slot's program go: its source and everything built of it. A look in hand that was its
// is not drawn again, nor is a surface of the frame in hand (see "add-on surfaces"); the others go on.
static void addon_unload(uint32_t slot)
{
	for (int v = 0; v < 4; v++)
		if (g.fx_prog[slot][v]) {
			glDeleteProgram(g.fx_prog[slot][v]);
			g.fx_prog[slot][v] = 0;
		}
	free(g.fx_src[slot]);
	g.fx_src[slot] = NULL;
	if (g.ad_live && g.ad_slot == slot) {
		g.ad_live = 0;
		g.fx_every = 0;
	}
	sf_unloaded(slot);
}

// addon_times are the numbers' times of a look asked for at t0 (a self-drawn look's clock), as they are now: they
// go on from the request, never far (it is drawn again for ADDON_FOR_MAX ms at most), so one turn round the hour
// is all they can need.
static void addon_times(const struct addon_in *in, double t0, float *tm, float *sb, float *sf)
{
	float el = (float)((now_ms() - t0) / 1000);
	el = el < 0 ? 0 : el > 1 ? 1 : el;
	*tm = in->time + el;
	if (*tm >= ADDON_AGE_MAX)
		*tm -= ADDON_AGE_MAX;
	*sb = in->since_beat + el, *sf = in->since_flash + el;
	*sb = *sb > ADDON_AGE_MAX ? ADDON_AGE_MAX : *sb;
	*sf = *sf > ADDON_AGE_MAX ? ADDON_AGE_MAX : *sf;
}

// addon_timed draws prog, an add-on's program, for the look in g.ad_in over g.ad_x0 to g.ad_y1 (drawn over what is on
// the panel, and nowhere else), and says in *us how long the draw took. The errno, or 0.
static int addon_timed(GLuint prog, float tm, float sb, float sf, double *us)
{
	addon_bind(prog, tm, sb, sf);
	// The rectangle in the panel's pixels, for the scissor: GL counts the window's rows from the bottom
	// where the panel's top is the window's (DRM), and from the top on the framebuffer's page.
	uint32_t px0 = g.ad_x0, px1 = g.ad_x1, py0 = g.ad_y0, py1 = g.ad_y1;
	if (g.rotated) {
		px0 = g.pw - g.ad_y1, px1 = g.pw - g.ad_y0;
		py0 = g.ad_x0, py1 = g.ad_x1;
	}
	px1 = px1 > g.pw ? g.pw : px1;
	py1 = py1 > g.ph ? g.ph : py1;
	if (px0 >= px1 || py0 >= py1)
		return -EINVAL;
	glEnable(GL_SCISSOR_TEST);
	glScissor(px0, g.fb >= 0 ? py0 : g.ph - py1, px1 - px0, py1 - py0);
	glEnable(GL_BLEND);
	glBlendFunc(GL_ONE, GL_ONE_MINUS_SRC_ALPHA);
	// The draw alone is timed, not the page flip after it (which waits for the panel's vblank): what was
	// queued before it is finished first, so that it is not charged to this program.
	glFinish();
	double t0 = now_ms();
	quad();
	glFinish();
	TEST_SLOW(tm);
	*us = (now_ms() - t0) * 1000;
	glDisable(GL_BLEND);
	glDisable(GL_SCISSOR_TEST);
	return glGetError() == GL_NO_ERROR ? 0 : -EIO;
}

// addon_judge takes one draw of slot's program, us microseconds, into its meter, and does what the meter says: a
// program over a threshold is unloaded, and one over the hard one has the GPU asked whether it still answers. The
// errno (the panel could not be made the target again), or 0.
static int addon_judge(uint32_t slot, double us)
{
	uint32_t tripped = meter_note(&g.ad_meter[slot], us);
	if (tripped) {
		say("add-on program %u unloaded: a draw took %.1f ms, %s", slot, us / 1000,
		    tripped & ADDON_F_HARD ? "over the hard threshold" : "the soft threshold was reached");
		addon_unload(slot);
		if (tripped & ADDON_F_HARD) {
			if (!alive_probe()) {
				say("the GPU did not answer after a draw of %.1f ms: ending", us / 1000);
				_exit(70);
			}
			if (panel())
				return -EIO;
		}
	}
	return 0;
}

// addon_draw draws the canvas as it is, then the look in hand over its rectangle, and shows it.
static int addon_draw(void)
{
	if (panel())
		return -EIO;
	if (!draw_canvas(0, 0, 0, g.cw, g.ch))
		return -EINVAL;
	GLuint prog = fx_program(g.ad_slot);
	if (!prog || g.fx_pass[g.ad_slot] != 3)
		return -EINVAL;
	float tm, sb, sf;
	double us;
	addon_times(&g.ad_in, g.ad_t0, &tm, &sb, &sf);
	int err = addon_timed(prog, tm, sb, sf, &us);
	if (err)
		return err;
	if ((err = addon_judge(g.ad_slot, us)))
		return err;
	return show();
}

static int addon_again(void)
{
	return addon_draw();
}

static int addon_present(struct req *r, int *fd, struct rep *out)
{
	uint32_t flags = r->a[0], slot = r->a[1], reads = r->a[6], every = r->a[4], dur = r->a[5];
	uint32_t x0 = r->a[2] & 0xffff, y0 = r->a[2] >> 16, x1 = r->a[3] & 0xffff, y1 = r->a[3] >> 16;
	if (!g.open)
		return -ENODEV;
	if (slot >= ADDON_SLOT0 && slot < FX_PROGRAMS && !g.fx_src[slot] && g.ad_meter[slot].flags) {
		// The program was let go for being slow (see the meter): said so, with what the meter saw.
		out->a[2] = meter_word(&g.ad_meter[slot]);
		return -ECANCELED;
	}
	if ((flags & ~1u) || slot < ADDON_SLOT0 || slot >= FX_PROGRAMS || !g.fx_src[slot] || g.fx_pass[slot] != 3)
		return -EINVAL;
	if (reads & ~(((1u << ADDON_TEXS) - 1) << ADDON_TEX0))
		return -EINVAL;
	for (uint32_t i = ADDON_TEX0; i < ADDON_TEX0 + ADDON_TEXS; i++)
		if ((reads >> i & 1) && !g.fx_tex[i])
			return -EINVAL;
	if (x0 >= x1 || y0 >= y1 || x1 > g.cw || y1 > g.ch || x1 - x0 > ADDON_SIDE_MAX || y1 - y0 > ADDON_SIDE_MAX)
		return -EINVAL;
	int err = shm_take(&g.ad_mem, fd, sizeof(struct addon_in));
	if (err)
		return err;
	// A copy, held to what it may be, which is what is drawn whatever the buffer holds next.
	struct addon_in in;
	memcpy(&in, g.ad_mem.p, sizeof(in));
	if (!addon_in_ok(&in))
		return -EINVAL;
	if (panel())
		return -EIO;
	// A kept canvas is one this helper has: a new helper's texture is empty, whatever echod kept.
	if (!(flags & 1) || !g.canvas_has)
		canvas_take();
	if (every) {
		every = every < ADDON_EVERY_MIN ? ADDON_EVERY_MIN : every;
		dur = dur > ADDON_FOR_MAX ? ADDON_FOR_MAX : dur;
	} else {
		dur = 0;
	}
	g.ad_in = in;
	g.ad_slot = slot, g.ad_reads = reads;
	g.ad_x0 = x0, g.ad_y0 = y0, g.ad_x1 = x1, g.ad_y1 = y1;
	g.ad_t0 = now_ms();
	g.canvas_shown = 0; // the panel shows more than the canvas: the lift does not draw it again
	g.fx_t0 = g.ad_t0;
	g.fx_every = every;
	g.fx_until = g.ad_t0 + dur;
	g.ad_live = 1;
	// The frame is this look's alone: no surfaces, given or in hand, go with it.
	memset(g.sf_pend, 0, sizeof(g.sf_pend)), memset(g.sf, 0, sizeof(g.sf));
	g.sf_npend = g.sf_n = g.sf_plain = g.sf_fresh = 0;
	g.sf_every = 0;
	out->a[0] = every, out->a[1] = dur;
	err = addon_draw();
	if (err)
		g.fx_every = 0; // refused: it is not drawn again by itself either
	out->a[2] = meter_word(&g.ad_meter[slot]);
	return err;
}
// ---- end of add-on looks ----

// ---- add-on surfaces ----
//
// Small looks of add-ons (rain beside the temperature), up to SURF_MAX at a time, drawn over a frame that is not
// theirs: OP_FX_SURFACE gives each one, one request each, for the next frame, as OP_FX_ITEMS gives items, and
// the next OP_FX_PRESENT (its ring and its items first) or OP_PRESENT (the canvas alone) draws them over its
// picture, then shows it. Each is what OP_FX_ADDON draws, the same class of program (OP_FX_PROGRAM's 3), the same
// head and tail, the same scissor to its rectangle, no canvas to read; what is new is
//
//   - they do not overlap (edges may touch), and cover SURF_PIXELS_MAX pixels together at most, so that the
//     work of the GPU is bounded by what is asked and not only by how long a draw takes;
//   - the frame in hand is drawn again by itself for the surfaces that move (every at least ADDON_EVERY_MIN, for at
//     most ADDON_FOR_MAX after the request, each its own), on the clock of the ring's where there is one: the ring
//     is never drawn less often for them. A surface whose time is over is no longer drawn by those redraws, and a
//     frame given no new request has none left after ADDON_FOR_MAX;
//   - each program is held to the meter as before (its own draws, the soft and the hard threshold), and all the
//     surfaces of a frame together to a budget, SURF_BUDGET_US of draws. Draws are not left half done, and a
//     surface that is not drawn cannot keep its last picture (the frame is drawn from the canvas again, and the
//     GPU holds nothing of it), so what is over the budget is left out of the frame whole, and the record says so:
//     the surface is SF_SKIPPED, and what is under it shows. They go in an order that is fair: the one left out
//     the most frames in a row first, then by slot. The first of them is always drawn (so one is never left out
//     for good), and one is left out when its program's last draw and what the frame's surfaces have used would
//     pass the budget. The draws are timed one by one (glFinish to glFinish, as the meter does), the frame's own
//     work before them is finished first and not charged to them. The ring and the items are drawn first, whole,
//     and never wait for a surface;
//   - a program let go (the meter, or taken away) takes its surfaces out of the frame, and nothing else: the
//     others and the ring are drawn on, and a request for a surface of a program let go is refused (ECANCELED,
//     with the meter's word) while the others of the frame are given as asked.
//
// What the frame did with each surface slot is in the reply that drew it (not in the redraws by itself, which
// have no reply): three records of two words in the reply's text, little-endian, a slot each: the program's meter
// flags (ADDON_F_*) with the surface's own draw in microseconds above them (the program's last when it was not
// drawn), then the surface's SF_* state with the redraws by itself that left it out since a request told, above
// it. A slot not in the frame says SF_NONE.

// sf_clock sets the clock of the frame in hand's surfaces: how often it is drawn again for them, and until when.
static void sf_clock(void)
{
	double now = now_ms(), every = 0, until = 0;
	for (int i = 0; i < SURF_MAX; i++) {
		const struct surface *s = &g.sf[i];
		if (!s->used || s->off || !s->every || now >= s->t0 + s->dur)
			continue;
		if (!every || s->every < every)
			every = s->every;
		if (s->t0 + s->dur > until)
			until = s->t0 + s->dur;
	}
	g.sf_every = every, g.sf_until = until;
}

// sf_unloaded takes the surfaces of the frame in hand that are slot's program's out of it.
static void sf_unloaded(uint32_t slot)
{
	for (int i = 0; i < SURF_MAX; i++)
		if (g.sf[i].used && g.sf[i].prog == slot)
			g.sf[i].off = 1;
	sf_clock();
}

// sf_take makes the surfaces given the frame's own, for a frame asked for now, and drops the last frame's. What was
// not given is none: a frame with no surface has none.
static void sf_take(void)
{
	double now = now_ms();
	memset(g.sf, 0, sizeof(g.sf));
	g.sf_n = 0;
	for (int i = 0; i < SURF_MAX; i++) {
		if (!g.sf_pend[i].used) {
			g.sf_streak[i] = g.sf_skips[i] = 0;
			continue;
		}
		g.sf[i] = g.sf_pend[i];
		g.sf[i].t0 = now;
		g.sf_n++;
	}
	memset(g.sf_pend, 0, sizeof(g.sf_pend));
	g.sf_npend = 0;
	g.sf_fresh = g.sf_n > 0;
	sf_clock();
}

// sf_budget_on is whether the frame's surfaces are held to the budget; a test build can have it not (the negative
// control of the test that shows it holds).
static int sf_budget_on(void)
{
#ifdef TECHO5_GPU_TEST
	if (getenv("TECHO5_GPU_NOBUDGET"))
		return 0;
#endif
	return 1;
}

// surfaces_draw draws the surfaces of the frame in hand over the panel as it is, in the fair order, held to the
// budget. The errno of a draw that failed, or 0: a surface that was left out or has no program is not one.
static int surfaces_draw(void)
{
	int fresh = g.sf_fresh, order[SURF_MAX], n = 0;
	double now = now_ms();
	g.sf_fresh = 0;
	for (int i = 0; i < SURF_MAX; i++)
		if (g.sf[i].used && (fresh || now < g.sf[i].t0 + g.sf[i].dur))
			order[n++] = i;
	g.sf_ndraw = n;
	if (!n)
		return 0;
	// The longest left out first, then the lowest slot: an insertion sort of at most SURF_MAX.
	for (int a = 1; a < n; a++) {
		int v = order[a], b = a;
		while (b > 0 && g.sf_streak[order[b - 1]] < g.sf_streak[v]) {
			order[b] = order[b - 1];
			b--;
		}
		order[b] = v;
	}
	glFinish(); // what the frame has drawn so far is not the first surface's time
	int budget = sf_budget_on(), drawn = 0;
	double spent = 0;
	for (int k = 0; k < n; k++) {
		int i = order[k];
		struct surface *s = &g.sf[i];
		if (s->off || !g.fx_src[s->prog] || g.fx_pass[s->prog] != 3) {
			s->off = 1, s->state = SF_GONE, g.sf_streak[i] = 0;
			continue;
		}
		// A program's first draw says nothing of it (the driver builds its state then: the meter counts it for
		// nothing, and so does this): it is not charged, and it is not what the next is guessed from.
		const struct addon_meter *m = &g.ad_meter[s->prog];
		int known = m->draws > 0;
		uint32_t last = m->draws > 1 ? m->last_us : 0;
		if (drawn && budget && spent + last > SURF_BUDGET_US) {
			s->state = SF_SKIPPED, s->us = last;
			g.sf_streak[i]++;
			if (!fresh && g.sf_skips[i] < 0xffffff)
				g.sf_skips[i]++;
			continue;
		}
		GLuint prog = fx_program(s->prog);
		if (!prog) {
			s->off = 1, s->state = SF_GONE, g.sf_streak[i] = 0;
			continue;
		}
		g.ad_in = s->in, g.ad_reads = s->reads;
		g.ad_x0 = s->x0, g.ad_y0 = s->y0, g.ad_x1 = s->x1, g.ad_y1 = s->y1;
		float tm, sb, sf;
		double us;
		addon_times(&s->in, s->t0, &tm, &sb, &sf);
		int err = addon_timed(prog, tm, sb, sf, &us);
		if (err)
			return err;
		drawn++, spent += known ? us : 0;
		g.sf_streak[i] = 0;
		s->state = SF_DRAWN;
		s->us = us >= (1 << 24) - 1 ? (1 << 24) - 1 : (uint32_t)us;
		if ((err = addon_judge(s->prog, us)))
			return err;
	}
	sf_clock(); // one with no program is no longer a reason to draw the frame again
	return 0;
}

// sf_report puts what the frame's surfaces went through in the reply that drew it (see above).
static void sf_report(struct rep *out)
{
	for (int i = 0; i < SURF_MAX; i++) {
		uint32_t w[2] = { 0, SF_NONE };
		const struct surface *s = &g.sf[i];
		if (s->used) {
			w[0] = (g.ad_meter[s->prog].flags & 0xff) | s->us << ADDON_LAST_SHIFT;
			w[1] = s->state | g.sf_skips[i] << SURF_SKIP_SHIFT;
			g.sf_skips[i] = 0;
		}
		memcpy(out->text + 8 * i, w, sizeof(w));
	}
}

// sf_plain_draw draws the canvas, then the surfaces over it, and shows it: a frame with no program of its own.
static int sf_plain_draw(void)
{
	if (panel())
		return -EIO;
	if (!draw_canvas(0, 0, 0, g.cw, g.ch))
		return -EINVAL;
	int fresh = g.sf_fresh, err = surfaces_draw();
	if (err)
		return err;
	// Drawn again by itself and every surface's time has run out since the last draw: the frame on the panel, with them
	// in it, stays as it is (a frame over a ring has to be drawn whole, and has none left, but this one has not).
	if (!fresh && !g.sf_ndraw)
		return 0;
	if (!(err = show()))
		g.fx_flip = now_ms();
	return err;
}

// sf_present is OP_PRESENT with surfaces given: the canvas copied (present did), and a frame of it and them.
static int sf_present(struct rep *out)
{
	g.canvas_shown = 0; // the panel shows more than the canvas: the lift does not draw it again
	g.ad_live = 0;
	g.sf_plain = 1;
	sf_take();
	int err = sf_plain_draw();
	if (err)
		g.sf_every = 0; // refused: it is not drawn again by itself either
	sf_report(out);
	return err;
}

// surface_add is OP_FX_SURFACE: one surface for the next frame, held to what a look may be (addon_present) and to what
// surfaces together may be. What it refuses is told by the errno: ENOSPC more than SURF_MAX, EEXIST a slot given
// twice, EBUSY a rectangle that overlaps another's, E2BIG more pixels than SURF_PIXELS_MAX in all, ECANCELED a
// program the meter let go, EINVAL anything else (a slot, a program, a rectangle, textures, numbers).
static int surface_add(struct req *r, int *fd, struct rep *out)
{
	uint32_t req = r->a[0], idx = req & 0xff, slot = r->a[1], reads = r->a[6], every = r->a[4], dur = r->a[5];
	uint32_t x0 = r->a[2] & 0xffff, y0 = r->a[2] >> 16, x1 = r->a[3] & 0xffff, y1 = r->a[3] >> 16;
	if (req & ~(0xffu | SURF_REQ_CLEAR))
		return -EINVAL;
	if (req & SURF_REQ_CLEAR) {
		if (req != SURF_REQ_CLEAR)
			return -EINVAL;
		memset(g.sf_pend, 0, sizeof(g.sf_pend));
		g.sf_npend = 0;
		out->a[0] = SURF_MAX, out->a[1] = SURF_PIXELS_MAX, out->a[2] = SURF_BUDGET_US;
		return 0;
	}
	if (!g.open)
		return -ENODEV;
	if (slot >= ADDON_SLOT0 && slot < FX_PROGRAMS && !g.fx_src[slot] && g.ad_meter[slot].flags) {
		// The program was let go for being slow (see the meter): said so, with what the meter saw.
		out->a[2] = meter_word(&g.ad_meter[slot]);
		return -ECANCELED;
	}
	if (g.sf_npend >= SURF_MAX)
		return -ENOSPC;
	if (idx >= SURF_MAX)
		return -EINVAL;
	if (g.sf_pend[idx].used)
		return -EEXIST;
	if (slot < ADDON_SLOT0 || slot >= FX_PROGRAMS || !g.fx_src[slot] || g.fx_pass[slot] != 3)
		return -EINVAL;
	if (reads & ~(((1u << ADDON_TEXS) - 1) << ADDON_TEX0))
		return -EINVAL;
	for (uint32_t i = ADDON_TEX0; i < ADDON_TEX0 + ADDON_TEXS; i++)
		if ((reads >> i & 1) && !g.fx_tex[i])
			return -EINVAL;
	if (x0 >= x1 || y0 >= y1 || x1 > g.cw || y1 > g.ch || x1 - x0 > ADDON_SIDE_MAX || y1 - y0 > ADDON_SIDE_MAX)
		return -EINVAL;
	uint64_t pixels = (uint64_t)(x1 - x0) * (y1 - y0);
	for (int i = 0; i < SURF_MAX; i++) {
		const struct surface *o = &g.sf_pend[i];
		if (!o->used)
			continue;
		if (x0 < o->x1 && o->x0 < x1 && y0 < o->y1 && o->y0 < y1)
			return -EBUSY;
		pixels += (uint64_t)(o->x1 - o->x0) * (o->y1 - o->y0);
	}
	if (pixels > SURF_PIXELS_MAX)
		return -E2BIG;
	int err = shm_take(&g.sf_mem[idx], fd, sizeof(struct addon_in));
	if (err)
		return err;
	struct surface s = { .used = 1, .prog = slot, .reads = reads, .x0 = x0, .y0 = y0, .x1 = x1, .y1 = y1 };
	memcpy(&s.in, g.sf_mem[idx].p, sizeof(s.in)); // a copy, held to what it may be, whatever the buffer holds next
	if (!addon_in_ok(&s.in))
		return -EINVAL;
	s.every = every ? (every < ADDON_EVERY_MIN ? ADDON_EVERY_MIN : every) : 0;
	s.dur = dur > ADDON_FOR_MAX ? ADDON_FOR_MAX : dur;
	g.sf_pend[idx] = s;
	g.sf_npend++;
	out->a[0] = s.every, out->a[1] = s.dur, out->a[2] = meter_word(&g.ad_meter[slot]);
	return 0;
}
// ---- end of add-on surfaces ----

// ---- the check of an add-on's shader: techo5-gpu --check-shader ----
//
// echod runs this once for a source before the source goes to the process that draws the screen (echod's
// gpu/check.go), as a process of its own and as a user that owns nothing, so that what a compiler or a driver
// does with a source made to hurt them (crash, hang, eat memory) happens here and ends here, with a time limit
// echod holds it to. It takes no card and no DRM master (the GPU's render node, or none and EGL's own
// choice), makes no window and shows nothing: it checks the source, builds the program, and draws it
// into a picture of its own, timed, for the numbers a look is given across what they may be.
//
// What it is given, on its standard input, text and then the source's bytes:
//
//	techo5-check-shader 1\n
//	side <w> <h>\n			the picture's size, at most ADDON_SIDE_MAX each
//	limit <median_us> <max_us> <total_ms>\n	what it is held to (see below)
//	source <n>\n<n bytes>
//
// and what it says, one line on its standard output, tab-separated: a verdict (ok, refused, slow, failed), then
// key=value fields. typical_us and max_us are the typical (the median of the combinations' times) and the
// highest of them, each time with the program's own part only (an empty program's time is taken off), idle_us
// that time taken off, draws how many draws were timed, and last the renderer's name, as GL names it, which the
// reader compares with the screen's own helper's, whose GPU it is to be, and node=, how it came by the GPU:
// "given" (the render node was given as an open descriptor, CHECK_NODE_ENV), "opened" (it opened one itself) or
// "none". detail is the reason, one short line.
//
// The check runs as a user that may open no render node of its own when the node is root's alone (the Echo's
// is): echod, which is root, opens it and gives that one descriptor (at 3, the number in TECHO5_CHECK_NODE_FD).
// It is the only one besides 0, 1 and 2: the process closes every other it was started with, first thing. It is
// taken only if it is a render node.
//
//	exit 0   ok        the source is within the rules, builds, and its draws are fast enough
//	exit 2   failed    the request is not one (detail says what): nothing was checked
//	exit 10  refused   the source is not what an add-on's program may be: detail is the line and the rule, as
//	                   the loader says it (it is the same function, addon_source_ok)
//	exit 11  refused   the compiler or the linker would not take it, or its program has what it may not
//	exit 12  slow      typical_us over the median limit, max_us over the max limit, or the draws took longer
//	                   than total_ms together (limit= says which)
//	exit 13  failed    no GL to draw with, or the draws gave a GL error
//
// A process that crashes, hangs or is killed says nothing: that is the reader's verdict, from the time limit
// and the exit status. It ends itself by SIGALRM should nothing end it first.
//
// The draws are the grid time x level x phase of CHECK_*, CHECK_RUNS each (the middle one counts, so a single
// slow draw of a busy machine is not the program's), after CHECK_WARMUP not counted, over a picture of the
// size asked for, with 0.5 for each param, level for each band, four pictures of noise to read, and the same
// head, tail, vertex program and blend as the screen's own. The program's text is addon_program's, as the
// loader makes it, built in each of its four variants (the lift and the color matrix that may come on later).

#define CHECK_WARMUP 2
#define CHECK_RUNS 3
#define CHECK_PHASES 5
#define CHECK_IDLE_RUNS 15
#define CHECK_TEX_SIDE 256
#define CHECK_IN_MAX (2 * ADDON_SRC_MAX + 512)	// a source over ADDON_SRC_MAX is the rules' to refuse, not the reading's, up to here
#define CHECK_US_MAX 1000000	// what limit may say, microseconds
#define CHECK_TOTAL_MS_MAX 60000
#define CHECK_ALARM_S 120	// SIGALRM after this long
enum { CHECK_OK = 0, CHECK_INPUT = 2, CHECK_SOURCE = 10, CHECK_COMPILE = 11, CHECK_SLOW = 12, CHECK_GL = 13 };

static const float check_times[] = { 0, 0.37f, 1.3f, 7.9f, 61, 3599 };
static const float check_levels[] = { 0, 0.5f, 1 };
#define CHECK_COMBOS ((int)(sizeof(check_times) / sizeof(check_times[0])) * (int)(sizeof(check_levels) / sizeof(check_levels[0])) * CHECK_PHASES)

// check_plain puts spaces for the bytes that are not printable ASCII, tabs and line ends among them: what is
// said is one line of tab-separated fields, and a compiler's complaint may hold anything.
static void check_plain(char *s)
{
	for (; *s; s++)
		if ((unsigned char)*s < 0x20 || (unsigned char)*s >= 0x7f)
			*s = ' ';
}

// check_node_name says how the context's device was come by, for the line it says (node=): the descriptor
// echod gave ("given"), a render node it opened itself ("opened"), or "none" (what EGL chose with no window system,
// or nothing yet).
static const char *check_node_name = "none";

// check_end says the one line and ends the process, the renderer's name and node= last. extra is the fields
// after the verdict, already tab-separated, and holds nothing a reader could take for a field (check_reason).
static void __attribute__((noreturn)) check_end(int code, const char *verdict, const char *fmt, ...)
{
	char extra[400], gpu[64];
	va_list ap;
	va_start(ap, fmt);
	vsnprintf(extra, sizeof(extra), fmt, ap);
	va_end(ap);
	snprintf(gpu, sizeof(gpu), "%s", g.gpu);
	check_plain(gpu);
	printf("%s%s%s\trenderer=%s\tnode=%s\n", verdict, *extra ? "\t" : "", extra, gpu, check_node_name);
	fflush(stdout);
	_exit(code); // not exit: nothing of GL's teardown is waited for
}

// check_reason is a complaint (the compiler's, the checker's) as one short line, for detail=.
static void check_reason(char *out, size_t room, const char *why)
{
	snprintf(out, room, "%.111s", why);
	size_t n = strlen(out);
	while (n && (out[n - 1] == '\n' || out[n - 1] == '\r'))
		out[--n] = 0;
	check_plain(out);
}

// check_read reads the request. It ends the process on one that is not.
static char *check_read(uint32_t *w, uint32_t *h, uint32_t lim[3], size_t *n)
{
	static char buf[CHECK_IN_MAX + 1];
	size_t got = 0;
	for (;;) {
		ssize_t r = read(0, buf + got, CHECK_IN_MAX + 1 - got);
		if (r < 0 && errno == EINTR)
			continue;
		if (r <= 0)
			break;
		got += r;
		if (got > CHECK_IN_MAX)
			check_end(CHECK_INPUT, "failed", "detail=the request is over %d bytes", CHECK_IN_MAX);
	}
	buf[got] = 0;
	static const char head[] = "techo5-check-shader 1\n";
	int at = 0;
	unsigned a, b, c, d, e;
	size_t len;
	if (got < sizeof(head) - 1 || memcmp(buf, head, sizeof(head) - 1))
		check_end(CHECK_INPUT, "failed", "detail=the request does not begin as one");
	// The source's own bytes are not scanned (a format's white space takes any that begin it): it is what is
	// left after the line that says how long it is.
	if (sscanf(buf + sizeof(head) - 1, "side %u %u\nlimit %u %u %u\nsource %zu%n", &a, &b, &c, &d, &e, &len, &at) != 6 || at <= 0 ||
	    buf[sizeof(head) - 1 + at] != '\n')
		check_end(CHECK_INPUT, "failed", "detail=the request's header is not one");
	size_t body = sizeof(head) - 1 + at + 1;
	if (body > got || got - body != len)
		check_end(CHECK_INPUT, "failed", "detail=the source is not as long as the request says");
	if (a < 1 || a > ADDON_SIDE_MAX || b < 1 || b > ADDON_SIDE_MAX || c < 1 || c > CHECK_US_MAX || d < 1 || d > CHECK_US_MAX ||
	    e < 1 || e > CHECK_TOTAL_MS_MAX)
		check_end(CHECK_INPUT, "failed", "detail=a size or a limit is out of range");
	*w = a, *h = b, lim[0] = c, lim[1] = d, lim[2] = e, *n = len;
	return buf + body; // NUL after it: buf[got] is 0
}

// CHECK_NODE_ENV names the descriptor of a render node that echod opened and gave this process (the daemon is
// root and may open the node, which this process, run as a user that owns nothing, may not). It is the only
// descriptor besides 0, 1 and 2 that the process has.
#define CHECK_NODE_ENV "TECHO5_CHECK_NODE_FD"

// check_node_env is the number the environment gives for the node (CHECK_NODE_ENV), or -1 when it is none or not
// a plausible descriptor; whether it is a render node is check_node_given's to say.
static int check_node_env(void)
{
	const char *s = getenv(CHECK_NODE_ENV);
	char *end;
	long v = s && *s ? strtol(s, &end, 10) : -1;
	return v >= 3 && v <= 1023 && !*end ? (int)v : -1;
}

// check_close_others closes every descriptor but 0, 1, 2 and keep (-1: none): what a process this one is started
// by holds without close-on-exec (a daemon's socket, a lock) is no business of a process that is to own nothing.
// Done before it reads or opens anything.
static void check_close_others(int keep)
{
	int fds[1024], n = 0;
	DIR *d = opendir("/proc/self/fd");
	if (d) {
		int self = dirfd(d);
		for (struct dirent *e; (e = readdir(d)) && n < 1024;) {
			char *end;
			long v = strtol(e->d_name, &end, 10);
			if (*e->d_name && !*end && v > 2 && v != keep && v != self)
				fds[n++] = (int)v;
		}
		closedir(d);
		for (int i = 0; i < n; i++)
			close(fds[i]);
		return;
	}
	for (int fd = 3; fd < 4096; fd++)
		if (fd != keep)
			close(fd);
}

// check_node_given is the descriptor echod gave: -1 when it gave none, else the descriptor, which is a render
// node (not a card, which would be the panel's). -2 when it said one and it is not that: a check on whatever the
// number is would be on something it was not given for.
static int check_node_given(void)
{
	const char *s = getenv(CHECK_NODE_ENV);
	if (!s || !*s)
		return -1;
	int v = check_node_env();
	struct stat st;
	if (v < 0 || fstat(v, &st) || !S_ISCHR(st.st_mode) || drmGetNodeTypeFromFd(v) != DRM_NODE_RENDER)
		return -2;
	return v;
}

// check_display_on makes the EGL display on a render node's descriptor (a GBM device made of it), and keeps it
// when it comes up. The descriptor stays the caller's: it is not closed here.
static int check_display_on(PFNEGLGETPLATFORMDISPLAYEXTPROC get, int fd)
{
	struct gbm_device *gbm = gbm_create_device(fd);
	EGLDisplay d = gbm ? get(EGL_PLATFORM_GBM_KHR, gbm, NULL) : EGL_NO_DISPLAY;
	if (d != EGL_NO_DISPLAY && eglInitialize(d, NULL, NULL)) {
		g.dpy = d, g.gbm = gbm;
		return 1;
	}
	if (gbm)
		gbm_device_destroy(gbm);
	return 0;
}

// check_gl makes a GL ES 2 context to draw in with no window: on a render node of the GPU's when there is one
// (it cannot hold the panel), else on what EGL itself chooses with no window system. The node is the one echod
// gave as a descriptor when it did; else the first it can open itself, which is for a daemon that is no root, or
// a node that its user may open.
static int check_gl(void)
{
	PFNEGLGETPLATFORMDISPLAYEXTPROC get = (void *)eglGetProcAddress("eglGetPlatformDisplayEXT");
	if (!get)
		return -ENODEV;
	int given = check_node_given();
	if (given == -2)
		return -ENODEV;
	if (given >= 0) {
		if (check_display_on(get, given))
			check_node_name = "given";
	} else {
		for (int i = 128; i < 136 && g.dpy == EGL_NO_DISPLAY; i++) {
			char path[32];
			snprintf(path, sizeof(path), "/dev/dri/renderD%d", i);
			int fd = open(path, O_RDWR | O_CLOEXEC);
			if (fd < 0)
				continue;
			if (check_display_on(get, fd)) {
				check_node_name = "opened";
				break;
			}
			close(fd);
		}
	}
	if (g.dpy == EGL_NO_DISPLAY) {
		EGLDisplay d = get(EGL_PLATFORM_SURFACELESS_MESA, EGL_DEFAULT_DISPLAY, NULL);
		if (d == EGL_NO_DISPLAY || !eglInitialize(d, NULL, NULL))
			return -ENODEV;
		g.dpy = d;
	}
	eglBindAPI(EGL_OPENGL_ES_API);
	EGLint attrs[] = { EGL_SURFACE_TYPE, 0, EGL_RED_SIZE, 8, EGL_GREEN_SIZE, 8, EGL_BLUE_SIZE, 8,
			   EGL_RENDERABLE_TYPE, EGL_OPENGL_ES2_BIT, EGL_NONE };
	EGLint n = 0;
	if (!eglChooseConfig(g.dpy, attrs, &g.cfg, 1, &n) || n < 1)
		return -ENODEV;
	EGLint cattrs[] = { EGL_CONTEXT_CLIENT_VERSION, 2, EGL_NONE };
	g.ctx = eglCreateContext(g.dpy, g.cfg, EGL_NO_CONTEXT, cattrs);
	if (g.ctx == EGL_NO_CONTEXT || !eglMakeCurrent(g.dpy, EGL_NO_SURFACE, EGL_NO_SURFACE, g.ctx))
		return -ENODEV;
	const char *name = (const char *)glGetString(GL_RENDERER);
	snprintf(g.gpu, sizeof(g.gpu), "%s", name ? name : "");
	return 0;
}

static int check_cmp(const void *a, const void *b)
{
	double x = *(const double *)a, y = *(const double *)b;
	return x < y ? -1 : x > y;
}

// check_draw draws program prog once, over the whole picture, with the numbers in g.ad_in, and returns how long
// it took in microseconds; the same as the screen's draw (addon_draw) but for what is the panel's.
static double check_draw(GLuint prog, int slowable)
{
	addon_bind(prog, g.ad_in.time, g.ad_in.since_beat, g.ad_in.since_flash);
	glFinish();
	double t0 = now_ms();
	quad();
	glFinish();
	if (slowable)
		TEST_SLOW(g.ad_in.time);
	return (now_ms() - t0) * 1000;
}

static int check_shader(void)
{
	check_close_others(check_node_env());
	prctl(PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0);
	setrlimit(RLIMIT_CORE, &(struct rlimit){ 0, 0 });
	/* If memory runs short while a shader is compiled, this process is the one the kernel takes: it
	 * can be run again, the screen's helper and the daemon cannot (raising it needs no privilege). */
	int oom = open("/proc/self/oom_score_adj", O_WRONLY | O_CLOEXEC);
	if (oom >= 0) {
		ssize_t ignored = write(oom, "1000", 4);
		(void)ignored;
		close(oom);
	}
	alarm(CHECK_ALARM_S);
	uint32_t w, h, lim[3];
	size_t n;
	const char *body = check_read(&w, &h, lim, &n);
	char why[112];
	why[0] = 0;
	if (!addon_source_ok(body, n, why, sizeof(why))) {
		char d[112];
		check_reason(d, sizeof(d), why);
		check_end(CHECK_SOURCE, "refused", "detail=%s", d);
	}
	if (check_gl())
		check_end(CHECK_GL, "failed", "detail=no GL ES 2 context to draw with");
	GLuint prog = 0, idle = 0;
	for (int v = 0; v < 4; v++) {
		gl_log[0] = 0;
		GLuint p = addon_program(body, v);
		if (!p) {
			char d[112];
			check_reason(d, sizeof(d), gl_log[0] ? gl_log : "the program was not taken");
			check_end(CHECK_COMPILE, "refused", "detail=%s", d);
		}
		if (v)
			glDeleteProgram(p);
		else
			prog = p;
	}
	idle = addon_program("vec4 shade(vec2 p) { return vec4(0.0); }\n", 0);
	if (!idle)
		check_end(CHECK_GL, "failed", "detail=the program that is the time of nothing was not taken");

	// The picture it draws in, and the pictures it reads.
	GLuint tex, fbo;
	glGenTextures(1, &tex);
	glBindTexture(GL_TEXTURE_2D, tex);
	glTexImage2D(GL_TEXTURE_2D, 0, GL_RGBA, w, h, 0, GL_RGBA, GL_UNSIGNED_BYTE, NULL);
	glGenFramebuffers(1, &fbo);
	glBindFramebuffer(GL_FRAMEBUFFER, fbo);
	glFramebufferTexture2D(GL_FRAMEBUFFER, GL_COLOR_ATTACHMENT0, GL_TEXTURE_2D, tex, 0);
	if (glCheckFramebufferStatus(GL_FRAMEBUFFER) != GL_FRAMEBUFFER_COMPLETE)
		check_end(CHECK_GL, "failed", "detail=no picture to draw in");
	static uint8_t noise[CHECK_TEX_SIDE * CHECK_TEX_SIDE * 4];
	uint32_t x = 2463534242u;
	for (size_t i = 0; i < sizeof(noise); i++) {
		x ^= x << 13, x ^= x >> 17, x ^= x << 5;
		noise[i] = x >> 11;
	}
	for (uint32_t i = 0; i < ADDON_TEXS; i++) {
		g.fx_tex[ADDON_TEX0 + i] = texture();
		glTexParameteri(GL_TEXTURE_2D, GL_TEXTURE_MIN_FILTER, GL_LINEAR);
		glTexParameteri(GL_TEXTURE_2D, GL_TEXTURE_MAG_FILTER, GL_LINEAR);
		glTexImage2D(GL_TEXTURE_2D, 0, GL_RGBA, CHECK_TEX_SIDE, CHECK_TEX_SIDE, 0, GL_RGBA, GL_UNSIGNED_BYTE, noise);
	}
	g.ad_reads = ((1u << ADDON_TEXS) - 1) << ADDON_TEX0;
	g.pw = w, g.ph = h, g.rotated = 0, g.gain = 1;
	g.ad_x0 = 0, g.ad_y0 = 0, g.ad_x1 = w, g.ad_y1 = h;
	glViewport(0, 0, w, h);
	glClearColor(0, 0, 0, 0);
	glClear(GL_COLOR_BUFFER_BIT);
	glEnable(GL_SCISSOR_TEST);
	glScissor(0, 0, w, h);
	glEnable(GL_BLEND);
	glBlendFunc(GL_ONE, GL_ONE_MINUS_SRC_ALPHA);

	double begin = now_ms();
	uint32_t draws = 0;
	int over_total = 0;
#define TOTAL_OVER() (now_ms() - begin > lim[2])
	// What nothing costs: the program that returns 0, over the same picture.
	struct addon_in *in = &g.ad_in;
	memset(in, 0, sizeof(*in));
	in->fade = 1, in->since_beat = 1, in->since_flash = 1, in->level = 0.5f;
	for (int i = 0; i < ADDON_PARAMS; i++)
		in->prm[i] = 0.5f;
	for (int i = 0; i < CHECK_WARMUP; i++)
		check_draw(idle, 0);
	double idles[CHECK_IDLE_RUNS];
	for (int i = 0; i < CHECK_IDLE_RUNS; i++)
		idles[i] = check_draw(idle, 0), draws++;
	qsort(idles, CHECK_IDLE_RUNS, sizeof(idles[0]), check_cmp);
	double idle_us = idles[CHECK_IDLE_RUNS / 2];
	// The program: warmed up on the first point of the grid, then every point, the middle of CHECK_RUNS each.
	in->time = check_times[0];
	for (int i = 0; i < CHECK_WARMUP; i++)
		check_draw(prog, 0);
	double combo[CHECK_COMBOS];
	int k = 0;
	for (size_t ti = 0; ti < sizeof(check_times) / sizeof(check_times[0]) && !over_total; ti++)
		for (size_t li = 0; li < sizeof(check_levels) / sizeof(check_levels[0]) && !over_total; li++)
			for (int ph = 0; ph < CHECK_PHASES && !over_total; ph++) {
				in->time = check_times[ti], in->level = check_levels[li], in->phase = ph;
				for (int b = 0; b < ADDON_BANDS; b++)
					in->bands[b] = check_levels[li];
				double run[CHECK_RUNS];
				for (int r = 0; r < CHECK_RUNS; r++)
					run[r] = check_draw(prog, 1), draws++;
				qsort(run, CHECK_RUNS, sizeof(run[0]), check_cmp);
				double us = run[CHECK_RUNS / 2] - idle_us;
				combo[k++] = us < 0 ? 0 : us;
				over_total = TOTAL_OVER();
			}
	if (glGetError() != GL_NO_ERROR)
		check_end(CHECK_GL, "failed", "detail=GL gave an error while it was drawn");
	qsort(combo, k, sizeof(combo[0]), check_cmp);
	uint32_t typical = k ? (uint32_t)combo[k / 2] : 0, max = k ? (uint32_t)combo[k - 1] : 0;
	char nums[160];
	snprintf(nums, sizeof(nums), "typical_us=%u\tmax_us=%u\tidle_us=%u\tdraws=%u", typical, max, (uint32_t)idle_us, draws);
	if (over_total)
		check_end(CHECK_SLOW, "slow", "%s\tlimit=total\tdetail=the draws took over %u ms together", nums, lim[2]);
	if (typical > lim[0])
		check_end(CHECK_SLOW, "slow", "%s\tlimit=median\tdetail=a typical draw takes %u us, over %u", nums, typical, lim[0]);
	if (max > lim[1])
		check_end(CHECK_SLOW, "slow", "%s\tlimit=max\tdetail=the slowest point takes %u us, over %u", nums, max, lim[1]);
	check_end(CHECK_OK, "ok", "%s", nums);
	return CHECK_OK;
}

// fx_draw_with draws prog over the viewport as it is set, with the textures in reads, the canvas and
// n parameters.
static void fx_draw_with(GLuint prog, uint32_t reads, uint32_t n, const float *params)
{
	glUseProgram(prog);
	for (uint32_t i = 0; i < FX_TEXTURES; i++) {
		if (!(reads >> i & 1))
			continue;
		char name[4] = { 't', '0' + i, 0 };
		glActiveTexture(GL_TEXTURE1 + i);
		glBindTexture(GL_TEXTURE_2D, g.fx_tex[i]);
		glUniform1i(glGetUniformLocation(prog, name), 1 + i);
	}
	glActiveTexture(GL_TEXTURE0);
	glBindTexture(GL_TEXTURE_2D, g.canvas_tex);
	// Smoothly between the canvas's pixels, for an effect that moves the page; at a pixel's middle
	// that is the pixel itself. A plain present reads it as it is, and says so again (draw_canvas).
	glTexParameteri(GL_TEXTURE_2D, GL_TEXTURE_MIN_FILTER, GL_LINEAR);
	glTexParameteri(GL_TEXTURE_2D, GL_TEXTURE_MAG_FILTER, GL_LINEAR);
	glUniform1i(glGetUniformLocation(prog, "canvas"), 0);
	glUniform2f(glGetUniformLocation(prog, "csize"), g.cw, g.ch);
	glUniform1f(glGetUniformLocation(prog, "since"), (float)((now_ms() - g.fx_t0) / 1000));
	if (n)
		glUniform4fv(glGetUniformLocation(prog, "p"), n, params);
	quad();
	glTexParameteri(GL_TEXTURE_2D, GL_TEXTURE_MIN_FILTER, GL_NEAREST);
	glTexParameteri(GL_TEXTURE_2D, GL_TEXTURE_MAG_FILTER, GL_NEAREST);
}

// fx_items_draw lays a set of items over what the panel's target has.
static int fx_items_draw(const struct fx_items *it)
{
	GLuint prog = fx_program(it->slot);
	if (!prog || it->set >= FX_ITEMSETS || !g.fx_vbo[it->set])
		return -EINVAL;
	// A later fx_items_take for the same set may have put fewer items in its buffer than this set
	// was drawn with: never draw past what the buffer holds.
	uint32_t count = it->count < g.fx_vbo_count[it->set] ? it->count : g.fx_vbo_count[it->set];
	if (!count)
		return 0;
	glUseProgram(prog);
	glUniform1f(glGetUniformLocation(prog, "rotated"), g.rotated);
	panel_uniforms(prog);
	glEnable(GL_BLEND);
	glBlendFunc(GL_ONE, GL_ONE_MINUS_SRC_ALPHA);
	glBindBuffer(GL_ARRAY_BUFFER, g.fx_vbo[it->set]);
	const GLsizei stride = 14 * sizeof(float);
	glVertexAttribPointer(0, 2, GL_FLOAT, GL_FALSE, stride, (void *)0);
	for (int a = 1; a <= 3; a++) {
		glVertexAttribPointer(a, 4, GL_FLOAT, GL_FALSE, stride, (void *)(uintptr_t)((2 + 4 * (a - 1)) * sizeof(float)));
		glEnableVertexAttribArray(a);
	}
	glEnableVertexAttribArray(0);
	// The textures, the canvas and the numbers, as a frame's program has them; drawn as triangles.
	for (uint32_t i = 0; i < FX_TEXTURES; i++) {
		if (!(it->reads >> i & 1))
			continue;
		char name[4] = { 't', '0' + i, 0 };
		glActiveTexture(GL_TEXTURE1 + i);
		glBindTexture(GL_TEXTURE_2D, g.fx_tex[i]);
		glUniform1i(glGetUniformLocation(prog, name), 1 + i);
	}
	glActiveTexture(GL_TEXTURE0);
	glBindTexture(GL_TEXTURE_2D, g.canvas_tex);
	glTexParameteri(GL_TEXTURE_2D, GL_TEXTURE_MIN_FILTER, GL_LINEAR);
	glTexParameteri(GL_TEXTURE_2D, GL_TEXTURE_MAG_FILTER, GL_LINEAR);
	glUniform1i(glGetUniformLocation(prog, "canvas"), 0);
	glUniform2f(glGetUniformLocation(prog, "csize"), g.cw, g.ch);
	glUniform1f(glGetUniformLocation(prog, "since"), (float)((now_ms() - g.fx_t0) / 1000));
	if (it->n)
		glUniform4fv(glGetUniformLocation(prog, "p"), it->n, it->p);
	glDrawArrays(GL_TRIANGLES, 0, count * 6);
	glTexParameteri(GL_TEXTURE_2D, GL_TEXTURE_MIN_FILTER, GL_NEAREST);
	glTexParameteri(GL_TEXTURE_2D, GL_TEXTURE_MAG_FILTER, GL_NEAREST);
	for (int a = 1; a <= 3; a++)
		glDisableVertexAttribArray(a);
	glBindBuffer(GL_ARRAY_BUFFER, 0); // quad() draws from memory of this process's again
	glDisable(GL_BLEND);
	return glGetError() == GL_NO_ERROR ? 0 : -EIO;
}

static int fx_items_take(struct req *r, int *fds)
{
	uint32_t slot = r->a[0], count = r->a[1], n = r->a[2], reads = r->a[3], set = r->a[4], has = r->a[5];
	if (!g.open)
		return -ENODEV;
	if (slot >= FX_PROGRAMS || !g.fx_src[slot] || g.fx_pass[slot] != 2 || count > FX_ITEMS || n > FX_PARAMS ||
	    reads >> FX_TEXTURES || set >= FX_ITEMSETS)
		return -EINVAL;
	for (uint32_t i = 0; i < FX_TEXTURES; i++)
		if ((reads >> i & 1) && !g.fx_tex[i])
			return -EINVAL;
	int k = 0, err = 0;
	int none = -1;
	int *items = has & 1 ? &fds[k++] : &none;
	if (count && (err = shm_take(&g.fx_imem[set], items, (uint64_t)count * 12 * sizeof(float))))
		return err;
	int *params = has & 2 ? &fds[k] : &none;
	if (n && (err = shm_take(&g.fx_params, params, (uint64_t)n * 4 * sizeof(float))))
		return err;
	if (fx_current())
		return -EIO;
	// Six corners an item, two triangles, each corner with the item's numbers.
	float *v = count ? malloc((size_t)count * 6 * 14 * sizeof(float)) : NULL;
	if (count && !v)
		return -ENOMEM;
	static const float corners[6][2] = { { 0, 0 }, { 1, 0 }, { 0, 1 }, { 1, 0 }, { 1, 1 }, { 0, 1 } };
	const float *src = g.fx_imem[set].p;
	for (uint32_t i = 0; i < count; i++)
		for (int c = 0; c < 6; c++) {
			float *o = v + ((size_t)i * 6 + c) * 14;
			o[0] = corners[c][0], o[1] = corners[c][1];
			memcpy(o + 2, src + (size_t)i * 12, 12 * sizeof(float));
		}
	if (!g.fx_vbo[set])
		glGenBuffers(1, &g.fx_vbo[set]);
	glBindBuffer(GL_ARRAY_BUFFER, g.fx_vbo[set]);
	glBufferData(GL_ARRAY_BUFFER, (GLsizeiptr)count * 6 * 14 * sizeof(float), v, GL_STATIC_DRAW);
	g.fx_vbo_count[set] = count;
	glBindBuffer(GL_ARRAY_BUFFER, 0);
	free(v);
	struct fx_items it = { .slot = slot, .n = n, .reads = reads, .set = set, .count = count };
	if (n)
		memcpy(it.p, g.fx_params.p, (size_t)n * 4 * sizeof(float));
	if (g.fx_niasked < FX_ITEMSETS)
		g.fx_iasked[g.fx_niasked++] = it;
	return glGetError() == GL_NO_ERROR ? 0 : -EIO;
}

// ---- frame statistics ----
//
// OP_FX_PRESENT's a[6], when not 0, names the frames from there on (echod's diagnostics, TECHO5_FXSTATS).
// The time from one flip to the next is counted for them, in windows of up to a second, or until the tag
// changes or nothing is drawn any more, and each window is said on stderr. No tag, no counting and no
// line. The helper says it itself: a request for the numbers would end a frame drawing itself (main),
// and so change what it measures.
#define FXS_MAX 256	// gaps a window holds
#define FXS_LATE 41.7	// ms: a longer gap is a frame under 24 a second
#define FXS_GAP 500	// ms: a longer gap is a pause, not a slow frame
#define FXS_SPAN 1000	// ms: how long a window runs

static struct {
	uint32_t tag;
	double last;	// when the last frame flipped; 0: none
	double began;	// when the window did; 0: it is empty
	double sum;	// the gaps in the window, ms
	float dt[FXS_MAX];
	unsigned n, self, req, late, pauses;
	int again;	// the flip being counted is of a frame drawn again by itself, not asked for
} fxs;

static int fxs_cmp(const void *a, const void *b)
{
	float x = *(const float *)a, y = *(const float *)b;
	return (x > y) - (x < y);
}

// fxs_flush says the window, if it has a gap in it, and starts the next.
static void fxs_flush(void)
{
	unsigned n = fxs.n;
	if (n) {
		qsort(fxs.dt, n, sizeof(fxs.dt[0]), fxs_cmp);
		say("frames tag=%u n=%u p50=%.1f p95=%.1f max=%.1f over41=%u self=%u req=%u gap=%u sum=%.0f",
		    (unsigned)fxs.tag, n, fxs.dt[(n * 50 + 99) / 100 - 1], fxs.dt[(n * 95 + 99) / 100 - 1],
		    fxs.dt[n - 1], fxs.late, fxs.self, fxs.req, fxs.pauses, fxs.sum);
	}
	fxs.n = fxs.self = fxs.req = fxs.late = fxs.pauses = 0;
	fxs.sum = fxs.began = 0;
}

// fxs_tag is the tag of the frame asked for now: a new one closes the window of the one before.
static void fxs_tag(uint32_t tag)
{
	if (tag == fxs.tag)
		return;
	fxs_flush();
	fxs.tag = tag;
	if (!tag)
		fxs.last = 0;
}

// fxs_flip counts a frame that has just been shown.
static void fxs_flip(void)
{
	if (!fxs.tag)
		return;
	double t = now_ms(), prev = fxs.last;
	fxs.last = t;
	if (!prev)
		return;
	double dt = t - prev;
	if (dt > FXS_GAP) {
		fxs_flush();
		fxs.pauses = 1, fxs.began = t;
		return;
	}
	if (!fxs.began)
		fxs.began = prev;
	fxs.dt[fxs.n++] = (float)dt;
	fxs.sum += dt;
	fxs.late += dt > FXS_LATE;
	if (fxs.again)
		fxs.self++;
	else
		fxs.req++;
	if (t - fxs.began >= FXS_SPAN || fxs.n == FXS_MAX)
		fxs_flush();
}
// ---- end of frame statistics ----

// fx_draw draws the frame in hand and shows it.
static int fx_draw(void)
{
	if (panel())
		return -EIO;
	GLuint prog = fx_program(g.fx_slot);
	if (!prog || g.fx_pass[g.fx_slot])
		return -EINVAL;
	glUseProgram(prog);
	glUniform1f(glGetUniformLocation(prog, "rotated"), g.rotated);
	panel_uniforms(prog);
	fx_draw_with(prog, g.fx_reads, g.fx_n, g.fx_p);
	for (int i = 0; i < g.fx_nitems; i++) {
		int err = fx_items_draw(&g.fx_items[i]);
		if (err)
			return err;
	}
	// The surfaces go over all of it, the ring first and whole (see "add-on surfaces").
	if (g.sf_n) {
		int e = surfaces_draw();
		if (e)
			return e;
	}
	int err = show();
	if (!err) {
		g.fx_flip = now_ms();
		fxs_flip();
	}
	return err;
}

// fx_pass_again draws a pass as it was asked for, its `since` from the frame's start.
static int fx_pass_again(const struct fx_pass *ps)
{
	GLuint prog = fx_program(ps->slot);
	if (!prog || !g.fx_tex[ps->to])
		return -EINVAL;
	if (!g.fx_fbo)
		glGenFramebuffers(1, &g.fx_fbo);
	glBindFramebuffer(GL_FRAMEBUFFER, g.fx_fbo);
	glFramebufferTexture2D(GL_FRAMEBUFFER, GL_COLOR_ATTACHMENT0, GL_TEXTURE_2D, g.fx_tex[ps->to], 0);
	if (glCheckFramebufferStatus(GL_FRAMEBUFFER) != GL_FRAMEBUFFER_COMPLETE)
		return -EIO;
	glViewport(0, 0, g.fx_w[ps->to], g.fx_h[ps->to]);
	glDisable(GL_BLEND);
	// gl_FragCoord's rows are the texture's own from its first: drawn and read in the same order.
	glEnable(GL_SCISSOR_TEST);
	glScissor(ps->x0, ps->y0, ps->x1 - ps->x0, ps->y1 - ps->y0);
	fx_draw_with(prog, ps->reads, ps->n, ps->p);
	glDisable(GL_SCISSOR_TEST);
	return glGetError() == GL_NO_ERROR ? 0 : -EIO;
}

static int fx_pass_draw(struct req *r, int *fd)
{
	uint32_t slot = r->a[0], to = r->a[1], n = r->a[2], reads = r->a[3];
	if (!g.open)
		return -ENODEV;
	if (slot >= FX_PROGRAMS || !g.fx_src[slot] || g.fx_pass[slot] != 1 || to >= FX_TEXTURES || !g.fx_tex[to] ||
	    (reads >> to & 1) || n > FX_PARAMS || reads >> FX_TEXTURES)
		return -EINVAL;
	for (uint32_t i = 0; i < FX_TEXTURES; i++)
		if ((reads >> i & 1) && !g.fx_tex[i])
			return -EINVAL;
	uint32_t w = g.fx_w[to], h = g.fx_h[to];
	uint32_t x0 = r->a[4] & 0xffff, y0 = r->a[4] >> 16, x1 = r->a[5] & 0xffff, y1 = r->a[5] >> 16;
	if (!r->a[5])
		x0 = y0 = 0, x1 = w, y1 = h;
	if (x0 >= x1 || y0 >= y1 || x1 > w || y1 > h)
		return -EINVAL;
	int err = n ? shm_take(&g.fx_params, fd, (uint64_t)n * 4 * sizeof(float)) : 0;
	if (err)
		return err;
	// Kept for the frame, should it move by itself (OP_FX_PRESENT's a[4]); more than FX_PASSES and it
	// is drawn once only.
	struct fx_pass ps = { .slot = slot, .to = to, .n = n, .reads = reads, .x0 = x0, .y0 = y0, .x1 = x1, .y1 = y1 };
	if (n)
		memcpy(ps.p, g.fx_params.p, (size_t)n * 4 * sizeof(float));
	if (!g.fx_nasked)
		g.fx_t0 = now_ms(); // the frame's clock starts with its first pass
	if (g.fx_nasked < FX_PASSES)
		g.fx_asked[g.fx_nasked] = ps;
	g.fx_nasked++;
	if (fx_current())
		return -EIO;
	return fx_pass_again(&ps);
}

static int fx_present(struct req *r, int *fd, struct rep *out)
{
	uint32_t flags = r->a[0], slot = r->a[1], n = r->a[2], reads = r->a[3];
	if (!g.open)
		return -ENODEV;
	if (slot >= FX_PROGRAMS || !g.fx_src[slot] || g.fx_pass[slot] || n > FX_PARAMS || reads >> FX_TEXTURES)
		return -EINVAL;
	for (uint32_t i = 0; i < FX_TEXTURES; i++)
		if ((reads >> i & 1) && !g.fx_tex[i])
			return -EINVAL;
	int err = n ? shm_take(&g.fx_params, fd, (uint64_t)n * 4 * sizeof(float)) : 0;
	if (err)
		return err;
	if (panel())
		return -EIO;
	if (!(flags & 1))
		canvas_take();
	// The numbers as they are now: echod writes the next frame's while this one is drawn.
	if (n)
		memcpy(g.fx_p, g.fx_params.p, (size_t)n * 4 * sizeof(float));
	g.fx_slot = slot, g.fx_n = n, g.fx_reads = reads;
	g.ad_live = 0; // the frame in hand is a frame's, not an add-on's look
	g.sf_plain = 0;
	sf_take(); // the surfaces given for it (none: none)
	g.canvas_shown = 0; // the panel shows more than the canvas: the lift does not draw it again
	// The frame's passes, for drawing it again; a frame that moves by itself starts its clock here.
	g.fx_npasses = g.fx_nasked <= FX_PASSES ? g.fx_nasked : 0;
	memcpy(g.fx_passes, g.fx_asked, sizeof(g.fx_asked[0]) * g.fx_npasses);
	int moves = r->a[4] && g.fx_nasked <= FX_PASSES;
	g.fx_nasked = 0;
	g.fx_nitems = g.fx_niasked;
	memcpy(g.fx_items, g.fx_iasked, sizeof(g.fx_iasked[0]) * g.fx_nitems);
	g.fx_niasked = 0;
	if (!g.fx_npasses)
		g.fx_t0 = now_ms();
	g.fx_every = moves ? r->a[4] : 0;
	g.fx_until = g.fx_t0 + r->a[5];
	fxs_tag(r->a[6]);
	// A frame with surfaces is answered once drawn, the reply saying how they went.
	if (g.fb >= 0 && (flags & 2) && !g.sf_n) {
		later = fx_draw;
		return 0;
	}
	err = fx_draw();
	if (err)
		g.fx_every = g.sf_every = 0; // refused: it is not drawn again by itself either
	if (g.sf_n)
		sf_report(out);
	return err;
}

// fx_again draws the frame in hand again, its passes first, as it is at `since` now: a frame that moves
// by itself, between requests.
static int fx_again(void)
{
	if (fx_current())
		return -EIO;
	if (g.ad_live)
		return addon_again();
	if (g.sf_plain)
		return sf_plain_draw();
	for (int i = 0; i < g.fx_npasses; i++) {
		int err = fx_pass_again(&g.fx_passes[i]);
		if (err)
			return err;
	}
	return fx_draw();
}

// panel_period is the panel's frame time in ms: from its mode on DRM, 60 a second on the framebuffer.
static double panel_period(void)
{
	if (g.fb < 0 && g.mode.clock > 0 && g.mode.htotal && g.mode.vtotal)
		return (double)g.mode.htotal * g.mode.vtotal / g.mode.clock;
	return 1000.0 / 60;
}

// fx_wait is how long to wait for a request before the frame in hand is drawn again, in ms; -1: for
// as long as it takes, nothing moving.
static int fx_wait(void)
{
	if (!g.fx_every && !g.sf_every)
		return -1;
	double t = now_ms(), every = 0;
	// The ring's clock (or the frame's own) first, whatever the surfaces would have: they never slow it. Theirs
	// takes over where it ends.
	if (g.fx_every && t >= g.fx_until)
		g.fx_every = 0;
	if (g.sf_every && t >= g.sf_until)
		g.sf_every = 0;
	every = g.fx_every ? g.fx_every : g.sf_every;
	if (!every)
		return -1;
	// Against the last flip, not a grid of its own (fxwait.h): the panel's flip is the clock.
	return (int)(fx_gap_ms(t, g.fx_flip, every, panel_period()) + 0.999);
}

// ---- the framebuffer's panel ----
//
// The 1st gen Show 5's kernel is Amazon's 4.9, with no DRM: its GPU is behind Arm's kbase driver
// (which Mesa's panfrost drives through its kbase backend, tools/linux/patches/mesa) and its panel is
// /dev/fb0, three pages that echod writes and pans between when it draws on the cores. Here the GPU
// draws the panel's pixels into a picture in shared memory, a memfd given to GL as an EGL image, which
// that backend has the GPU write where it is; the finished picture is copied to the page not on show,
// about a millisecond for the Show 5's 480x960, and panned to, which waits for the panel's refresh. A
// video frame is given to GL the same
// way, so the GPU reads it where echod wrote it: echod writes the next one only once this has
// answered, with the frame on the panel. The canvas is uploaded (canvas_take says why).
//
// Should the driver not take a memfd as an image, each falls back on its own to what works anywhere:
// the frame is uploaded, and the page is read back with glReadPixels (slowly).

#define FOURCC(a, b, c, d) ((uint32_t)(a) | (uint32_t)(b) << 8 | (uint32_t)(c) << 16 | (uint32_t)(d) << 24)

// image_of is an EGL image of the w x h pixels in fd, four bytes each (B, G, R, A when bgra, else R, G,
// B, A), for the GPU to use where they are. EGL_NO_IMAGE_KHR where that cannot be: a driver that takes
// only dma-bufs, or pixels that do not fill whole pages.
static EGLImageKHR image_of(int fd, uint32_t w, uint32_t h, int bgra)
{
	const char *ext = eglQueryString(g.dpy, EGL_EXTENSIONS);
	if (fd < 0 || !create_image || !image_texture || !ext || !strstr(ext, "EGL_EXT_image_dma_buf_import") ||
	    (uint64_t)w * h * 4 % (uint64_t)sysconf(_SC_PAGESIZE))
		return EGL_NO_IMAGE_KHR;
	const EGLint attrs[] = {
		EGL_WIDTH, (EGLint)w, EGL_HEIGHT, (EGLint)h,
		EGL_LINUX_DRM_FOURCC_EXT, (EGLint)(bgra ? FOURCC('A', 'R', '2', '4') : FOURCC('A', 'B', '2', '4')),
		EGL_DMA_BUF_PLANE0_FD_EXT, fd,
		EGL_DMA_BUF_PLANE0_OFFSET_EXT, 0,
		EGL_DMA_BUF_PLANE0_PITCH_EXT, (EGLint)(w * 4),
		EGL_NONE };
	return create_image(g.dpy, EGL_NO_CONTEXT, EGL_LINUX_DMA_BUF_EXT, NULL, attrs);
}

// fb_test is TECHO5_GPU_FB_TEST=WxH:file, for tests: the file stands in for the framebuffer, a panel
// of W x H with as many pages as the file holds, bytes B, G, R, A, and showing a page is nothing
// more than having written it. With it the whole of this path runs anywhere GL does, on a software
// renderer too.
static int fb_test(const char *spec)
{
	unsigned w = 0, h = 0;
	int at = 0;
	if (sscanf(spec, "%ux%u:%n", &w, &h, &at) < 2 || !at || !side_ok(w) || !side_ok(h))
		return -EINVAL;
	int fd = open(spec + at, O_RDWR | O_CLOEXEC);
	if (fd < 0)
		return -errno;
	size_t page = (size_t)w * h * 4;
	off_t size = lseek(fd, 0, SEEK_END);
	if (size < (off_t)page) {
		close(fd);
		return -EINVAL;
	}
	void *mem = mmap(NULL, size - size % page, PROT_READ | PROT_WRITE, MAP_SHARED, fd, 0);
	if (mem == MAP_FAILED) {
		close(fd);
		return -ENOMEM;
	}
	g.fb = fd, g.fb_mem = mem, g.fb_size = size - size % page, g.fb_test = 1;
	g.fb_line = w * 4, g.fb_pages = size / page, g.fb_bgra = 1;
	g.pw = w, g.ph = h;
	return 0;
}

// fb_start opens the framebuffer and maps its pages: 32 bits a pixel, bytes B, G, R, A or R, G, B, A.
// The GPU's clock on the 1st gen Show 5's kernel. Its table (/proc/gpufreq/gpufreq_opp_dump) has 520,
// 416 and 299 MHz, all at the same voltage, and its frequency follows a utilization that Arm's own
// user-space driver reports: with Mesa it stays at the lowest. So while this draws, the GPU is kept at
// the table's highest; the kernel's thermal and power limits still cap it (mt_gpufreq_target), and an
// idle GPU is powered off whatever its clock. Put back to the lowest when this exits; a reboot does
// too. TECHO5_GPU_CLOCK=off leaves it alone, and a test's stand-in panel does unless it is set.
static const char *const gpufreq_keep = "/proc/gpufreq/gpufreq_opp_freq";
static int gpufreq_low;

static int gpufreq_write(int khz)
{
	int fd = open(gpufreq_keep, O_WRONLY | O_CLOEXEC);
	if (fd < 0)
		return -errno;
	char s[16];
	int n = snprintf(s, sizeof(s), "%d", khz);
	int err = write(fd, s, n) == n ? 0 : -EIO;
	close(fd);
	return err;
}

static void clock_up(void)
{
	// The kernel's own DVFS chooses the clock unless TECHO5_GPU_CLOCK=max asks for the highest (for a
	// bench): held at the top the T720 runs hotter for no gain at the paces echod draws at.
	const char *want = getenv("TECHO5_GPU_CLOCK");
	if (!want || strcmp(want, "max"))
		return;
	FILE *f = fopen("/proc/gpufreq/gpufreq_opp_dump", "re");
	if (!f)
		return;
	int hi = 0, lo = 0, khz;
	char line[128];
	while (fgets(line, sizeof(line), f)) {
		const char *at = strstr(line, "freq = ");
		if (at && sscanf(at, "freq = %d", &khz) == 1 && khz > 0) {
			hi = khz > hi ? khz : hi;
			lo = !lo || khz < lo ? khz : lo;
		}
	}
	fclose(f);
	if (hi && !gpufreq_write(hi)) {
		gpufreq_low = lo;
		say("GPU clock kept at %d MHz (lowest %d)", hi / 1000, lo / 1000);
	}
}

static void clock_down(void)
{
	if (gpufreq_low) {
		gpufreq_write(gpufreq_low);
		gpufreq_write(0); // and the kernel's own choice again
		gpufreq_low = 0;
	}
}

static int fb_start(void)
{
	const char *test = getenv("TECHO5_GPU_FB_TEST");
	if (test)
		return fb_test(test);
	int fd = open("/dev/fb0", O_RDWR | O_CLOEXEC);
	if (fd < 0)
		return -errno;
	struct fb_var_screeninfo v;
	struct fb_fix_screeninfo f;
	if (ioctl(fd, FBIOGET_VSCREENINFO, &v) || ioctl(fd, FBIOGET_FSCREENINFO, &f)) {
		close(fd);
		return -ENODEV;
	}
	int bgra = v.red.offset == 16 && v.green.offset == 8 && v.blue.offset == 0;
	int rgba = v.red.offset == 0 && v.green.offset == 8 && v.blue.offset == 16;
	if (v.bits_per_pixel != 32 || (!bgra && !rgba) || !side_ok(v.xres) || !side_ok(v.yres) ||
	    f.line_length < v.xres * 4) {
		say("a framebuffer of %ux%u at %u bits, red at bit %u: not one this draws on", v.xres, v.yres,
		    v.bits_per_pixel, v.red.offset);
		close(fd);
		return -ENODEV;
	}
	size_t page = (size_t)f.line_length * v.yres;
	uint32_t pages = v.yres_virtual / v.yres;
	if (f.smem_len && (size_t)f.smem_len < page * pages)
		pages = f.smem_len / page;
	if (pages < 3) {
		// With fewer than three pages the next one can be the page on show, or one the panel has not
		// left yet: the cores keep the panel rather than the GPU drawing in view.
		say("the framebuffer has %u pages, three needed", pages);
		close(fd);
		return -ENODEV;
	}
	void *mem = mmap(NULL, page * pages, PROT_READ | PROT_WRITE, MAP_SHARED, fd, 0);
	if (mem == MAP_FAILED) {
		close(fd);
		return -ENOMEM;
	}
	g.fb = fd, g.fb_var = v, g.fb_mem = mem, g.fb_size = page * pages;
	g.fb_line = f.line_length, g.fb_pages = pages, g.fb_bgra = bgra;
	g.fb_page = v.yoffset / v.yres < pages ? v.yoffset / v.yres : 0;
	g.pw = v.xres, g.ph = v.yres;
	return 0;
}

// fb_open makes the picture the panel's pixels are drawn into.
static int fb_open(void)
{
	size_t size = (size_t)g.pw * g.ph * 4;
	int fd = memfd_create("techo5-page", MFD_CLOEXEC);
	if (fd < 0)
		return -errno;
	if (ftruncate(fd, size)) {
		close(fd);
		return -ENOMEM;
	}
	void *p = mmap(NULL, size, PROT_READ | PROT_WRITE, MAP_SHARED, fd, 0);
	if (p == MAP_FAILED) {
		close(fd);
		return -ENOMEM;
	}
	g.page.fd = fd, g.page.p = p, g.page.size = size;
	if (!eglMakeCurrent(g.dpy, EGL_NO_SURFACE, EGL_NO_SURFACE, g.ctx))
		return -EIO;
	g.page_tex = texture();
	g.page_img = image_of(fd, g.pw, g.ph, g.fb_bgra);
	if (g.page_img != EGL_NO_IMAGE_KHR) {
		image_texture(GL_TEXTURE_2D, g.page_img);
		if (glGetError() != GL_NO_ERROR) {
			destroy_image(g.dpy, g.page_img);
			g.page_img = EGL_NO_IMAGE_KHR;
		}
	}
	if (g.page_img == EGL_NO_IMAGE_KHR) {
		say("the GPU cannot draw into shared memory here: every frame is read back");
		glTexImage2D(GL_TEXTURE_2D, 0, GL_RGBA, g.pw, g.ph, 0, GL_RGBA, GL_UNSIGNED_BYTE, NULL);
	}
	glGenFramebuffers(1, &g.page_fbo);
	glBindFramebuffer(GL_FRAMEBUFFER, g.page_fbo);
	glFramebufferTexture2D(GL_FRAMEBUFFER, GL_COLOR_ATTACHMENT0, GL_TEXTURE_2D, g.page_tex, 0);
	return glCheckFramebufferStatus(GL_FRAMEBUFFER) == GL_FRAMEBUFFER_COMPLETE ? 0 : -EINVAL;
}

// fb_show puts the drawn picture on the page not on show, and pans to it.
static int fb_show(void)
{
	double t0 = debug ? now_ms() : 0;
	if (g.page_img != EGL_NO_IMAGE_KHR) {
		glFinish(); // the picture is whole in its memory once the GPU is done
	} else {
		glReadPixels(0, 0, g.pw, g.ph, GL_RGBA, GL_UNSIGNED_BYTE, g.page.p);
		if (g.fb_bgra)
			for (size_t i = 0; i < g.page.size; i += 4) {
				uint8_t *q = (uint8_t *)g.page.p + i, t = q[0];
				q[0] = q[2], q[2] = t;
			}
	}
	if (glGetError() != GL_NO_ERROR)
		return -EIO;
	double t1 = debug ? now_ms() : 0;
	uint32_t next = g.fb_pages > 1 ? (g.fb_page + 1) % g.fb_pages : 0;
	uint8_t *dst = g.fb_mem + (size_t)next * g.ph * g.fb_line;
	const uint8_t *src = g.page.p;
	if (g.fb_line == g.pw * 4)
		memcpy(dst, src, g.page.size);
	else
		for (uint32_t y = 0; y < g.ph; y++)
			memcpy(dst + (size_t)y * g.fb_line, src + (size_t)y * g.pw * 4, (size_t)g.pw * 4);
	double t2 = debug ? now_ms() : 0;
	struct fb_var_screeninfo v = g.fb_var;
	v.xoffset = 0, v.yoffset = next * g.ph;
	if (!g.fb_test && ioctl(g.fb, FBIOPAN_DISPLAY, &v))
		return -errno;
	g.fb_page = next;
	if (debug)
		say("show: the GPU %.2f ms, copy to page %u %.2f ms, pan %.2f ms", t1 - t0, next, t2 - t1, now_ms() - t2);
	return 0;
}

// ---- color ----

// color_props finds the CRTC's CTM and GAMMA_LUT, and puts back to the identity either one that a
// process before this one left set: a tint must not outlive the echod that asked for it.
static void color_props(void)
{
	drmModeObjectProperties *pr = drmModeObjectGetProperties(g.drm, g.crtc, DRM_MODE_OBJECT_CRTC);
	uint64_t ctm = 0, lut = 0;
	for (uint32_t i = 0; pr && i < pr->count_props; i++) {
		drmModePropertyRes *p = drmModeGetProperty(g.drm, pr->props[i]);
		if (!p)
			continue;
		if (!strcmp(p->name, "CTM"))
			g.ctm_prop = p->prop_id, ctm = pr->prop_values[i];
		else if (!strcmp(p->name, "GAMMA_LUT"))
			g.lut_prop = p->prop_id, lut = pr->prop_values[i];
		else if (!strcmp(p->name, "GAMMA_LUT_SIZE"))
			g.lut_size = pr->prop_values[i];
		drmModeFreeProperty(p);
	}
	drmModeFreeObjectProperties(pr);
	// An MT8163 device tree from before its CCORR's fallback was mediatek,mt8183-disp-ccorr has the
	// driver write 1.0 as 0x800, which the block reads as -2.0: no matrix there rather than a wrong one.
	char compat[128] = { 0 };
	int fd = open("/proc/device-tree/soc/ccorr@1400d000/compatible", O_RDONLY | O_CLOEXEC);
	if (fd >= 0) {
		ssize_t n = read(fd, compat, sizeof(compat) - 1);
		close(fd);
		for (ssize_t i = 0; i < n; i++)
			if (!compat[i])
				compat[i] = ' ';
		if (strstr(compat, "mt8163-disp-ccorr") && strstr(compat, "mt8192-disp-ccorr")) {
			say("the CCORR's device tree gives the wrong coefficient scale; no color matrix");
			g.ctm_prop = 0, ctm = 0;
		}
	}
	if (!g.lut_prop || g.lut_size < 2)
		g.lut_prop = 0, g.lut_size = 0;
	g.ctm_set = ctm != 0, g.lut_set = lut != 0;
}

// set_blob sets prop to a blob of data, a commit that waits for the vblank it takes effect at.
static int set_blob(uint32_t prop, const void *data, size_t size)
{
	uint32_t blob;
	if (drmModeCreatePropertyBlob(g.drm, data, size, &blob))
		return -errno;
	int err = drmModeObjectSetProperty(g.drm, g.crtc, DRM_MODE_OBJECT_CRTC, prop, blob) ? -errno : 0;
	drmModeDestroyPropertyBlob(g.drm, blob); // the CRTC's state keeps its own reference
	return err;
}

// set_color puts c (or the identity, for what is not given) into the CRTC's color blocks. Mainline
// mediatek-drm leaves a block as it was when its property is cleared, so the identity is set, not
// nothing: the MT8183's CCORR at the identity passes pixels through exactly (1.0 is 1024 there), and
// its GAMMA stays in relay until a curve is first set.
static int set_color(uint32_t flags, const struct color *c)
{
	int err = 0;
	if (g.ctm_prop && ((flags & 1) || g.ctm_set)) {
		struct drm_color_ctm ctm;
		for (int i = 0; i < 9; i++) {
			int64_t v = (flags & 1) ? c->m[i] : (i % 4 == 0 ? 65536 : 0);
			uint64_t mag = (uint64_t)(v < 0 ? -v : v) << 16; // 16.16 to S31.32, sign and magnitude
			ctm.matrix[i] = v < 0 ? mag | 1ULL << 63 : mag;
		}
		err = set_blob(g.ctm_prop, &ctm, sizeof(ctm));
		g.ctm_set = 1;
	}
	if (!err && g.lut_prop && ((flags & 2) || g.lut_set)) {
		struct drm_color_lut *lut = calloc(g.lut_size, sizeof(*lut));
		if (!lut)
			return -ENOMEM;
		for (uint32_t k = 0; k < g.lut_size; k++) {
			uint32_t x = k * 255 * 256 / (g.lut_size - 1); // the input, 8.8 fixed point
			uint32_t i = x >> 8, f = x & 255, j = i < 255 ? i + 1 : 255;
			uint16_t *ch[3] = { &lut[k].red, &lut[k].green, &lut[k].blue };
			for (int n = 0; n < 3; n++)
				*ch[n] = (flags & 2) ? (uint16_t)((c->curve[n][i] * (256 - f) + c->curve[n][j] * f) >> 8)
						     : (uint16_t)(x * 65535 / (255 * 256));
		}
		err = set_blob(g.lut_prop, lut, g.lut_size * sizeof(*lut));
		free(lut);
		g.lut_set = 1;
	}
	return err;
}

static int color(struct req *r, int *fd, struct rep *out)
{
	if (!g.open)
		return -ENODEV;
	uint32_t flags = r->a[0] & 3;
	int err = 0;
	if (flags && (err = shm_take(&g.color, fd, sizeof(struct color))))
		return err;
	if (g.fb >= 0) {
		// No color blocks behind the framebuffer: the matrix goes into the shaders that draw the
		// panel's pixels, and what is on the panel is drawn again with it, as a block would have
		// changed it without a new frame.
		const struct color *c = g.color.p;
		g.ctm_on = 0;
		for (int i = 0; (flags & 1) && i < 9; i++) {
			g.ctm[i % 3 * 3 + i / 3] = c->m[i] / 65536.0f;
			if (c->m[i] != (i % 4 == 0 ? 65536 : 0))
				g.ctm_on = 1;
		}
		out->a[0] = 0, out->a[1] = 1;
		return g.canvas_shown ? redraw() : 0;
	}
	err = set_color(flags, g.color.p);
	out->a[0] = g.lut_size;
	out->a[1] = (g.ctm_prop ? 1 : 0) | (g.lut_prop ? 2 : 0);
	return err;
}

// ---- the camera ----

static int target(GLuint *tex, GLuint *fbo, uint32_t w, uint32_t h)
{
	if (!*tex) {
		*tex = texture();
		glGenFramebuffers(1, fbo);
	}
	glBindTexture(GL_TEXTURE_2D, *tex);
	glTexImage2D(GL_TEXTURE_2D, 0, GL_RGBA, w, h, 0, GL_RGBA, GL_UNSIGNED_BYTE, NULL);
	glBindFramebuffer(GL_FRAMEBUFFER, *fbo);
	glFramebufferTexture2D(GL_FRAMEBUFFER, GL_COLOR_ATTACHMENT0, GL_TEXTURE_2D, *tex, 0);
	return glCheckFramebufferStatus(GL_FRAMEBUFFER) == GL_FRAMEBUFFER_COMPLETE ? 0 : -EINVAL;
}

// dma_target makes the linear buffer a YUYV picture of w x h is drawn into, w/2 x h RGBA texels
// whose bytes in memory are R, G, B, A (DRM's ABGR8888), and exports it as a dmabuf.
static int dma_target(uint32_t w, uint32_t h, int *fd, uint32_t *stride)
{
	*fd = -1;
	if (g.dma_bo && g.dma_w == w && g.dma_h == h)
		return 0;
	if (g.dma_bo) {
		glDeleteFramebuffers(1, &g.dma_fbo);
		glDeleteTextures(1, &g.dma_tex);
		destroy_image(g.dpy, g.dma_img);
		gbm_bo_destroy(g.dma_bo);
		g.dma_bo = NULL;
	}
	struct gbm_bo *bo = gbm_bo_create(g.gbm, w / 2, h, GBM_FORMAT_ABGR8888, GBM_BO_USE_RENDERING | GBM_BO_USE_LINEAR);
	if (!bo)
		return -ENOMEM;
	int dfd = gbm_bo_get_fd(bo);
	EGLint attrs[] = {
		EGL_WIDTH, (EGLint)(w / 2), EGL_HEIGHT, (EGLint)h,
		EGL_LINUX_DRM_FOURCC_EXT, GBM_FORMAT_ABGR8888,
		EGL_DMA_BUF_PLANE0_FD_EXT, dfd,
		EGL_DMA_BUF_PLANE0_OFFSET_EXT, 0,
		EGL_DMA_BUF_PLANE0_PITCH_EXT, (EGLint)gbm_bo_get_stride(bo),
		EGL_NONE };
	if (!create_image || !image_texture) {
		close(dfd);
		gbm_bo_destroy(bo);
		return -ENOSYS;
	}
	EGLImageKHR img = create_image(g.dpy, EGL_NO_CONTEXT, EGL_LINUX_DMA_BUF_EXT, NULL, attrs);
	if (img == EGL_NO_IMAGE_KHR) {
		close(dfd);
		gbm_bo_destroy(bo);
		return -EINVAL;
	}
	glGenTextures(1, &g.dma_tex);
	glBindTexture(GL_TEXTURE_2D, g.dma_tex);
	image_texture(GL_TEXTURE_2D, img);
	glGenFramebuffers(1, &g.dma_fbo);
	glBindFramebuffer(GL_FRAMEBUFFER, g.dma_fbo);
	glFramebufferTexture2D(GL_FRAMEBUFFER, GL_COLOR_ATTACHMENT0, GL_TEXTURE_2D, g.dma_tex, 0);
	if (glCheckFramebufferStatus(GL_FRAMEBUFFER) != GL_FRAMEBUFFER_COMPLETE) {
		glBindFramebuffer(GL_FRAMEBUFFER, 0);
		glDeleteFramebuffers(1, &g.dma_fbo);
		glDeleteTextures(1, &g.dma_tex);
		g.dma_fbo = g.dma_tex = 0;
		destroy_image(g.dpy, img);
		gbm_bo_destroy(bo);
		close(dfd);
		return -EINVAL;
	}
	g.dma_bo = bo, g.dma_img = img, g.dma_w = w, g.dma_h = h;
	*fd = dfd;
	*stride = gbm_bo_get_stride(bo);
	return 0;
}

static int develop(struct req *r, int fds[3], struct rep *out, int *out_fd)
{
	uint32_t w = r->a[0], h = r->a[1], bpl = r->a[2], bluefirst = r->a[3], mode = r->a[4];
	int err;
	if (mode > 3 || !side_ok(w) || !side_ok(h) || bpl == 0 || bpl > 2 * MAX_SIDE ||
	    (uint64_t)bpl * 4 < (uint64_t)w * 5 || w % 8 || h % 2)
		return -EINVAL;
	uint64_t need = mode == 0 ? (uint64_t)w * h * 4 : mode == 3 ? (uint64_t)w * h * 3 / 2 : (uint64_t)w * h * 2;
	if ((err = shm_take(&g.raw, &fds[0], (uint64_t)bpl * h)) || (err = shm_take(&g.tables, &fds[1], 3 * 2048)))
		return err;
	// The out buffer is taken whenever it is passed, used or not, so a later read-back finds it mapped.
	if ((fds[2] >= 0 || mode != 2) && (err = shm_take(&g.out, &fds[2], mode == 2 ? 1 : need)))
		return err;
	if (!eglMakeCurrent(g.dpy, EGL_NO_SURFACE, EGL_NO_SURFACE, g.ctx))
		return -EIO;
	if (!g.raw_tex) {
		g.raw_tex = texture();
		g.tab_tex = texture();
	}
	glActiveTexture(GL_TEXTURE0);
	glBindTexture(GL_TEXTURE_2D, g.raw_tex);
	if (w != g.dw || h != g.dh || bpl != g.dbpl) {
		glTexImage2D(GL_TEXTURE_2D, 0, GL_LUMINANCE, bpl, h, 0, GL_LUMINANCE, GL_UNSIGNED_BYTE, NULL);
		if ((err = target(&g.smp_tex, &g.smp_fbo, w, h)) || (err = target(&g.rgb_tex, &g.rgb_fbo, w, h)) ||
		    (err = target(&g.yuyv_tex, &g.yuyv_fbo, w / 2, h)))
			return err;
		g.dw = w, g.dh = h, g.dbpl = bpl;
		glActiveTexture(GL_TEXTURE0);
		glBindTexture(GL_TEXTURE_2D, g.raw_tex);
	}
	double t0 = debug ? now_ms() : 0;
	glTexSubImage2D(GL_TEXTURE_2D, 0, 0, 0, bpl, h, GL_LUMINANCE, GL_UNSIGNED_BYTE, g.raw.p);
	glActiveTexture(GL_TEXTURE1);
	glBindTexture(GL_TEXTURE_2D, g.tab_tex);
	glTexImage2D(GL_TEXTURE_2D, 0, GL_LUMINANCE, 2048, 3, 0, GL_LUMINANCE, GL_UNSIGNED_BYTE, g.tables.p);

	glDisable(GL_BLEND);
	glBindFramebuffer(GL_FRAMEBUFFER, g.smp_fbo);
	glViewport(0, 0, w, h);
	glUseProgram(g.p_unpack);
	glActiveTexture(GL_TEXTURE0);
	glBindTexture(GL_TEXTURE_2D, g.raw_tex);
	glUniform1i(glGetUniformLocation(g.p_unpack, "raw"), 0);
	glUniform2f(glGetUniformLocation(g.p_unpack, "size"), w, h);
	glUniform1f(glGetUniformLocation(g.p_unpack, "bpl"), bpl);
	quad();

	glBindFramebuffer(GL_FRAMEBUFFER, g.rgb_fbo);
	glUseProgram(g.p_develop);
	glActiveTexture(GL_TEXTURE0);
	glBindTexture(GL_TEXTURE_2D, g.smp_tex);
	glUniform1i(glGetUniformLocation(g.p_develop, "samples"), 0);
	glUniform1i(glGetUniformLocation(g.p_develop, "tables"), 1);
	glUniform2f(glGetUniformLocation(g.p_develop, "size"), w, h);
	glUniform1f(glGetUniformLocation(g.p_develop, "bluefirst"), bluefirst);
	quad();
	double t1 = 0, t2 = 0;
	if (debug) {
		t1 = now_ms();
		glFinish();
		t2 = now_ms();
	}
	if (mode == 1 || mode == 2) {
		if (mode == 2) {
			uint32_t stride = 0;
			if ((err = dma_target(w, h, out_fd, &stride)))
				return err;
			if (*out_fd >= 0)
				out->a[0] = 1, out->a[1] = stride;
			glBindFramebuffer(GL_FRAMEBUFFER, g.dma_fbo);
		} else {
			glBindFramebuffer(GL_FRAMEBUFFER, g.yuyv_fbo);
		}
		glViewport(0, 0, w / 2, h);
		glUseProgram(g.p_yuyv);
		glActiveTexture(GL_TEXTURE0);
		glBindTexture(GL_TEXTURE_2D, g.rgb_tex);
		glUniform1i(glGetUniformLocation(g.p_yuyv, "rgb"), 0);
		glUniform2f(glGetUniformLocation(g.p_yuyv, "size"), w, h);
		quad();
		if (mode == 1)
			glReadPixels(0, 0, w / 2, h, GL_RGBA, GL_UNSIGNED_BYTE, g.out.p);
		else
			glFinish(); // the encoder reads it as soon as the reply is out
	} else if (mode == 3) {
		uint8_t *dst = g.out.p;
		for (int pl = 0; pl < 3; pl++) {
			uint32_t pw = pl ? w / 2 : w, ph = pl ? h / 2 : h;
			if (!g.plane_tex[pl] || w != g.plw || h != g.plh) {
				if ((err = target(&g.plane_tex[pl], &g.plane_fbo[pl], pw / 4, ph)))
					return err;
				if (pl == 2)
					g.plw = w, g.plh = h;
			}
			glBindFramebuffer(GL_FRAMEBUFFER, g.plane_fbo[pl]);
			glViewport(0, 0, pw / 4, ph);
			glUseProgram(g.p_planar);
			glActiveTexture(GL_TEXTURE0);
			glBindTexture(GL_TEXTURE_2D, g.rgb_tex);
			glUniform1i(glGetUniformLocation(g.p_planar, "rgb"), 0);
			glUniform2f(glGetUniformLocation(g.p_planar, "size"), w, h);
			glUniform1f(glGetUniformLocation(g.p_planar, "plane"), pl);
			quad();
			glReadPixels(0, 0, pw / 4, ph, GL_RGBA, GL_UNSIGNED_BYTE, dst);
			dst += (size_t)pw * ph;
		}
	} else {
		glReadPixels(0, 0, w, h, GL_RGBA, GL_UNSIGNED_BYTE, g.out.p);
	}
	if (debug)
		say("develop %ux%u mode %u: upload+submit %.1f ms, shader %.1f ms, convert+out %.1f ms",
		    w, h, mode, t1 - t0, t2 - t1, now_ms() - t2);
	glBindFramebuffer(GL_FRAMEBUFFER, 0);
	return glGetError() == GL_NO_ERROR ? 0 : -EIO;
}

// ---- the socket ----

static int receive(int sock, struct req *r, int fds[3])
{
	char cbuf[CMSG_SPACE(3 * sizeof(int))];
	struct iovec iov = { r, sizeof(*r) };
	struct msghdr m = { .msg_iov = &iov, .msg_iovlen = 1, .msg_control = cbuf, .msg_controllen = sizeof(cbuf) };
	fds[0] = fds[1] = fds[2] = -1;
	ssize_t n = recvmsg(sock, &m, MSG_CMSG_CLOEXEC);
	if (n <= 0)
		return n == 0 ? 0 : -1;
	// Up to three descriptors are kept; any more, or any with a message of the wrong size, are closed.
	int kept = 0;
	for (struct cmsghdr *c = CMSG_FIRSTHDR(&m); c; c = CMSG_NXTHDR(&m, c))
		if (c->cmsg_level == SOL_SOCKET && c->cmsg_type == SCM_RIGHTS) {
			int k = (c->cmsg_len - CMSG_LEN(0)) / sizeof(int);
			int got[8];
			memcpy(got, CMSG_DATA(c), (k > 8 ? 8 : k) * sizeof(int));
			for (int i = 0; i < k && i < 8; i++) {
				if (n == sizeof(*r) && kept < 3)
					fds[kept++] = got[i];
				else
					close(got[i]);
			}
		}
	return n == sizeof(*r) ? 1 : -1;
}

// reset_color is `techo5-gpu --reset-color`: the CRTC's color blocks put back to the identity, and
// nothing else (no GL). The kernel keeps a CTM and GAMMA_LUT set on the CRTC after the process that set
// them is gone, so a helper that died with the night's tint on left it on the panel, under the
// framebuffer echod draws on instead, which tints on the cores as well. echod runs this once the
// helper has exited.
static int reset_color(void)
{
	g.drm = open_card();
	if (g.drm < 0) { // the framebuffer's panel has no color blocks to keep anything
		if (getenv("TECHO5_GPU_FB_TEST"))
			return 0;
		if (access("/dev/mali0", F_OK))
			return 1; // a DRM board whose card is gone: not the framebuffer path's to answer for
		gpufreq_write(0); // a helper killed with the clock held leaves it to the kernel again
		return !access("/dev/fb0", F_OK) ? 0 : 1;
	}
	drmModeRes *res = drmModeGetResources(g.drm);
	if (!res)
		return 1;
	for (int c = 0; c < res->count_connectors && !g.crtc; c++) {
		drmModeConnector *conn = drmModeGetConnector(g.drm, res->connectors[c]);
		if (conn && conn->connection == DRM_MODE_CONNECTED && conn->count_modes) {
			drmModeEncoder *enc = conn->encoder_id ? drmModeGetEncoder(g.drm, conn->encoder_id) : NULL;
			g.crtc = enc && enc->crtc_id ? enc->crtc_id : res->count_crtcs > 0 ? res->crtcs[0] : 0;
			drmModeFreeEncoder(enc);
		}
		drmModeFreeConnector(conn);
	}
	drmModeFreeResources(res);
	if (!g.crtc)
		return 1;
	color_props();
	if (!g.ctm_set && !g.lut_set)
		return 0;
	int err = set_color(0, NULL);
	if (err)
		say("could not put the panel's color back: %s", strerror(-err));
	return err ? 1 : 0;
}

int main(int argc, char **argv)
{
	if (argc > 1 && !strcmp(argv[1], "--reset-color"))
		return reset_color();
	if (argc > 1 && !strcmp(argv[1], "--check-shader"))
		return check_shader();
	if (argc > 1 && !strcmp(argv[1], "--mm21"))
		return mm21_cli(argc, argv, 0);
	if (argc > 1 && !strcmp(argv[1], "--nv12"))
		return mm21_cli(argc, argv, 1);
	int sock = 3;
	debug = getenv("TECHO5_GPU_DEBUG") != NULL;
	// On kbase (the MT8163 boards), a context the driver ended would otherwise leave this presenting
	// the same picture for good: the Mesa patch then ends the process (tools/linux/patches/mesa/0004),
	// echod sees it go, draws on the cores, and starts a helper again later.
	setenv("PAN_KBASE_EXIT_ON_LOSS", "1", 0);
	int err = gl_start(), deferred = 0;
	struct req r;
	int fds[3];
	for (;;) {
		// A frame that moves by itself is drawn again on its clock until a request comes.
		int wait = fx_wait();
		if (wait < 0 && fxs.n)
			wait = FXS_SPAN; // nothing moves any more: the window of its frames is said once it is over
		if (wait >= 0) {
			struct pollfd pf = { sock, POLLIN, 0 };
			int ready = poll(&pf, 1, wait);
			if (ready == 0) {
				if (!g.fx_every && !g.sf_every) {
					fxs_flush();
					continue;
				}
				// Stopped by a failure, which the next request is told of.
				fxs.again = 1;
				if (err || deferred || (deferred = fx_again()))
					g.fx_every = g.sf_every = 0;
				fxs.again = 0;
				continue;
			}
		}
		g.fx_every = g.sf_every = 0; // any request ends it
		int got = receive(sock, &r, fds);
		if (got <= 0)
			break;
		struct rep out = { 0 };
		int out_fd = -1;
		if (err)
			out.status = err;
		else if (deferred && (r.op == OP_SYNC || r.op == OP_PRESENT || r.op == OP_PRESENT_FRAME ||
					r.op == OP_PRESENT_MM21 || r.op == OP_PRESENT_NV12 ||
					r.op == OP_FX_PRESENT || r.op == OP_FX_ADDON))
			// The frame presented early did not reach the panel: said to the screen's own next
			// request (a sync or the next frame), with nothing of it done. Any other request (the
			// lift, the color) goes on as asked, and the failure waits for the screen.
			out.status = deferred, deferred = 0;
		else
			switch (r.op) {
			case OP_HELLO:
				snprintf(out.text, sizeof(out.text), "%s", g.gpu);
				break;
			case OP_DISPLAY_OPEN:
				out.status = display_open(&r, &fds[0], &out);
				break;
			case OP_PRESENT:
				out.status = present(&r, &out);
				break;
			case OP_PRESENT_FRAME:
				out.status = present_frame(&r, &fds[0]);
				break;
			case OP_PRESENT_MM21:
				out.status = present_mm21(&r, &fds[0], 0);
				break;
			case OP_PRESENT_NV12:
				out.status = present_mm21(&r, &fds[0], 1);
				break;
			case OP_NV12_CHECK:
				out.status = mm21_check(&r, fds, 1);
				break;
			case OP_MM21_CHECK:
				out.status = mm21_check(&r, fds, 0);
				break;
			case OP_DEVELOP:
				out.status = develop(&r, fds, &out, &out_fd);
				break;
			case OP_BLANK:
				out.status = blank(r.a[0]);
				break;
			case OP_COLOR:
				out.status = color(&r, &fds[0], &out);
				break;
			case OP_LIFT:
				out.status = lift(&r);
				break;
			case OP_SYNC:
				break;
			case OP_FX_PROGRAM:
				out.status = fx_set_program(&r, &fds[0], &out);
				break;
			case OP_FX_TEXTURE:
				out.status = fx_set_texture(&r, &fds[0]);
				break;
			case OP_FX_PRESENT:
				out.status = fx_present(&r, &fds[0], &out);
				break;
			case OP_FX_PASS:
				out.status = fx_pass_draw(&r, &fds[0]);
				break;
			case OP_FX_ITEMS:
				out.status = fx_items_take(&r, fds);
				break;
			case OP_FX_ADDON:
				out.status = addon_present(&r, &fds[0], &out);
				break;
			case OP_FX_SURFACE:
				out.status = surface_add(&r, &fds[0], &out);
				break;
			default:
				out.status = -ENOSYS;
			}
		// Whatever was passed and not taken (shm_take sets what it takes to -1) is closed: a request
		// that uses no buffer, or was refused, must not leave descriptors behind.
		for (int i = 0; i < 3; i++)
			if (fds[i] >= 0)
				close(fds[i]);
		char cbuf[CMSG_SPACE(sizeof(int))];
		struct iovec iov = { &out, sizeof(out) };
		struct msghdr m = { .msg_iov = &iov, .msg_iovlen = 1 };
		if (out_fd >= 0) {
			m.msg_control = cbuf, m.msg_controllen = sizeof(cbuf);
			struct cmsghdr *c = CMSG_FIRSTHDR(&m);
			c->cmsg_level = SOL_SOCKET, c->cmsg_type = SCM_RIGHTS, c->cmsg_len = CMSG_LEN(sizeof(int));
			memcpy(CMSG_DATA(c), &out_fd, sizeof(int));
		}
		ssize_t sent = sendmsg(sock, &m, 0);
		if (out_fd >= 0)
			close(out_fd);
		if (sent != sizeof(out))
			break;
		// A failure already waiting for the screen is kept: a later one does not hide it.
		if (later) {
			int e = later();
			if (!deferred)
				deferred = e;
			later = NULL;
		}
	}
	clock_down();
	return 0;
}
