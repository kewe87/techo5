#!/usr/bin/env python3
"""Switch an Echo Show 8 2nd gen (athena) that already runs TECHO5 to this repository's latest signed
release, over the USB cable. Its settings stay, and the release it runs now stays in the other slot.

A unit follows the releases of the repository its daemon was built for, and takes a manifest only with
that repository's signature, so a unit cannot move to another repository by itself. This installs the
first release from here by hand; from then on the unit takes its updates from here.

    python3 tools/switch-athena.py
    python3 tools/switch-athena.py --dry-run
    python3 tools/switch-athena.py --release v1.2.3
    python3 tools/switch-athena.py --from-pc
    python3 tools/switch-athena.py --back

The unit runs TECHO5 as usual (no TWRP, no adb) with its USB cable in this computer. Each step is
checked before the next, and nothing is written before the one question:

  1. checks    the unit on the USB serial console is an athena with TECHO5's two slots; the slot it runs
               is good (without that there is no way back) and no restart is waiting; userdata has room
  2. release   the signed manifest; the release is not already on the unit. One built on an older TECHO5
               than the unit runs may not understand its settings, and is asked for in so many words
  3. ask       once, naming what the other slot holds now, which is lost
  4. settings  a copy of state.json into backups/<serial>/ on this computer
  5. download  the unit fetches the root filesystem itself (it needs its Wi-Fi), in the background. Its
               wget does not check certificates, so only the sha256 from the signed manifest counts: the
               unit's own sha256 of what arrived has to be that one before anything is installed.
               --from-pc hands it over from this computer instead, for a unit that cannot reach the
               release address
  6. install   the unit's own `slotctl install`, into the slot it does not run, on trial for three boots
  7. restart   waits for the new release to run, then for its slot to be good (five minutes of the
               daemon running; --no-watch leaves that out), and removes the download

--back goes back: the other slot, if it is good, is booted next and the unit restarts.

The way back holds until the unit installs its next update, which goes into the slot that holds it.
This script has not been run on a real unit yet, and going back to the release before with slotctl has
not been tried on one.

Windows, Linux and macOS alike; needs Python 3 only.
"""
import argparse
import base64
import contextlib
import hashlib
import http.server
import importlib.util
import os
import re
import shlex
import shutil
import sys
import tempfile
import threading
import time

HERE = os.path.dirname(os.path.abspath(__file__))
sys.path.insert(0, HERE)
from techo5lib import (CONSOLE_TECHO5, Console, Fail, Release, confirm, console_exchange, default_dir,  # noqa: E402
                       fail, interactive, list_consoles, note, release_numbers, run_main,
                       serial_access_problems, step, wait_for, write_private)


def _installer():
    """install-athena.py, for what the two share: the repository and how to reach the unit's address."""
    spec = importlib.util.spec_from_file_location('install_athena_shared', os.path.join(HERE, 'install-athena.py'))
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


athena = _installer()
REPO = athena.REPO

# The key of athena's root filesystem in a release's signed manifest.
ROOTFS_KEY = 'arm-athena'

# On the unit: the download's own folder on userdata, and the jobs' files in RAM, so a restart forgets
# them.
FOLDER = '/data/techo5-linux/switch'
JOBS = '/run/t5-switch'

# Room userdata must have, in KB: the download and some to spare. The size is the manifest's when it
# names one.
SPARE_KB = 100 * 1024
ROOTFS_GUESS_KB = 100 * 1024

# Seconds. How long each wait may take, how often the unit is asked, and how long it may give no answer.
POLL = 5
DOWNLOAD_WAIT = 45 * 60
INSTALL_WAIT = 20 * 60
BOOT_WAIT = 10 * 60
GOOD_WAIT = 20 * 60
LOST_WAIT = 3 * 60
STALL_WAIT = 5 * 60

# Every command is typed into the unit's shell, whose line editor cuts a long line: keep them short.
# The last line of an answer says it is whole, and from the unit asked (Console runs nothing elsewhere).
OK = 'T5-OK'

WHO = ("echo unit=$(grep -o 'androidboot.serialno=[^ ]*' /proc/cmdline | cut -d= -f2) "
       "board=$(sed -n 's/^T5_BOARD=//p' /etc/techo5/device.conf 2>/dev/null)")

PROBE = ("echo board=$(sed -n 's/^T5_BOARD=//p' /etc/techo5/device.conf 2>/dev/null); "
         "echo release=$(cat /etc/techo5-release 2>/dev/null); "
         "echo boot=$(cat /proc/sys/kernel/random/boot_id 2>/dev/null); "
         "echo daemon=$(pidof techo5); "
         "echo free=$(df -Pk /data 2>/dev/null | awk 'END{print $4}'); "
         "echo own=$(du -sk %s 2>/dev/null | cut -f1); "
         # An empty pid is asked about first: busybox's kill -0 with no pid succeeds.
         "for j in download install; do p=$(cat %s/$j.pid 2>/dev/null); [ -n \"$p\" ] && [ ! -f %s/$j.rc ] && "
         "kill -0 $p 2>/dev/null && echo busy=$j; done; slotctl status" % (FOLDER, JOBS, JOBS))

NOT_TRIED = ('this script has not been run on a real unit yet, and going back to the release before with '
             'slotctl has not been tried on one')


class State:
    """What the unit said about itself (PROBE)."""

    def __init__(self, text):
        self.values, self.busy, self.slots = {}, [], {}
        self.active = self.booted = ''
        for line in text.split('\n'):
            m = re.match(r'^(board|release|boot|daemon|free|own)=(.*)$', line)
            if m:
                self.values[m.group(1)] = m.group(2).strip()
            elif line.startswith('busy='):
                self.busy.append(line[len('busy='):].strip())
            m = re.match(r'^(active|booted): *([ab]?) *$', line)
            if m:
                setattr(self, m.group(1), m.group(2))
            m = re.match(r'^slot ([ab]): (empty|good|bad|none|trial \d+)(.*)$', line)
            if m:
                self.slots[m.group(1)] = (m.group(2), version_in(m.group(3)))

    board = property(lambda s: s.values.get('board', ''))
    boot = property(lambda s: s.values.get('boot', ''))
    daemon = property(lambda s: s.values.get('daemon', ''))
    version = property(lambda s: version_in(s.values.get('release', '')))

    def number(self, key):
        v = self.values.get(key, '')
        return int(v) if v.isdigit() else 0

    def holds(self, slot):
        """A slot in words: its release and state."""
        state, version = self.slots.get(slot, ('empty', ''))
        return 'nothing' if state == 'empty' else '%s (%s)' % (version or 'an unknown release', state)


def version_in(release_line):
    m = re.search(r'techo5 rootfs (\S+)', release_line)
    return m.group(1).rstrip(',') if m else ''


def other(slot):
    return 'b' if slot == 'a' else 'a'


# ------------------------------------------------------------------------------------------ talking to the unit

def say(console, command, wait=20):
    """One command's output, or None when the unit gave no whole answer."""
    out = console.run('%s; echo %s' % (command, OK), wait)
    if out is None:
        return None
    lines = out.split('\n')
    if lines[-1] != OK:
        return None
    return '\n'.join(lines[:-1])


def ask_unit(console, command, wait=20, tries=3):
    for attempt in range(tries):
        out = say(console, command, wait)
        if out is not None:
            return out
        if attempt + 1 < tries:
            time.sleep(POLL)
    fail('%s does not answer on its USB console%s. %s' % (console.serial, ' (%s)' % console.gone if console.gone else '',
                                                          console.waiting_hint()))


def look(console):
    return State(ask_unit(console, PROBE))


def find_units():
    """The units with a TECHO5 console on USB, as (serial, board), and the ports that could not be
    opened."""
    answers, blocked = [], []
    if os.environ.get('TECHO5_CONSOLE_SIM'):
        answers.append(Console('', CONSOLE_TECHO5).run(WHO, 10))
    else:
        for port, _ in list_consoles(CONSOLE_TECHO5):
            try:
                answers.append(console_exchange(port, WHO, 4))
            except OSError as e:
                blocked.append('%s: %s' % (port, e.strerror or e))
    units = []
    for text in answers:
        for m in re.finditer(r'^unit=([0-9A-Za-z]+) board=(\S*)$', text or '', re.M):
            if m.groups() not in units:
                units.append(m.groups())
    return units, blocked


def pick_console(given):
    """The console of the unit to switch: the one given; the only athena connected; or, with several,
    the one a person picks."""
    if given:
        if not re.match(r'^[0-9A-Za-z]+$', given):
            fail('--serial is letters and digits, as the unit reports it')
        return Console(given, CONSOLE_TECHO5)
    units, blocked = find_units()
    ready = [serial for serial, board in units if board == 'athena']
    if len(ready) == 1:
        note('using the only athena connected: %s' % ready[0])
        return Console(ready[0], CONSOLE_TECHO5)
    if not ready:
        if units:
            fail('no athena is on USB: %s. This is for the Echo Show 8 2nd gen only.'
                 % ', '.join('%s says it is %s' % (s, b or 'of no board') for s, b in units))
        why = ['%s could not be opened' % b for b in blocked] + serial_access_problems()
        fail('no TECHO5 console is on USB. Plug the running unit into this computer with a data cable.'
             + ''.join('\n   ' + w for w in why))
    if not interactive():
        fail('several units are connected; pass --serial with one of: %s' % ', '.join(ready))
    print('   Several units are connected:')
    for i, serial in enumerate(ready, 1):
        print('     %d. %s' % (i, serial))
    while True:
        choice = input('   Which one? [1-%d]: ' % len(ready)).strip()
        if choice.isdigit() and 1 <= int(choice) <= len(ready):
            return Console(ready[int(choice) - 1], CONSOLE_TECHO5)


def check_unit(console):
    """What every run needs before it may change anything."""
    u = look(console)
    if u.board != 'athena':
        fail('%s says its board is %s: this is for the Echo Show 8 2nd gen (athena) only'
             % (console.serial, u.board or 'none'))
    if u.booted not in ('a', 'b') or u.active not in ('a', 'b') or u.booted not in u.slots:
        fail("%s does not show TECHO5's two slots (slotctl status)" % console.serial)
    if u.busy:
        fail('an earlier run is still at work on the unit (%s). Leave it powered and try again in a few minutes.'
             % ', '.join(u.busy))
    note('%s: an athena running %s from slot %s' % (console.serial, u.version or 'an unknown release', u.booted))
    return u


# ------------------------------------------------------------------------------------------ jobs on the unit

def start_job(console, name, command):
    """Starts command on the unit, detached from the console; its exit status lands in JOBS/name.rc."""
    inner = 'trap "" HUP; %s >%s/%s.log 2>&1; echo $? >%s/%s.rc' % (command, JOBS, name, JOBS, name)
    line = ('mkdir -p %s %s && rm -f %s/%s.rc && { sh -c %s </dev/null >/dev/null 2>&1 & echo $! >%s/%s.pid; }'
            % (FOLDER, JOBS, JOBS, name, shlex.quote(inner), JOBS, name))
    if say(console, line) is None:
        fail('the unit did not answer when asked to start the %s. Leave it powered for a few minutes, then run '
             'this again: it says what the unit holds.' % name)


def wait_job(console, name, what, seconds, lost, size_of=None, total=0):
    """Waits for a job, asking how it is doing: its exit status. lost says what to tell somebody when the
    console stays away. size_of is a file whose growth is the progress; one that stops growing fails."""
    # alive is asked before the status: a job writes its status before it ends.
    cmd = ('p=$(cat %s/%s.pid 2>/dev/null); a=$([ -n "$p" ] && kill -0 $p 2>/dev/null && echo 1); '
           'echo rc=$(cat %s/%s.rc 2>/dev/null); echo alive=$a' % (JOBS, name, JOBS, name))
    if size_of:
        cmd += '; echo size=$(wc -c 2>/dev/null < %s)' % size_of
    seen = {'answer': time.time(), 'size': -1, 'grown': time.time(), 'told': time.time(), 'dead': 0}
    result = []

    def done():
        out = say(console, cmd, 15)
        now = time.time()
        if out is None:
            if now - seen['answer'] > LOST_WAIT:
                fail(lost)
            return False
        seen['answer'] = now
        v = dict(line.split('=', 1) for line in out.split('\n') if '=' in line)
        if v.get('rc', '').strip().isdigit():
            result.append(int(v['rc']))
            return True
        if v.get('alive', '').strip() != '1':
            seen['dead'] += 1
            if seen['dead'] > 2:
                fail('%s stopped on the unit without saying why (did it restart?). Run this again.' % what)
            return False
        seen['dead'] = 0
        if size_of:
            size = int(v.get('size', '').strip() or 0)
            if size > seen['size']:
                seen['size'], seen['grown'] = size, now
            elif now - seen['grown'] > STALL_WAIT:
                fail('%s has not moved for %d minutes. Check the Wi-Fi, or use --from-pc.' % (what, STALL_WAIT // 60))
            if now - seen['told'] >= 15:
                seen['told'] = now
                note('%d MB%s' % (size >> 20, ' of %d' % (total >> 20) if total else ' so far'))
        return False

    wait_for(what, seconds, done, POLL, console.waiting_hint)
    return result[0]


def job_log(console, name):
    return say(console, 'tail -5 %s/%s.log 2>/dev/null' % (JOBS, name)) or ''


def cleanup(console):
    """Removes what this run put on the unit."""
    if say(console, 'rm -f %s/* %s/*; rmdir %s %s 2>/dev/null' % (FOLDER, JOBS, FOLDER, JOBS)) is None:
        note('the download could not be removed; it is in %s on the unit' % FOLDER)


def sha256_on_unit(console, path):
    out = ask_unit(console, "sha256sum %s 2>/dev/null | cut -d' ' -f1" % path, 180)
    return out.strip()


# ------------------------------------------------------------------------------------------ this computer's part

def save_settings(console, folder):
    """A copy of the unit's state.json in folder, checked against the unit's own sha256."""
    cmd = 'cd /data/misc/techo5 2>/dev/null && [ -f state.json ] && { sha256sum state.json; base64 state.json; }'
    for _ in range(2):
        lines = ask_unit(console, cmd, 60).split('\n')
        if lines == ['']:
            note('the unit has no state.json yet: it runs with the defaults')
            return None
        try:
            data = base64.b64decode(''.join(lines[1:]), validate=True)
        except ValueError:
            continue
        if hashlib.sha256(data).hexdigest() == lines[0].split()[0]:
            break
    else:
        fail('state.json did not come across the console whole; nothing was changed on the unit')
    os.makedirs(folder, exist_ok=True)
    out = os.path.join(folder, 'state-before-switch-%s.json' % time.strftime('%Y%m%d-%H%M%S'))
    write_private(out, data)
    note('settings copied to %s (keep it private; the unit keeps its own)' % out)
    return out


@contextlib.contextmanager
def serve_one(path, host):
    """A web server on host that hands out this one file under a random path, for as long as the block
    runs. Gives its address."""
    name = os.path.basename(path)
    where = '/%s/%s' % (os.urandom(16).hex(), name)

    class Handler(http.server.BaseHTTPRequestHandler):
        timeout = 60

        def log_message(self, fmt, *args):
            return

        def do_GET(self):
            if self.path != where:
                self.send_error(404)
                return
            self.send_response(200)
            self.send_header('Content-Type', 'application/octet-stream')
            self.send_header('Content-Length', str(os.path.getsize(path)))
            self.end_headers()
            with open(path, 'rb') as f:
                shutil.copyfileobj(f, self.wfile, 1 << 16)

    server = http.server.ThreadingHTTPServer((host, 0), Handler)
    server.daemon_threads = True
    thread = threading.Thread(target=server.serve_forever, daemon=True)
    thread.start()
    try:
        yield 'http://%s:%d%s' % (host, server.server_address[1], where)
    finally:
        server.shutdown()
        server.server_close()
        thread.join(10)


def fetch_to_unit(console, url, target, sha, total):
    """The unit downloads url into target, and only a file with the signed sha256 gets that name."""
    part = FOLDER + '/rootfs.part'
    start_job(console, 'download', 'wget -q -T 60 -O %s %s' % (part, shlex.quote(url)))
    rc = wait_job(console, 'download', 'the download', DOWNLOAD_WAIT,
                  'the console has been gone for %d minutes while the unit was downloading. Nothing was installed. '
                  'Once the unit is back, run this again.' % (LOST_WAIT // 60), part, total)
    if rc != 0:
        said = job_log(console, 'download')
        cleanup(console)
        fail('the unit could not download the root filesystem (wget said: %s). Nothing was installed. Check its '
             'Wi-Fi, or use --from-pc.' % (said.strip() or 'nothing'))
    got = sha256_on_unit(console, part)
    if got != sha:
        cleanup(console)
        fail('what the unit downloaded does not match the signed manifest (sha256 %s, wanted %s). Nothing was '
             'installed.' % (got or 'unreadable', sha))
    ask_unit(console, 'mv -f %s %s' % (part, target))


def download(console, a, release, entry, target, size_kb):
    step('download')
    sha = entry['sha256']
    if sha256_on_unit(console, target) == sha:
        note('the unit already has it from an earlier run, and it matches the signed manifest')
        return
    ask_unit(console, 'mkdir -p %s && rm -f %s/*' % (FOLDER, FOLDER))
    if not a.from_pc:
        note('the unit downloads it itself')
        fetch_to_unit(console, entry['url'], target, sha, size_kb * 1024)
    else:
        local = release.rootfs(ROOTFS_KEY)
        address = athena.unit_lan_ip(console, 30)
        if not address:
            fail('the unit has no network address: --from-pc needs it on the same network as this computer')
        host = athena.lan_ip_for(address)
        note('handing it to the unit from %s (a firewall on this computer has to let Python be reached)' % host)
        with serve_one(local, host) as url:
            fetch_to_unit(console, url, target, sha, os.path.getsize(local))
    note('downloaded, and it matches the signed manifest')


def install(console, before, target, version):
    step('install')
    new = other(before.booted)
    now = look(console)
    if now.booted != before.booted or now.active != before.booted or now.slots != before.slots:
        fail('the slots changed while this ran (an update from the unit itself?). Nothing was installed. Run '
             'this again.')
    start_job(console, 'install', 'slotctl install %s' % target)
    rc = wait_job(console, 'install', 'slotctl to unpack it into slot %s' % new, INSTALL_WAIT,
                  'the console has been gone for %d minutes while slotctl was installing. Slot %s, which runs, is '
                  'untouched. Leave the unit powered for a few minutes, then run this again: it says what the '
                  'unit holds.' % (LOST_WAIT // 60, before.booted))
    said = job_log(console, 'install')
    for line in said.split('\n'):
        if line.strip():
            note(line.strip())
    after = look(console)
    if rc != 0 or after.active != new or after.slots.get(new) != ('trial 3', version):
        cleanup(console)
        fail('slotctl did not install it (exit %d). Slot %s, which runs, is untouched; slot %s now holds %s.'
             % (rc, before.booted, new, after.holds(new)))


# ------------------------------------------------------------------------------------------ restarting

def restart(console):
    say(console, 'sync; { (trap "" HUP; sleep 2; reboot) </dev/null >/dev/null 2>&1 & }')


def wait_boot(console, before, wanted, what):
    """Waits for the unit to have restarted and to run the daemon from slot wanted: what it said then, or
    what it said when it came up from the other slot instead."""
    got = []

    def up():
        out = say(console, PROBE, 10)
        if out is None:
            return False
        u = State(out)
        if not u.boot or u.boot == before.boot or u.booted not in ('a', 'b'):
            return False
        if u.booted != wanted or u.daemon:
            got.append(u)
            return True
        return False

    try:
        wait_for(what, BOOT_WAIT, up, POLL, console.waiting_hint)
    except Fail as e:
        fail('%s\n   Slot %s is next. A slot on trial that cannot start gets three boots, then the unit goes back to '
             'the other one by\n   itself. Run this with --dry-run later to see what it runs.' % (e, wanted))
    return got[0]


def fell_back(console, u, new, version, saved):
    cleanup(console)
    fail('%s did not start: the unit fell back and runs %s from slot %s again. Slot %s is %s.%s'
         % (version, u.version or 'its earlier release', u.booted, new, u.slots.get(new, ('empty', ''))[0],
            '\n   The settings from before are in %s' % saved if saved else ''))


def wait_good(console, new, version, saved):
    def good():
        out = say(console, PROBE, 10)
        if out is None:
            return False
        u = State(out)
        if u.booted in ('a', 'b') and u.booted != new:
            fell_back(console, u, new, version, saved)
        return u.slots.get(new, ('', ''))[0] == 'good'

    wait_for('slot %s to be good (five minutes of the daemon running)' % new, GOOD_WAIT, good, POLL,
             lambda: 'if this runs out of time, slot %s is still on trial: run with --dry-run later to see it' % new)


# ------------------------------------------------------------------------------------------ the two ways

def go_back(console, a):
    step('checks')
    u = check_unit(console)
    old = other(u.booted)
    state, version = u.slots.get(old, ('empty', ''))
    if state != 'good':
        fail('slot %s holds %s: there is nothing good to go back to, and nothing was changed' % (old, u.holds(old)))
    lines = ['About to take %s (%s) back:' % (console.serial, athena.BOARD_NAME),
             '  runs now:  %s in slot %s; it stays there' % (u.version or 'an unknown release', u.booted),
             '  boots:     %s in slot %s, after a restart' % (version or 'an unknown release', old),
             'Settings saved by a newer release may not all be understood by an older one.',
             'Note: %s.' % NOT_TRIED]
    for line in lines:
        note(line)
    if a.dry_run:
        note('dry run: nothing was written to the unit')
        return
    confirm(a.force, [], 'BACK')
    step('switch')
    ask_unit(console, 'slotctl switch %s' % old, 60, tries=1)
    if look(console).active != old:
        fail('slotctl did not make slot %s the next one; the unit keeps running slot %s' % (old, u.booted))
    step('restart')
    restart(console)
    now = wait_boot(console, u, old, 'the unit to run slot %s' % old)
    if now.booted != old:
        fail('the unit came up from slot %s, not slot %s' % (now.booted, old))
    print('\nDone. The unit runs %s from slot %s. It may restart once more to write that release\'s kernel.\n'
          'It now follows the updates of that release\'s repository; the next one goes into slot %s.'
          % (now.version or 'the release before', old, u.booted))


def switch(console, a, work):
    step('checks')
    u = check_unit(console)
    state = u.slots[u.booted][0]
    if u.active != u.booted:
        fail('a restart is waiting: slot %s boots next (%s). Restart the unit, then run this again.'
             % (u.active, u.holds(u.active)))
    if state != 'good':
        fail('the running slot %s is %s, not good, so there would be no way back. A new slot is good after five '
             'minutes of running; try again then. Nothing was changed.' % (u.booted, state))

    step('release')
    release = Release(REPO, a.release, work)
    entry = (release.manifest.get('rootfs') or {}).get(ROOTFS_KEY)
    version = release.version
    if not entry:
        fail('release %s has no root filesystem for athena' % version)
    if not (re.match(r'^[0-9A-Za-z._-]+$', version) and re.match(r'^[0-9a-f]{64}$', entry.get('sha256', ''))
            and entry.get('url', '').startswith('https://')):
        fail('the release manifest names athena\'s root filesystem in a way this does not understand')
    name = entry['url'].rsplit('/', 1)[-1]
    if not re.match(r'^[0-9A-Za-z._-]+$', name):
        fail('the release manifest names a file this does not understand: %s' % name)
    new = other(u.booted)
    if u.version == version:
        fail('the unit already runs %s (slot %s, %s); nothing to do' % (version, u.booted, state))
    if u.slots.get(new) == ('good', version) and not a.force:
        fail('slot %s already holds %s, and it is good: `python3 tools/switch-athena.py --back` switches to it. '
             '--force installs it again.' % (new, version))
    size = entry.get('size')
    size_kb = size // 1024 if isinstance(size, int) and size > 0 else 0
    need_kb = (size_kb or ROOTFS_GUESS_KB) + SPARE_KB
    free_kb = u.number('free') + u.number('own')
    if free_kb < need_kb:
        fail('userdata on the unit has %d MB free, and this needs %d MB. Nothing was changed; old downloads in '
             '/data/techo5-linux/ on the unit are a likely place to make room.' % (free_kb >> 10, need_kb >> 10))
    have, want = release_numbers(u.version), release_numbers(version)
    older = not have or not want or want[:3] < have[:3]

    folder = os.path.join(default_dir('TECHO5_BACKUPS', 'backups'), console.serial)
    lines = ['About to switch %s (%s) to %s:' % (console.serial, athena.BOARD_NAME, release.name()),
             '  runs now:  %s in slot %s; it stays there as the way back' % (u.version or 'an unknown release',
                                                                           u.booted),
             '  new:       %s into slot %s, then a restart' % (version, new),
             '  lost:      what slot %s holds now: %s' % (new, u.holds(new)),
             '  settings:  stay; a copy of state.json goes to %s' % folder,
             'From then on the unit takes its updates from %s.' % REPO,
             'The way back (--back) holds until the next update, which goes into slot %s.' % u.booted,
             'Note: %s.' % NOT_TRIED]
    if older:
        lines.append('WARNING: %s' % (
            '%s is built on an older TECHO5 than the %s the unit runs: its settings may not fit.'
            % (version, u.version) if have and want else
            'whether %s is older than what the unit runs cannot be told from the version names.' % version))
    for line in lines:
        note(line)
    if a.dry_run:
        note('dry run: nothing was written to the unit')
        return
    confirm(a.force, [], 'OLDER' if older else 'SWITCH')

    step('settings')
    saved = save_settings(console, folder)
    target = '%s/%s' % (FOLDER, name)
    download(console, a, release, entry, target, size_kb)
    install(console, u, target, version)

    step('restart')
    before = look(console)
    restart(console)
    now = wait_boot(console, before, new, 'the unit to run %s from slot %s' % (version, new))
    if now.booted != new:
        fell_back(console, now, new, version, saved)
    if now.version != version:
        fail('slot %s runs %s, not %s' % (new, now.version or 'an unknown release', version))
    note('%s runs from slot %s' % (version, new))
    if not a.no_watch:
        wait_good(console, new, version, saved)
    cleanup(console)
    print('\nDone. The unit runs %s from slot %s%s.' % (
        version, new, ', on trial until the daemon has run five minutes' if a.no_watch else ', and the slot is good'))
    print('%s stays in slot %s until the next update. To go back:\n\n    python3 tools/switch-athena.py --back\n'
          % (u.version or 'The release before', u.booted))
    print('If this release carries another kernel than the unit ran, the unit writes it and restarts once more.\n'
          'Note: %s.' % NOT_TRIED)


def main(argv=None):
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument('--serial', help="the unit's serial number; found, or asked for, when missing")
    ap.add_argument('--release', default='latest', help='a release tag, or latest')
    ap.add_argument('--dry-run', action='store_true', help='check the unit and the release; write nothing to the unit')
    ap.add_argument('--force', action='store_true', help='do not ask before writing, an older release included')
    ap.add_argument('--from-pc', action='store_true', help='hand the root filesystem to the unit from this computer')
    ap.add_argument('--no-watch', action='store_true', help='do not wait for the new slot to be good')
    ap.add_argument('--back', action='store_true', help='boot the other slot again, if it is good')
    a = ap.parse_args(argv)
    if a.back and (a.release != 'latest' or a.from_pc):
        fail('--back installs nothing: not with --release or --from-pc')
    console = pick_console(a.serial)
    if a.back:
        go_back(console, a)
        return
    if a.dry_run:
        with tempfile.TemporaryDirectory(prefix='t5-switch-') as work:
            switch(console, a, work)
    else:
        switch(console, a, default_dir('TECHO5_WORK', 'build'))


if __name__ == '__main__':
    run_main(main)
