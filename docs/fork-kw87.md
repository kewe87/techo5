# This fork

This repository is a fork of [HuskerMinion/techo5](https://github.com/HuskerMinion/techo5), kept by
[kewe87](https://github.com/kewe87). It is TECHO5 with a few additions, made for one device and tried on it: an
**Echo Show 8 2nd gen**. Everything else is TECHO5 as it is upstream, under the same MIT license, and the credit
for it is the original authors'.

It is not the project and does not speak for it. A problem with TECHO5 itself belongs in
[its issues](https://github.com/HuskerMinion/techo5/issues); one that only this fork has belongs in this
repository's.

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
  as the other turn screens'; on a light skin it is dark lines with no glow.
- **The skin "Jarvis"** (Settings, Screen skin). A near-black ground with cyan and amber, the Saira font, glowing
  cards, and behind the home clock a faint grid, brackets in the corners and the ring at rest.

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

### Add-on turn looks

- **A pack is drawn at the pace it asks for**, up to 30 frames a second (it was at most about 15), counted from the
  start of one frame to the next. Measured on the Show 8 2nd gen with one add-on's look: 6.4 frames a second
  before, 13.7 after.
- **A level between two loud steps draws both**, so a swell passes from one step to the next.

### Updates and versions

A device on this firmware follows this fork's releases, not upstream's, and takes a manifest only with this fork's
signature (`echod/internal/update/trust.go`, `tools/techo5lib.py`; the public key is
`O+W5g4l/IhZ5hn9h2ayOLbXMpSfXsNK3YzT+MhoAVDM=`). A device that takes an update from here runs what this fork
published, as root, so trust it as you would the original's maintainer.

Releases are named `vX.Y.Z_kw87`: the numbers are the TECHO5 release they are built on, and the part after the
underscore marks the fork. Home Assistant and the device leave that part out when they compare versions, so
`v1.6.75_kw87` ranks as `v1.6.75`.

**The add-on catalog does not load on this firmware.** TECHO5 signs the catalog with the same key as its releases, and this firmware trusts this fork's key only, so the Add-ons card reports that the catalog is not signed by the release key. Add-ons already installed keep running; new ones are put in /data/techo5-addons/<id>/ by hand, as the 	echo5-jarvis add-on was tried.

### What a release holds

The root filesystem and the kernel are upstream's of the release it is built on, byte for byte, with two
exceptions: **Tailscale and Spotify Connect are left out** (their features report that they are not available,
the code is unchanged). The daemon is this fork's. Releases are built on the maintainer's computer and signed
there; unlike upstream's, they carry no build provenance for the kernel and the root filesystem, which are
upstream's files.

## What has been tried

Only the **Echo Show 8 2nd gen**, on its Mali-G72. The Spot, the Dots, the Panel and the other Shows build and pass
their tests here (every device's build tags), and have not run on a device. The GPU effects have run on one GPU.

## As an add-on

The Jarvis skin and turn screen are also an add-on for any TECHO5 with add-on skins, with frames made from the
same drawing code:
[kewe87/techo5-jarvis](https://github.com/kewe87/techo5-jarvis). Its ring turns at the pace the add-on pack
format allows and has no GPU shader, which a pack cannot carry.

## Where it is going

Not done yet: the ring behind the home clock turning slowly on the GPU between the minute's frames; the two
changes to add-on turn looks above offered to upstream, with their numbers.

## Keeping up with upstream

Upstream's `main` is merged in; the translation table in `docs/translating.md` is made again from the catalogs
(`python3 tools/locale/status.py`) after each merge, as upstream's CI checks it.

### Staying close to upstream

A new upstream release is tried against this fork before anyone merges it. The workflow
`.github/workflows/upstream-watch.yml` (script: `tools/ci/upstream_watch.py`) looks once a day, at 05:17 UTC, for a
new `vX.Y.Z` tag of the original. When there is one it merges the tag into a scratch copy of the base branch
(`fork-fw`), then the feature branches in the order listed at the top of the workflow, and runs `go vet`, the ARM
build and `go test` for every device's build tags (one job each, in parallel), `gofmt -l`,
`tools/locale/status.py --check` and the two installer tests that need no Docker. The same checks run on the
upstream tag alone, and **only a failure the tag does not have counts**: what upstream has broken itself is
listed as known and does not fail the run. A test that fails and then passes on a second run is listed as
flaky and does not count either.

The result is the run's summary: a table of the merge (per branch: merged, conflict with the files, or not on
`origin`) and one of the checks per build tags. A conflict in `docs/translating.md` alone is not one, the file is
made again as above. The run fails on a conflict or a new failure, and GitHub mails the failed scheduled run. A
tag is tried once for the same state of the branches (a finished run leaves an artifact, `upstream-watch-<tag>-<state>`,
which the next days' runs find), so a red run mails once, not daily. The failures that are the fork's own
(a branch that fails gofmt, say) fail the same way in every run, since they are compared with the tag alone and
not with the fork before the merge.

It reads this repository and the original's tags and nothing else: no secrets, no push, no release, no
signature, and nothing opened, commented or posted at the original. The merges are never published.

**When a run is red.** Open the run's summary and read the merge table first. For a conflict, merge the tag
into the release branch by hand (`git fetch upstream --tags`, `git merge vX.Y.Z`), resolve it, and run the same
checks locally (CONTRIBUTING.md lists them); the logs of each job are in the run's `result-*` artifacts.

**Starting it by hand.** Actions, "upstream watch", Run workflow, with the tag to try (empty for the newest
release); or `gh workflow run upstream-watch.yml -R kewe87/techo5 -f tag=v1.6.74`. A run started by hand always runs,
also for a tag already tried. Scheduled workflows and the Run workflow button use the file on the repository's
default branch, so the workflow has to be there (see the settings of the fork); the base and feature branches are
read from `origin` whichever branch that is. To follow another release line, change `BASE_BRANCH` and
`FEATURE_BRANCHES` at the top of the workflow.