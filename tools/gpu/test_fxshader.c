// test_fxshader.c - runs the Jarvis compositor's program (echod's jarvis_gpu.go) on whatever GLES 2 there is,
// the software one (llvmpipe) with no GPU, through the helper's own code for the program's head and tail,
// its compiler calls and its way of drawing a frame, and compares what it draws with what echod's
// refCompose (dock_compose_test.go) says, at the pixels it names.
//
//	JARVIS_GLSL_DUMP=/tmp/glsl go test -run TestDumpCompositor ./internal/feature/display    (echod/)
//	DOCK_GLSL_DUMP=/tmp/glsl go test -run TestDumpDockFrame ./internal/feature/display    (an add-on's look's)
//	cc -O2 -I/usr/include/libdrm -o test_fxshader test_fxshader.c -lEGL -lGLESv2 -lgbm -ldrm
//	EGL_PLATFORM=surfaceless ./test_fxshader /tmp/glsl [/tmp/glsl/out]
//
// It exits 0 when the program compiled and every pixel is within 3/255 of the reference ("exact"), or at
// least as bright as it, within 3/255 ("atleast": the ring's line, over which the rest of the ring's glow
// lies, which the reference does not have). Nothing here is the helper's own main: it is included with
// that renamed, so the strings and functions under test are the shipped ones.
#define main helper_main
#include "techo5-gpu.c"
#undef main

#include <EGL/eglext.h>

static unsigned char *slurp(const char *dir, const char *name, size_t *n)
{
	char path[512];
	snprintf(path, sizeof(path), "%s/%s", dir, name);
	FILE *f = fopen(path, "rb");
	if (!f) {
		fprintf(stderr, "cannot read %s\n", path);
		exit(2);
	}
	fseek(f, 0, SEEK_END);
	long size = ftell(f);
	fseek(f, 0, SEEK_SET);
	unsigned char *b = malloc(size + 1);
	if (fread(b, 1, size, f) != (size_t)size)
		exit(2);
	b[size] = 0;
	fclose(f);
	if (n)
		*n = size;
	return b;
}

int main(int argc, char **argv)
{
	if (argc < 2) {
		fprintf(stderr, "usage: %s <dump dir> [prefix of the ppm of each case]\n", argv[0]);
		return 2;
	}
	const char *dir = argv[1];
	int w, h, sw, sh, np, side = 0; // side is the second picture's (still.rgba), where the program has one
	char *meta = (char *)slurp(dir, "meta.txt", NULL);
	if (sscanf(meta, "%d %d %d %d %d %d", &w, &h, &sw, &sh, &np, &side) < 5)
		return 2;
	char *src = (char *)slurp(dir, "frame.glsl", NULL);
	unsigned char *page = slurp(dir, "page.rgba", NULL);
	unsigned char *strip = slurp(dir, "strip.rgba", NULL);

	PFNEGLGETPLATFORMDISPLAYEXTPROC getdpy = (PFNEGLGETPLATFORMDISPLAYEXTPROC)eglGetProcAddress("eglGetPlatformDisplayEXT");
	g.dpy = getdpy ? getdpy(EGL_PLATFORM_SURFACELESS_MESA, EGL_DEFAULT_DISPLAY, NULL) : eglGetDisplay(EGL_DEFAULT_DISPLAY);
	EGLint major, minor;
	if (!eglInitialize(g.dpy, &major, &minor)) {
		fprintf(stderr, "eglInitialize failed\n");
		return 2;
	}
	eglBindAPI(EGL_OPENGL_ES_API);
	const EGLint cfgattr[] = { EGL_RENDERABLE_TYPE, EGL_OPENGL_ES2_BIT, EGL_SURFACE_TYPE, EGL_PBUFFER_BIT, EGL_NONE };
	EGLConfig cfg;
	EGLint ncfg;
	if (!eglChooseConfig(g.dpy, cfgattr, &cfg, 1, &ncfg) || !ncfg) {
		fprintf(stderr, "no EGL config\n");
		return 2;
	}
	const EGLint ctxattr[] = { EGL_CONTEXT_CLIENT_VERSION, 2, EGL_NONE };
	g.ctx = eglCreateContext(g.dpy, cfg, EGL_NO_CONTEXT, ctxattr);
	const EGLint pbattr[] = { EGL_WIDTH, 16, EGL_HEIGHT, 16, EGL_NONE };
	EGLSurface surf = eglCreatePbufferSurface(g.dpy, cfg, pbattr);
	if (g.ctx == EGL_NO_CONTEXT || surf == EGL_NO_SURFACE || !eglMakeCurrent(g.dpy, surf, surf, g.ctx)) {
		fprintf(stderr, "no GLES 2 context\n");
		return 2;
	}
	printf("GL %s on %s\n", glGetString(GL_VERSION), glGetString(GL_RENDERER));

	// What the helper has when a frame is drawn: the canvas, the strip as t0, the panel's size.
	g.cw = w, g.ch = h, g.pw = w, g.ph = h, g.gain = 1, g.fb = -1;
	g.canvas_tex = texture();
	glBindTexture(GL_TEXTURE_2D, g.canvas_tex);
	glTexImage2D(GL_TEXTURE_2D, 0, GL_RGBA, w, h, 0, GL_RGBA, GL_UNSIGNED_BYTE, page);
	g.fx_tex[0] = texture();
	glBindTexture(GL_TEXTURE_2D, g.fx_tex[0]);
	glTexImage2D(GL_TEXTURE_2D, 0, GL_RGBA, sw, sh, 0, GL_RGBA, GL_UNSIGNED_BYTE, strip);
	if (side) {
		g.fx_tex[1] = texture();
		glBindTexture(GL_TEXTURE_2D, g.fx_tex[1]);
		glTexParameteri(GL_TEXTURE_2D, GL_TEXTURE_MIN_FILTER, GL_LINEAR);
		glTexParameteri(GL_TEXTURE_2D, GL_TEXTURE_MAG_FILTER, GL_LINEAR);
		glTexImage2D(GL_TEXTURE_2D, 0, GL_RGBA, side, side, 0, GL_RGBA, GL_UNSIGNED_BYTE, slurp(dir, "still.rgba", NULL));
	}

	size_t n = strlen(fs_fx_head) + strlen(src) + strlen(fs_fx_tail) + 1;
	char *fs = malloc(n);
	snprintf(fs, n, "%s%s%s", fs_fx_head, src, fs_fx_tail);
	GLuint prog = program(vs_quad, "", fs);
	if (!prog) {
		fprintf(stderr, "THE PROGRAM DID NOT COMPILE\n");
		return 1;
	}
	printf("compiled and linked: %zu bytes of source\n", strlen(src));

	GLuint tex, fbo;
	glGenTextures(1, &tex);
	glBindTexture(GL_TEXTURE_2D, tex);
	glTexImage2D(GL_TEXTURE_2D, 0, GL_RGBA, w, h, 0, GL_RGBA, GL_UNSIGNED_BYTE, NULL);
	glGenFramebuffers(1, &fbo);
	glBindFramebuffer(GL_FRAMEBUFFER, fbo);
	glFramebufferTexture2D(GL_FRAMEBUFFER, GL_COLOR_ATTACHMENT0, GL_TEXTURE_2D, tex, 0);
	if (glCheckFramebufferStatus(GL_FRAMEBUFFER) != GL_FRAMEBUFFER_COMPLETE) {
		fprintf(stderr, "no framebuffer\n");
		return 2;
	}
	glViewport(0, 0, w, h);
	unsigned char *px = malloc((size_t)w * h * 4);
	int bad = 0;
	for (int c = 0;; c++) {
		char name[64];
		snprintf(name, sizeof(name), "case%d.params", c);
		char path[512];
		snprintf(path, sizeof(path), "%s/%s", dir, name);
		if (access(path, R_OK))
			break;
		size_t pn;
		float *params = (float *)slurp(dir, name, &pn);
		snprintf(name, sizeof(name), "case%d.t", c);
		double t = atof((char *)slurp(dir, name, NULL));
		glUseProgram(prog);
		glUniform1f(glGetUniformLocation(prog, "rotated"), 0);
		panel_uniforms(prog);
		g.fx_t0 = now_ms() - t * 1000;
		fx_draw_with(prog, side ? 3 : 1, np, params);
		glReadPixels(0, 0, w, h, GL_RGBA, GL_UNSIGNED_BYTE, px);
		if (glGetError() != GL_NO_ERROR) {
			fprintf(stderr, "case %d: GL error\n", c);
			bad = 1;
		}
		if (argc > 2) {
			char ppm[600];
			snprintf(ppm, sizeof(ppm), "%s-%d.ppm", argv[2], c);
			FILE *f = fopen(ppm, "wb");
			fprintf(f, "P6\n%d %d\n255\n", w, h);
			for (int y = 0; y < h; y++)
				for (int x = 0; x < w; x++)
					fwrite(px + ((size_t)(h - 1 - y) * w + x) * 4, 1, 3, f);
			fclose(f);
		}
		snprintf(name, sizeof(name), "case%d.probes", c);
		char *probes = (char *)slurp(dir, name, NULL);
		int total = 0, fail = 0;
		double worst = 0;
		for (char *line = strtok(probes, "\n"); line; line = strtok(NULL, "\n")) {
			char cls[16];
			int x, y;
			double r, gg, b;
			if (sscanf(line, "%15s %d %d %lf %lf %lf", cls, &x, &y, &r, &gg, &b) != 6)
				continue;
			const unsigned char *p = px + ((size_t)(h - 1 - y) * w + x) * 4;
			double want[3] = { r * 255, gg * 255, b * 255 }, got[3] = { p[0], p[1], p[2] };
			int atleast = !strcmp(cls, "atleast");
			total++;
			for (int i = 0; i < 3; i++) {
				double d = got[i] - want[i];
				if (atleast ? d < -3 : (d < -3 || d > 3)) {
					if (fail++ < 5)
						fprintf(stderr, "case %d %s (%d,%d) channel %d: the program %.1f, the reference %.1f\n", c, cls, x, y, i, got[i], want[i]);
					break;
				}
				if (!atleast && (d < 0 ? -d : d) > worst)
					worst = d < 0 ? -d : d;
			}
		}
		printf("case %d (t = %.2f s): %d pixels, %d off, the worst exact one by %.2f of 255\n", c, t, total, fail, worst);
		if (fail || !total)
			bad = 1;
	}
	puts(bad ? "FAIL" : "OK");
	return bad;
}
