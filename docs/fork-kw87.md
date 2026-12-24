# TECHO5 Jarvis Edition (this fork)

This repository is a fork of [HuskerMinion/techo5](https://github.com/HuskerMinion/techo5), kept by
[kewe87](https://github.com/kewe87). It is TECHO5 with a few additions, made for one device and tested on it: the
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

## Which devices

| Device | This fork |
|---|---|
| **Echo Show 8 2nd gen** (`athena`, A8H3N2) | **Tested, and runs great.** The releases are for this device |
| Every other device TECHO5 runs on (the other Shows, the Spot, the Dots, the Echo, the Input, ThinkSmart View, Skylight, the Panel app) | **Experimental.** Compiles and passes the automatic tests; never run on a device by us, and no release files. Take [the original](https://github.com/HuskerMinion/techo5) |

## Switching from the original

An Echo Show 8 2nd gen that runs TECHO5 already, the original or an older release of this edition, can be switched
over its USB cable. It cannot get here by itself: a unit takes updates only from the repository its daemon was built
for, and only with that repository's signature.

Plug the running unit into a computer with Python 3 (Windows, Linux or macOS), and from a copy of this repository:

```
python3 tools/switch-athena.py --dry-run
python3 tools/switch-athena.py
```

`--dry-run` checks the unit and the release and writes nothing to the unit. The real run asks once. It then copies
the unit's `state.json` into `backups/<serial>/` on the computer (keep that private), has the unit download the
release's root filesystem over its Wi-Fi, installs it only if its sha256 is the one in the signed release manifest,
into the slot that isn't running (`slotctl install`), restarts, and waits until the new slot is good, which takes five
minutes. Settings stay. From then on the unit takes its updates from this repository.

It stops before writing anything when the unit is not an athena, when the slot it runs is not `good` yet, when a
restart is waiting, or when userdata has no room. A release built on an older TECHO5 than the unit runs may not
understand its settings, and is only installed if you type `OLDER` (or pass `--force`).

| Switch | What it does |
|---|---|
| `--release <tag>` | That release, not the latest |
| `--from-pc` | The computer downloads the file and hands it to the unit on your network, for a unit that cannot reach GitHub. A firewall on the computer has to let Python be reached |
| `--no-watch` | Does not wait for the new slot to be good |
| `--serial <serial>` | Which unit, with several plugged in |
| `--force` | Does not ask |

**Going back.** `python3 tools/switch-athena.py --back` boots the other slot, if it is good, and restarts. **The release
you came from stays there only until the unit installs its next update**, which goes into that slot. Settings saved by
the newer release may not all be understood by the older one.

A new slot is on trial as after any update: if it cannot start, the unit goes back by itself after three tries. When the
release carries another kernel than the unit runs, the unit writes it once the slot is good and restarts a second time
([kernel updates](athena-details.md#kernel-updates)).

> **Not tried on a device yet.** The script has only run against a simulated unit, and going back to the original's
> firmware with `slotctl` has not been tried on a unit. The USB cable stays a root shell, where `slotctl status` shows
> what is in both slots.

## At a glance

![A talk: the home screen, the ring listens, thinks and answers, the weather page comes up and the ring shrinks into the corner and stays](images/pages/talk.gif)

The same made-up data in TECHO5's own look (no skin) and in this edition's. The clocks are not a difference: every
clock style of TECHO5 is here too, and both home screens below show the same one, Words. New on the home screen is the
small ring, which stays in the corner.

| TECHO5 | Jarvis Edition |
|---|---|
| ![Home screen, TECHO5](images/pages/techo5-home.png) | ![Home screen, Jarvis Edition](images/pages/jarvis-home.png) |
| ![Weather, TECHO5](images/pages/techo5-weather.png) | ![Weather, Jarvis Edition](images/pages/jarvis-weather.png) |
| ![Rain map, TECHO5](images/pages/techo5-radar.png) | ![Rain map, Jarvis Edition](images/pages/jarvis-radar.png) |
| ![Calendar, TECHO5](images/pages/techo5-calendar.png) | ![Calendar, Jarvis Edition](images/pages/jarvis-calendar.png) |

The pictures are drawn by the daemon's own code on a computer
([how](images/pages/README.md)); the moving ones do not show the pace on the device.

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
  turn, unless **Show what was heard** is turned on: then yours stand under the ring. A request that failed turns the ring amber over the line that says why; at night the colors are dim red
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
every other device, has these pages as they were. The pictures are [above](#at-a-glance).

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

**The ring stays.** In this layout the ring is small, at the bottom left, on the home screen and on every page
that is up. After a talk it does not go: it comes into the corner and stays there. (In the other layouts it is in
the top right corner and gone after a talk.) Its way into the corner is a critically damped spring: 98 % of the
way in 416 ms, worked out by the GPU from the numbers the daemon gives it, so that a new target in the middle of
the way carries on without a corner in the path. Nothing is drawn into the ring's field and no finger is the
page's there.

**Now and then it turns.** Every few minutes the small ring turns once around, in three seconds, and is back where
it was. The GPU draws it over the page, which is drawn anew only once a second meanwhile. It does not at night,
during a talk, a call or an alarm, or while something else moves on the page (rain, the rain map's loop), and where
the GPU does not draw the screen the ring stays still.

**Small animations, drawn by the GPU.** Three built-in shaders lay a little movement over one place of a page:
`sky` over the weather's pictures (today's and the five rows': streaks, flakes, rays, veils and fog for the
state of the sky), `pulse` at home on the rain map, `glow` at the "next" reading in the calendar's column. The page keeps
drawing its still picture; the animation only goes over it, so that where one cannot run (no GPU helper, an old
helper, the shader guard says no, the helper is lost) the still stays whole and the reason is logged once. At most
two places run at once, a run lasts at most 115 s and rests 2.5 s, and the animations stop softly after two
minutes in which nobody used the device or spoke to it. They are the device's own: add-ons cannot use them. How
much they cost has not been measured here, and nothing is claimed about it.

![The rain map's loop with the pulse at home](images/pages/radar.gif)

![The six skies: clear, cloudy, rain, snow, fog, storm](images/pages/sky.gif)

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
  before, 13.7 with release v1.6.76.1_kw87. The code here has changed since: after a frame it now waits at least as
  long as the frame took to draw, so that a look that is dear to draw leaves the processor half of the time. Such a
  look is slower than in that release; it has not been measured again.
- **A level between two loud steps draws both**, so a swell passes from one step to the next.
- **Drawing programs for a look (`turn3`, `turn.shader`), not upstream's API**: an add-on may give a phase
  a small GLSL program, held to a much smaller language than GLSL by a tokenizer before it goes near a
  compiler (`addonapi.ValidTurnShader`). The 2nd gen Show 8 draws it on the turn's own page once it has passed a
  check on the device; everywhere else, and whenever it may not run (too slow, hot, night), the phase's pictures
  are drawn. Experimental: how warm it
  makes the device over a long time has not been measured. See [turn3](addon-api.md#turn3-drawing-programs-turnshader-a-fork-extension).
- **A look goes into the corner when the answer is a page (`turn4`), not upstream's API**: a look whose every phase
  has a checked drawing program may ask to dock instead of giving way to the forecast or the calendar, may leave a
  still there after the talk, and may have a line across the top that the device draws. The device puts the frame
  together and moves the square; the program is told how far it is. A look that asks for none of this is drawn as
  before. Checked against a reference on a software GL; a Show 8 2nd gen runs it, and how smoothly the square moves there
  has not been measured. See
  [turn4](addon-api.md#turn4-into-the-corner-and-a-header-a-fork-extension).

### A complete look

**An add-on's skin may lay out the device's pages (`skin2`), not upstream's API**: the column and the board the skin Jarvis
has, which readings stand in the column, and small animations, the device's own or the add-on's. The device fills in what is on
the page; the add-on never sees it. See [skin2](addon-api.md#skin2-the-devices-pages-a-fork-extension).

**Complete look** (Settings, Display) puts on the skin and the turn screen of one add-on together. It is there once an
add-on is installed that brings both. *My own choice* brings back the skin and the turn screen from before. Changing
either one alone is your own choice again.

### The wake word during replies

A reply that sounds like the wake word could turn itself down, or stop. **Wake word during replies** (settings, setup
page and Home Assistant) is on as upstream; off, a wake word is not listened for while the device speaks. The stop
word and the mute button still work.

### The devices an answer is about

Ask for a light or a temperature, and an add-on can show it while the device answers (`answer1`; not in upstream yet,
offered there as [#1167](https://github.com/HuskerMinion/techo5/pull/1167)):

- **The firmware tells an add-on which Home Assistant entities the answer is about**, with their state and the room
  each is in, for two minutes (`answer.entities`). It learns them from the action `show_entities`, which a language
  model's tool or an automation calls, or from Home Assistant's own reply where no language model answers.
- **The add-on's page may have controls that work** (`answer.control`): a switch, a brightness, a thermostat's
  setpoint and mode, a blind. Only for the entities of that answer, and only within five seconds of a touch on the
  page. Locks, alarms, scenes, scripts and groups are refused; only blinds, shutters, curtains and the like can be
  opened, every other cover only closed and stopped.
- **With the Jarvis turn screen, the page stands in the frame of the weather and the calendar**, and the ring shrinks
  into its corner beside it.

The firmware brings no such page itself; the add-on [Home Assistant](https://github.com/kewe87/techo5-home) does, with a
blueprint for a language model. See [the add-on interface](addon-api.md).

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
what it is doing (a request that failed says why). **Show what was heard**, under Turn screen in the settings, adds
your own words. To read the answer too, choose Classic or Cue and captions.

"Hey Jarvis" is a wake word of the same kind as the others the image carries; how often it wakes the device by
mistake has not been measured here.

### Updates and versions

A device on this firmware follows this fork's releases, not upstream's, and takes a manifest only with this fork's
signature (`echod/internal/update/trust.go`, `tools/techo5lib.py`; the public key is
`O+W5g4l/IhZ5hn9h2ayOLbXMpSfXsNK3YzT+MhoAVDM=`). A device that takes an update from here runs what this fork
published, as root, so trust it as you would the original's maintainer.

Releases are named `vX.Y.Z.N_kewe87` (`_kw87` up to v1.6.85.1): `X.Y.Z` is the TECHO5 release they are built on, `N` counts this fork's own
releases on that base (`v1.6.86.1_kewe87`, then `v1.6.86.2_kewe87`; on the next base it starts again, at
`v1.6.87.1_kewe87`), and the part after the underscore marks the fork. The device ranks versions by their numbers,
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

**More add-on sources.** Beside the original's catalog the firmware comes with this edition's own,
[kewe87 add-ons](https://github.com/kewe87/techo5-addons), under a key of its own (`editionSource` in
`echod/internal/feature/addons/sources.go`); it can be switched off on the setup page. A device can take add-ons from
other sources too: hold a source's QR code
up to the Show's camera, or type its address, and trust its key once ([how](setup.md#more-than-one-source)). A
source's key is believed for that source's catalog alone. **On a Show, tapping a source lists its add-ons, and they can be
installed there**, after the same list of what each one asks for and the same consent as on the setup page; upstream keeps
installing to the setup page. Adding a source has been tested on a computer, not yet on a
device. The original's **Install your own add-on** (one add-on by the address of its entry, on the setup page, never
from a source) is there beside the sources, as upstream has it: an add-on of your own is not from any source, and its id
may not be one that any source's catalog lists.

### What a release holds

The kernel is upstream's of the release it is built on, byte for byte (its image is the same file as in v1.6.73; the
source archive is upstream's too). The root filesystem is upstream's, member by member, with these
differences: **Tailscale and Spotify Connect are left out** (their features report that they are not available,
the code is unchanged; they are [add-ons](#tailscale-and-spotify-connect)), the daemon `usr/local/bin/techo5` and the GPU helper `usr/local/bin/techo5-gpu` are this
fork's builds (mode and owner as upstream's), and `etc/techo5-release` names the fork's version and commit. Nothing
else differs. Releases are built on the maintainer's computer and signed
there; unlike upstream's, they carry no build provenance for the kernel and the root filesystem, which are
upstream's files.

### Tailscale and Spotify Connect

This edition keeps to the core: what can be an add-on is to come as one, and the firmware knows nothing of any one
add-on. What is left out is in this edition's own [add-on source](https://github.com/kewe87/techo5-addons):
[Spotify Connect](https://github.com/kewe87/techo5-spotify), and [Tailscale](https://github.com/kewe87/techo5-tailscale)
as the way in for a Home Assistant somewhere else. Neither needs root, and neither needs anything from this fork: they
use the add-on interface every TECHO5 has. Both are experimental: they have passed their tests on a computer and start on
an Echo Show 8 2nd gen; playing music and joining a real tailnet have not been tried on a device yet.

## What has been tried

Only the **Echo Show 8 2nd gen**, on its Mali-G72, and there it runs great. The Spot, the Dots, the Panel and the
other Shows build and pass their tests here (every device's build tags), and have not run on a device: take them as
experimental. The GPU effects have run on one GPU. This page gives no figures for the load of the new pages, the ring
in the corner and the page animations on the device.

## As an add-on

The Jarvis skin and turn screen are also an add-on for any TECHO5 with add-on skins, with frames made from the
same drawing code:
[kewe87/techo5-jarvis](https://github.com/kewe87/techo5-jarvis). From 0.5.0 it is the whole look, with the ring as a drawing
program, the pages and the corner, and needs this edition from v1.6.78.1_kw87; 0.3.0 and older, with frames only, run on the
original too. [Aura](https://github.com/kewe87/techo5-aura) is a second look made the same way, with nothing of its own in the
firmware.

## Where it is going

Not done yet: the ring behind the home clock turning slowly on the GPU between the minute's frames. The pace of add-on
turn looks above was offered to upstream and is in it since #1005; other parts that are of use without the Jarvis look
are to be offered as well.

## Keeping up with upstream

The release v1.6.86.1_kewe87 is built on TECHO5 v1.6.86 (its root filesystem and kernel) and on the original's code up to commit
`3a87a246`, 130 commits after the tag.

The code here has moved on since that release: it holds the original's code up to commit `90ca6c04`, 84 commits
after the tag v1.6.87.

Upstream's releases are merged in; the translation table in `docs/translating.md` is made again from the catalogs
(`python3 tools/locale/status.py`) after each merge, as upstream's CI checks it.

The [Home Assistant blueprints](../blueprints/README.md) are imported from this repository, not from the original's, so
they match this firmware and a change there arrives here only with a merge. One imported from the original before stays as it
is; import it again from here to follow this fork.
