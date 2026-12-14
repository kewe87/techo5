# TECHO5 Jarvis Edition (this fork)

This repository is a fork of [HuskerMinion/techo5](https://github.com/HuskerMinion/techo5), kept by
[kewe87](https://github.com/kewe87). It is TECHO5 with a few additions, made for one device and tried on it: an
**Echo Show 8 2nd gen**. Everything else is TECHO5 as it is upstream, under the same MIT license, and the credit
for it is the original authors'.

It is not the project and does not speak for it. A problem with TECHO5 itself belongs in
[its issues](https://github.com/HuskerMinion/techo5/issues); one that only this fork has belongs in this
repository's.

The fork shows itself as **TECHO5 Jarvis Edition**: the splash, the title and head of the setup page and the
release titles carry the name, with "Jarvis Edition" as a line under the TECHO5 wordmark. Everything technical keeps
the name TECHO5 (paths, services, binaries, the Go module, the add-on API, the update logic), so that merging the
original and running its add-ons keep working.

> **Disclaimer.** This is an independent, non-commercial fan project. It is not affiliated with, endorsed by or sponsored by Marvel, The Walt Disney Company or their affiliates. "J.A.R.V.I.S." is used only to describe the style of the look; all trademarks belong to their owners. No artwork, logos, audio or footage from any film or franchise is included: every graphic is drawn by code.

## Thanks

This edition stands on the work of the TECHO5 project. A big thank you to HuskerMinion and everyone who contributes to TECHO5 for a great project: old Echo devices turned into private, local Home Assistant satellites, built with care, documented in detail, and open to contributions. Thanks as well to the projects TECHO5 builds on, such as EchoLocal. If you like this edition, please support the original: https://github.com/HuskerMinion/techo5

## What is different

### The Jarvis look

A heads-up display look, in two parts (it was offered upstream as a pull request, which was closed in favor of
add-ons, see [techo5-jarvis](#as-an-add-on) below).

- **The turn screen "Jarvis"** (Settings, Turn screen). A ring in the middle of the page, cyan with a white-hot
  core, under a header with the name, J.A.R.V.I.S., and what the ring is doing: listening, understood,
  processing, responding, done, or error. While it listens, the inner ring and the ticks follow your voice; at the
  moment it has heard enough there is a beat (the inner ring snaps in and flashes, a ripple runs out, the header
  says understood); thinking, three arcs race round the thin ring and a sweep scans round with the ticks rising in
  its wake; answering, the main ring blooms and the core pulses with the answer's level. It shows no words of the
  turn. A request that failed turns the ring amber over the line that says why; at night the colors are dim red
  as the other turn screens'; on a light skin it is dark lines with no glow. When an add-on's page comes up in
  answer to a voice request (TECHO5 1.6.75), the ring is drawn over that page, smaller and without the header, as
  the other picture turn screens are.
- **The skin "Jarvis"** (Settings, Screen skin). A near-black ground with cyan and amber, the Saira font, glowing
  cards, and behind the home clock a faint grid, brackets in the corners and the ring at rest.

### The pages of the skin Jarvis

**Only with the skin Jarvis, on the Show 8.** The weather page, the rain map (the page the weather page's
"Radar" key opens) and the calendar are laid out anew for that skin, in one frame: the name of the page and the
time at the top, a column on the left, a board with corner brackets, and the small ring at the bottom left. The
skin's pack names the layout (`"pages": {"layout": "command"}`, `skinpacks/jarvis.json`); every other skin, and
every other device, has these pages as they were. The pictures below are rendered from example data (the screen
language is German).

- **Weather.** Today fills the column: the picture of the sky, the reading, the words, the day's high and low and
  the chance of rain. The next five days are rows on the board, each with a bar for its range of temperature,
  all five on one scale. The foot holds the key to the rain map. Nothing new is fetched: it is the same forecast
  the old page showed.
- **Rain map.** The column holds the time of the picture, the legend in the rain map's own colors and the
  warnings. The board holds the whole map, reduced once per picture, with home, the towns and the warnings'
  shapes on it; under it the credit, a note, the loop of pictures and the key back to the forecast. While the map
  is not there, the column says why and the board stays empty.
- **Calendar.** Month, Week, Day, Coming up and the event window are drawn in the same frame. Month and Week have
  the narrow column and the broad board, Day and Coming up the wide column. What a finger can do is what it could
  before. The Day is always on its hours here: the list the "Day timeline" switch turns on is not drawn in this
  layout.

![The weather page of the skin Jarvis](images/pages/jarvis-weather.png)
![The rain map of the skin Jarvis; a plain ground stands in for the map](images/pages/jarvis-radar.png)
![The calendar of the skin Jarvis, Month](images/pages/jarvis-calendar.png)

**The ring stays.** In this layout the ring is small, at the bottom left, on the home screen and on every page
that is up. After a talk it does not go: it comes into the corner and stays there. (In the other layouts it is in
the top right corner and gone after a talk.) Its way into the corner is a critically damped spring: 98 % of the
way in 416 ms, worked out by the GPU from the numbers the daemon gives it, so that a new target in the middle of
the way carries on without a corner in the path. Nothing is drawn into the ring's field and no finger is the
page's there.

**Small animations, drawn by the GPU.** Three built-in shaders lay a little movement over one place of a page:
`sky` over the weather's pictures (today's and the five rows': streaks, flakes, rays, veils and fog for the
state of the sky), `pulse` at home on the rain map, `glow` at the "next" reading in the calendar's column. The page keeps
drawing its still picture; the animation only goes over it, so that where one cannot run (no GPU helper, an old
helper, the shader guard says no, the helper is lost) the still stays whole and the reason is logged once. At most
two places run at once, a run lasts at most 115 s and rests 2.5 s, and the animations stop softly after two
minutes in which nobody used the device or spoke to it. They are the device's own: add-ons cannot use them. How
much they cost has not been measured here, and nothing is claimed about it.

### The ring drawn by the GPU

Where the GPU draws the panel and its helper takes effects (the 2nd gen Show 8's Mali-G72 does), the ring is a
fragment shader: the cores draw the page without it, and the GPU draws the ring over the page, turning it at the
panel's own pace between two requests from the daemon. The daemon asked the GPU about 18 times a second during a
turn and used about 4% of a core; the machine was about 89% idle. Where the GPU cannot, the screen is drawn by the
cores (a light skin, a helper that refuses an effect, a device with no GPU path), and the ring is drawn there as
before, 24 times a second.

The helper (`techo5-gpu`) already had commands for this upstream, and nothing in the daemon used them. This fork
adds the daemon's side: `hardware/gpu/fx.go`, the screen's `SetOverlay`, and a stand-in helper for the tests
(`gputest`). The ring's arithmetic is the cores' (`prepare`, `shade`) written again in GLSL
(`feature/display/jarvis_gpu.go`).

The animations of the pages need two more requests of the helper, 20 (a look drawn from a shader) and 21 (up to
three surfaces at once; `hardware/gpu/fx_addon.go`, `fx_surfaces.go`), which the helper in upstream's root
filesystem does not have. That is why a release of this fork carries its own build of `techo5-gpu` (built from
the daemon's commit, `tools/gpu`). With the older helper the pages are drawn without their animations.

### Add-on turn looks

- **A pack is drawn at the pace it asks for**, up to 30 frames a second (it was at most about 15), counted from the
  start of one frame to the next. Measured on the Show 8 2nd gen with one add-on's look: 6.4 frames a second
  before, 13.7 after.
- **A level between two loud steps draws both**, so a swell passes from one step to the next.
- **Drawing programs for a look (`turn3`, `turn.shader`), not upstream's API**: an add-on may give a phase
  a small GLSL program, held to a much smaller language than GLSL by a tokenizer before it goes near a
  compiler (`addonapi.ValidTurnShader`). Only the wire and that checker are in so far; no device draws a
  program yet and every answer is "frames". See [turn3](addon-api.md#turn3-drawing-programs-turnshader-a-fork-extension).

### What a device starts with

On the Show's builds (Echo Show, Skylight, ThinkSmart; not the Spot, the Dots or the Panel, which keep upstream's
defaults) the look is set from the start:

| Setting | Upstream | This fork |
|---|---|---|
| Screen skin | None | Jarvis |
| Turn screen | Classic | Jarvis |
| Clock style | Classic | Words |
| Theme | Ember | Midnight |
| Font | Go | Saira |
| Wake word, slot 1 | Alexa | Hey Jarvis |

Nothing else is set: the night clock, the language, the sounds and the idle picture are as upstream's.

It is set once, not as a default, because the settings file cannot tell "never chosen" from "chosen as the default"
(`config.go`). A key in it, `edition.applied`, says the device has had it.

- **A new device, a reset for someone else and a gift install** get all of it, the wake word included.
- **A device that comes from upstream with its settings** gets the look once, at its first start on this firmware,
  and only where a setting is empty or upstream's own (skin none, Classic clock, Ember, Go). A skin, a font, a clock
  style or a theme chosen on purpose is kept. A skin left on None on purpose is not told from one never chosen, and
  is set too. The wake word is not touched: a device that listened for "Alexa" still does.
- **After that nothing is set again.** A device on Classic stays on Classic, through restarts and updates. A settings
  file restored from a backup keeps what the file says; the key is the device's own and never travels in a file.

To go back: Settings, Screen skin None; Turn screen Classic; Clock style Classic; Theme and Font as wanted; the wake
word on the setup page or in Home Assistant. A reset for someone else puts the whole look on again.

The Jarvis turn screen shows none of the words of a turn, neither what was heard nor the answer, only the ring and
what it is doing (a request that failed says why). To read the words, choose Classic or Cue and captions.

"Hey Jarvis" is a wake word of the same kind as the others the image carries; how often it wakes the device by
mistake has not been measured here.

### Updates and versions

A device on this firmware follows this fork's releases, not upstream's, and takes a manifest only with this fork's
signature (`echod/internal/update/trust.go`, `tools/techo5lib.py`; the public key is
`O+W5g4l/IhZ5hn9h2ayOLbXMpSfXsNK3YzT+MhoAVDM=`). A device that takes an update from here runs what this fork
published, as root, so trust it as you would the original's maintainer.

Releases are named `vX.Y.Z.N_kw87`: `X.Y.Z` is the TECHO5 release they are built on, `N` counts this fork's own
releases on that base (`v1.6.75.1_kw87`, then `v1.6.75.2_kw87`; on the next base it starts again, at
`v1.6.76.1_kw87`), and the part after the underscore marks the fork. The device ranks versions by their numbers,
as many as there are: `v1.6.75.1` is past `v1.6.75` and below `v1.6.76`. Home Assistant's ESPHome integration
leaves the underscore part out when it ranks two versions, and a manifest with more than four numbers is refused.
This fork's first release was named `v1.6.75_kw87` (three numbers, and 1.6.75 although its base was 1.6.73). A
firmware that old knows three numbers only and takes no manifest with four, so the first install of the new naming
is made by hand (`slotctl install`), and the old release must not stay the feed's latest.

**The add-on catalog is the original's, and it loads.** The Add-ons card reads TECHO5's add-on catalog, from
TECHO5's own releases (`github.com/HuskerMinion/techo5/releases/download/addons/`; the address is compiled in and
is not this fork's). TECHO5's maintainer signs it with the key that signs TECHO5's releases, which is not this
fork's, so for the catalog (`catalog.json` and `catalog-v2.json`) alone this firmware believes either key: this
fork's, or TECHO5's, `KVUuQUbhyKwPBbIneqFEvXYSI+3Hkfu/heCTy5YNVMk=` (`catalogKey` in `trust.go`). A firmware
manifest is still believed with this fork's key only, and a signature made for a catalog (it is made over a
prefix of its own) never verifies a manifest, nor a manifest's a catalog. What follows from it: TECHO5 decides
what appears in the Add-ons card, as it does for any other device; an add-on is still installed only when the
owner agrees to what it asks for, and every file it downloads (its manifest, binary and extra files) is checked
against the size and SHA-256 the catalog gives; and firmware comes from this fork alone.

### What a release holds

The kernel is upstream's of the release it is built on, byte for byte (its image is the same file as in v1.6.73; the
source archive is upstream's too). The root filesystem is upstream's, member by member, with these
differences: **Tailscale and Spotify Connect are left out** (their features report that they are not available,
the code is unchanged), the daemon `usr/local/bin/techo5` and the GPU helper `usr/local/bin/techo5-gpu` are this
fork's builds (mode and owner as upstream's), and `etc/techo5-release` names the fork's version and commit. Nothing
else differs. Releases are built on the maintainer's computer and signed
there; unlike upstream's, they carry no build provenance for the kernel and the root filesystem, which are
upstream's files.

## What has been tried

Only the **Echo Show 8 2nd gen**, on its Mali-G72. The Spot, the Dots, the Panel and the other Shows build and pass
their tests here (every device's build tags), and have not run on a device. The GPU effects have run on one GPU.
The new pages, the ring in the corner and the page animations are shown above as the daemon's tests draw them from
example data; this page gives no figures for their load on the device.

## As an add-on

The Jarvis skin and turn screen are also an add-on for any TECHO5 with add-on skins, with frames made from the
same drawing code:
[kewe87/techo5-jarvis](https://github.com/kewe87/techo5-jarvis). Its ring turns at the pace the add-on pack
format allows and has no GPU shader, which a pack cannot carry.

## Where it is going

Not done yet: the ring behind the home clock turning slowly on the GPU between the minute's frames; the two
changes to add-on turn looks above offered to upstream, with their numbers.

## Keeping up with upstream

This fork is built on TECHO5 v1.6.76 (the release's root filesystem and kernel) and on the original's code up to
commit `34e64cba`, eleven commits after the tag, with the changes above on top. What those eleven bring that is not
for another device: the speaker's write thread runs at nice -10 and add-ons at nice 10, so an add-on that fills the
CPU no longer starves the speaker (the original's measurement: crackle on a Show 5 2nd gen); a video controller stops
only its own video or pending question; the setup page's Resources tries again when the connection comes back. The
rest is for other devices (the Show 5 2nd gen on Linux 6.18, an Echo Dot 5th gen updating in place, the Dot 4th gen
in the Dot releases) or for tests and documents. None of the changes to the root filesystem's scripts in that range
is for the Show 8: they are for the Show 5 2nd gen, so this release's root filesystem keeps upstream's v1.6.76
scripts. Upstream's releases are merged in; the translation table in `docs/translating.md` is made again from the
catalogs (`python3 tools/locale/status.py`) after each merge, as upstream's CI checks it.
