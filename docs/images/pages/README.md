# The pictures of the Jarvis Edition

Made with the code the device draws with, from made-up data: no real calendar, place or forecast. `jarvis-*.png`
are the pages in this edition's look, `techo5-*.png` the same data in TECHO5's own look (no skin). `talk.gif`,
`radar.gif` and `sky.gif` are drawn through the real GPU helper, on a computer (Mesa's software renderer), so they
show what is drawn, not how fast a device draws it.

They come from `echod/internal/feature/display/page_story_shots_test.go`, on Linux:

```
cc -O2 -o /tmp/techo5-gpu tools/gpu/techo5-gpu.c $(pkg-config --cflags --libs egl glesv2 gbm libdrm) -lm
cd echod
EGL_PLATFORM=surfaceless STORY_SHOTS=/tmp/story STORY_HELPER=/tmp/techo5-gpu go test -run TestStory ./internal/feature/display
cd /tmp/story
ffmpeg -framerate 12.5 -i talk/%03d.png -vf "scale=640:-1:flags=lanczos,split[a][b];[a]palettegen=max_colors=96:stats_mode=diff[p];[b][p]paletteuse=dither=none:diff_mode=rectangle" talk.gif
ffmpeg -framerate 10 -i radar/%02d.png -vf "scale=640:-1:flags=lanczos,split[a][b];[a]palettegen=max_colors=96[p];[b][p]paletteuse=dither=none:diff_mode=rectangle" radar.gif
```

`sky.gif` is the six `sky/*` series scaled to 144 pixels and put side by side (`hstack=6`), in the same way.
