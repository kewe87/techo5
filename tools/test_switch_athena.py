#!/usr/bin/env python3
"""Offline tests for switch-athena.py: no unit, no network.

    python3 tools/test_switch_athena.py

The tool runs against a simulated athena: what it types on the USB console runs in a real POSIX shell
(Git Bash on Windows) with /data, /etc, /proc and /run moved into a scratch folder, the unit's own
slotctl (tools/linux/slotctl) on a slot store there, and stand-ins for wget, reboot, df, ip and pidof.
This file is also that console (TECHO5_CONSOLE_SIM).
"""
import contextlib
import hashlib
import importlib.util
import io
import json
import os
import re
import shutil
import subprocess
import sys
import tarfile
import tempfile
import unittest
import urllib.error
import urllib.request

HERE = os.path.dirname(os.path.abspath(__file__))
SIM = 'T5_SWITCH_SIM'
SERIAL = 'G000SIMULATED1'


def find_shell():
    if os.name != 'nt':
        return shutil.which('sh')
    git = shutil.which('git')
    if git:
        base = os.path.dirname(os.path.dirname(os.path.realpath(git)))
        for rel in ('usr/bin/bash.exe', '../usr/bin/bash.exe', 'bin/bash.exe'):
            p = os.path.normpath(os.path.join(base, rel))
            if os.path.exists(p):
                return p
    return None


SHELL = find_shell()


def read(path, default=''):
    try:
        with open(path, encoding='utf-8') as f:
            return f.read()
    except OSError:
        return default


def write(path, text):
    os.makedirs(os.path.dirname(path), exist_ok=True)
    with open(path, 'w', encoding='utf-8', newline='\n') as f:
        f.write(text)


# ------------------------------------------------------------------------------------------ the simulated unit

class Unit:
    """The scratch folder that is the unit: fs/ is its filesystem, ctl/ what the simulation keeps to
    itself (faults, the command log), net/ what its wget finds at a release address."""

    def __init__(self, root):
        self.root = root
        self.fs, self.ctl, self.net, self.bin = (os.path.join(root, d) for d in ('fs', 'ctl', 'net', 'bin'))

    def path(self, *parts):
        return os.path.join(self.fs, *parts)

    def faults(self):
        return json.loads(read(os.path.join(self.ctl, 'faults'), '{}'))

    def set_faults(self, **f):
        have = self.faults()
        have.update(f)
        write(os.path.join(self.ctl, 'faults'), json.dumps(have))

    def shell(self, command):
        env = dict(os.environ, T5SH=read(os.path.join(self.ctl, 'paths')))
        return subprocess.run([SHELL, '-c', 'eval "$T5SH"; ' + command], env=env, stdout=subprocess.PIPE)

    def state(self, slot):
        return read(self.path('store', 'slots', slot + '.state')).strip()

    def release(self, slot):
        return read(self.path('store', 'slots', slot, 'etc', 'techo5-release'))

    def commands(self):
        return read(os.path.join(self.ctl, 'commands')).splitlines()

    def boot(self):
        """A restart: the initramfs picks a slot with slotctl next, and RAM is empty again."""
        shutil.rmtree(self.path('run'), ignore_errors=True)
        os.makedirs(self.path('run', 'techo5'))
        fail_boot = self.faults().get('fail_boot')
        while True:
            slot = self.shell('slotctl next 2>/dev/null').stdout.decode().strip()
            if slot != fail_boot:  # a slot that cannot start uses a try at every restart
                break
        self.booted(slot)

    def booted(self, slot):
        write(self.path('run', 'techo5', 'slot'), slot + '\n')
        write(self.path('run', 'daemon.pid'), '421\n')
        write(self.path('etc', 'techo5-release'), self.release(slot))
        n = int(read(os.path.join(self.ctl, 'boots'), '0')) + 1
        write(os.path.join(self.ctl, 'boots'), str(n))
        write(self.path('proc', 'sys', 'kernel', 'random', 'boot_id'), 'boot-%d\n' % n)
        write(os.path.join(self.ctl, 'probes'), '0')

    def console(self, serial, command):
        """One command typed on the console: the exit status, having printed what it said."""
        with open(os.path.join(self.ctl, 'commands'), 'a', encoding='utf-8') as f:
            f.write(command.replace('\n', ' ') + '\n')
        marker = os.path.join(self.ctl, 'reboot')
        if os.path.exists(marker):
            os.remove(marker)
            self.boot()
        faults = self.faults()
        lost = faults.get('lost', 0)
        if lost:
            self.set_faults(lost=lost - 1)
            return 1
        if serial not in (SERIAL, ''):
            return 1
        if serial == '' and faults.get('two_units'):
            print('unit=%s board=athena\nunit=G000SIMULATED2 board=athena' % SERIAL)
            return 0
        unit_sh = dict(line.split('=', 1) for line in read(os.path.join(self.ctl, 'paths')).splitlines()
                       if '=' in line)['UNIT'].strip('"')
        moved = re.sub(r'(?<![\w.:/-])/(data|etc|proc|run)(?=/|\b)', lambda m: unit_sh + '/' + m.group(1), command)
        if faults.get('busy') and 'slotctl status' in command:
            moved = 'mkdir -p %s/run/t5-switch; echo $$ > %s/run/t5-switch/install.pid; %s' % (unit_sh, unit_sh, moved)
        r = self.shell(moved)
        sys.stdout.buffer.write(r.stdout)
        if 'slotctl status' in command and not faults.get('never_commit'):
            probes = int(read(os.path.join(self.ctl, 'probes'), '0')) + 1
            write(os.path.join(self.ctl, 'probes'), str(probes))
            slot = read(self.path('run', 'techo5', 'slot')).strip()
            if probes >= 3 and self.state(slot).startswith('trial'):
                self.shell('slotctl commit >/dev/null')
        # The console goes away just after the unit started to download.
        if 'wget ' in command and faults.get('lose_at_download'):
            self.set_faults(lost=faults['lose_at_download'], lose_at_download=0)
        return 0


if __name__ == '__main__' and os.environ.get(SIM) and len(sys.argv) == 3:
    sys.exit(Unit(os.environ[SIM]).console(sys.argv[1], sys.argv[2]))


spec = importlib.util.spec_from_file_location('switch_athena', os.path.join(HERE, 'switch-athena.py'))
inst = importlib.util.module_from_spec(spec)
spec.loader.exec_module(inst)
lib = sys.modules['techo5lib']
Fail = lib.Fail


STUBS = {
    'slotctl': '#!/bin/sh\nSTORE="$UNIT/store" exec sh "$BIN/slotctl.real" "$@"\n',
    'pidof': '#!/bin/sh\ncat "$UNIT/run/daemon.pid" 2>/dev/null\n',
    'df': '#!/bin/sh\necho "Filesystem 1024-blocks Used Available Capacity Mounted on"\n'
          'echo "/dev/x 9999999 1 $(cat "$CTL/free") 1% /data"\n',
    'ip': '#!/bin/sh\necho "2: wlan0    inet 10.0.0.2/24 brd 10.0.0.255 scope global wlan0"\n',
    'reboot': '#!/bin/sh\n: > "$CTL/reboot"\n',
    'wget': '#!/bin/sh\nexec "$PY" -B "$BIN/wget.py" "$@"\n',
}

WGET = '''import json, os, shutil, sys, urllib.request
url, out = sys.argv[-1], sys.argv[sys.argv.index('-O') + 1]
root = os.environ['T5_SWITCH_SIM']
try:
    with open(os.path.join(root, 'ctl', 'faults')) as f:
        faults = json.load(f)
except OSError:
    faults = {}
if faults.get('wget_fails'):
    sys.exit('wget: bad address')
if url.startswith('http://'):
    opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))
    with opener.open(url, timeout=30) as r, open(out, 'wb') as f:
        shutil.copyfileobj(r, f)
else:
    shutil.copyfile(os.path.join(root, 'net', url.rsplit('/', 1)[-1]), out)
if faults.get('swapped'):  # something on the way hands over another root filesystem, a whole one
    shutil.copyfile(os.path.join(root, 'net', 'swapped.tar.gz'), out)
'''


def rootfs(path, version, board='athena', boot_sh=True):
    """A made-up athena root filesystem tarball, with what slotctl asks of one."""
    files = {'sbin/init': '#!/bin/sh\n', 'usr/local/bin/techo5': 'daemon\n', 'etc/inittab': '::respawn\n',
             'etc/techo5/device.conf': 'T5_BOARD=%s\n' % board, 'etc/techo5-release': release_line(version)}
    if boot_sh:
        files['etc/techo5/boot.sh'] = '#!/bin/sh\n'
    with tarfile.open(path, 'w:gz') as t:
        d = tarfile.TarInfo('store')
        d.type, d.mode = tarfile.DIRTYPE, 0o755
        t.addfile(d)
        for name, text in files.items():
            info = tarfile.TarInfo(name)
            info.size, info.mode = len(text.encode()), 0o755
            t.addfile(info, io.BytesIO(text.encode()))


def release_line(version):
    return 'techo5 rootfs %s built 2026-01-02T03:04:05Z, from 0123abc, daemon %s\n' % (version, version)


class FakeRelease:
    """A release as techo5lib.Release hands one out, its manifest already checked."""

    def __init__(self, version, tarball, sha=None):
        self.version, self.tarball = version, tarball
        name = 'techo5-rootfs-athena-%s.tar.gz' % version
        self.manifest = {'version': version, 'rootfs': {'arm-athena': {
            'url': 'https://example.invalid/releases/download/%s/%s' % (version, name),
            'sha256': sha or lib.hash_file(tarball)}}}

    def name(self):
        return 'owner/repo latest (%s)' % self.version

    def rootfs(self, arch):
        assert arch == 'arm-athena'
        return self.tarball


@unittest.skipUnless(SHELL, 'needs a POSIX shell (Git Bash on Windows)')
class Switching(unittest.TestCase):
    OLD, NEW, SPARE = 'v1.6.85', 'v1.6.85.1_x', 'v1.6.84'

    def setUp(self):
        tmp = tempfile.TemporaryDirectory(prefix='t5-switch-test-')
        self.addCleanup(tmp.cleanup)
        self.dir = tmp.name
        u = self.unit = Unit(os.path.join(tmp.name, 'unit'))
        for d in (u.fs, u.ctl, u.net, u.bin):
            os.makedirs(d)
        posix = self.posix_path
        write(os.path.join(u.ctl, 'paths'),
              'UNIT="%s"\nBIN="%s"\nCTL="%s"\nPY="%s"\nPATH="$BIN:/usr/bin:/bin:$PATH"\nexport UNIT BIN CTL PY PATH\n'
              % (posix(u.fs), posix(u.bin), posix(u.ctl), posix(sys.executable)))
        for name, text in STUBS.items():
            write(os.path.join(u.bin, name), text)
            os.chmod(os.path.join(u.bin, name), 0o755)
        write(os.path.join(u.bin, 'wget.py'), WGET)
        slotctl = read(os.path.join(HERE, 'linux', 'slotctl'))
        write(os.path.join(u.bin, 'slotctl.real'), slotctl.replace('/run/techo5', '"$UNIT"/run/techo5'))
        write(os.path.join(u.ctl, 'free'), '2000000\n')

        write(u.path('etc', 'techo5', 'device.conf'), 'T5_BOARD=athena\n')
        write(u.path('proc', 'cmdline'), 'console=ttyS0 androidboot.serialno=%s quiet\n' % SERIAL)
        write(u.path('data', 'misc', 'techo5', 'state.json'), '{"display":{"skin":"plain"},"n":"%s"}' % ('x' * 300))
        os.makedirs(u.path('data', 'techo5-linux'))
        write(u.path('store', '.techo5-store'), 'board=athena\n')
        write(u.path('store', 'active'), 'a\n')
        self.slot('a', self.OLD, 'good')
        self.slot('b', self.SPARE, 'good')
        u.booted('a')

        self.tarball = os.path.join(u.net, 'techo5-rootfs-athena-%s.tar.gz' % self.NEW)
        rootfs(self.tarball, self.NEW)
        self.release = FakeRelease(self.NEW, self.tarball)
        self.asked_repo = None
        self.patch(inst, 'Release', self.fake_release)
        for name, value in (('POLL', 0.05), ('LOST_WAIT', 4), ('BOOT_WAIT', 90), ('GOOD_WAIT', 90),
                            ('DOWNLOAD_WAIT', 90), ('INSTALL_WAIT', 90)):
            self.patch(inst, name, value)
        self.patch(inst.athena, 'lan_ip_for', lambda host: '127.0.0.1')
        self.env(TECHO5_CONSOLE_SIM=os.path.abspath(__file__), T5_SWITCH_SIM=u.root, TECHO5_NO_PROMPT='1',
                 TECHO5_BACKUPS=os.path.join(tmp.name, 'backups'), TECHO5_WORK=os.path.join(tmp.name, 'build'))

    def posix_path(self, path):
        if os.name != 'nt':
            return path
        return subprocess.run([SHELL, '-c', '/usr/bin/cygpath -u "$1"', '-', path], stdout=subprocess.PIPE,
                              check=True).stdout.decode('utf-8').strip()

    def patch(self, obj, name, value):
        old = getattr(obj, name)
        setattr(obj, name, value)
        self.addCleanup(setattr, obj, name, old)

    def env(self, **values):
        for k, v in values.items():
            old = os.environ.get(k)
            os.environ[k] = v
            self.addCleanup(lambda k=k, old=old: os.environ.pop(k, None) if old is None
                            else os.environ.__setitem__(k, old))

    def fake_release(self, repo, tag, work):
        self.asked_repo = repo
        return self.release

    def slot(self, name, version, state):
        u = self.unit
        shutil.rmtree(u.path('store', 'slots', name), ignore_errors=True)
        write(u.path('store', 'slots', name, 'etc', 'techo5-release'), release_line(version))
        write(u.path('store', 'slots', name + '.state'), state + '\n')

    def run_tool(self, *args):
        out = io.StringIO()
        with contextlib.redirect_stdout(out):
            try:
                inst.main(list(args))
            finally:
                self.out = out.getvalue()
        return self.out

    def refused(self, *args):
        with self.assertRaises(Fail) as c:
            self.run_tool(*args)
        return str(c.exception)

    def snapshot(self):
        """Everything on the unit, to show that nothing was written."""
        seen = {}
        for folder, dirs, files in os.walk(self.unit.fs):
            for d in dirs:
                seen[os.path.join(folder, d)] = 'dir'
            for name in files:
                seen[os.path.join(folder, name)] = lib.hash_file(os.path.join(folder, name))
        return seen

    def sent(self, what):
        return [c for c in self.unit.commands() if what in c]

    def assert_nothing_installed(self):
        u = self.unit
        self.assertEqual(read(u.path('store', 'active')), 'a\n')
        self.assertEqual(u.release('b'), release_line(self.SPARE))
        self.assertEqual(u.state('b'), 'good')
        self.assertEqual(self.sent('slotctl install'), [])
        self.assertEqual(self.sent('reboot'), [])

    # -------------------------------------------------------------------------------------- switching

    def test_switches_and_keeps_the_settings_and_the_old_release(self):
        u = self.unit
        settings = read(u.path('data', 'misc', 'techo5', 'state.json'))
        out = self.run_tool('--force')
        self.assertEqual(self.asked_repo, inst.REPO)
        self.assertEqual(read(u.path('run', 'techo5', 'slot')), 'b\n')
        self.assertEqual((u.state('a'), u.state('b')), ('good', 'good'))
        self.assertEqual(u.release('b'), release_line(self.NEW))
        self.assertEqual(u.release('a'), release_line(self.OLD))
        self.assertEqual(read(u.path('data', 'misc', 'techo5', 'state.json')), settings)
        self.assertFalse(os.path.exists(u.path('data', 'techo5-linux', 'switch')), 'the download stays on the unit')
        folder = os.path.join(self.dir, 'backups', SERIAL)
        [copy] = os.listdir(folder)
        self.assertEqual(read(os.path.join(folder, copy)), settings)
        self.assertIn('lost:      what slot b holds now: %s (good)' % self.SPARE, out)
        self.assertIn('--back', out)
        self.assertIn('has not been tried', out)
        # The unit's line editor cuts a long line, and Console's guard adds some 300 characters.
        self.assertLess(max(len(c) for c in u.commands()), 700)

    def test_no_watch_leaves_the_slot_on_trial(self):
        self.unit.set_faults(never_commit=True)
        out = self.run_tool('--force', '--no-watch')
        self.assertTrue(self.unit.state('b').startswith('trial'), self.unit.state('b'))
        self.assertIn('on trial', out)

    def test_from_pc(self):
        self.run_tool('--force', '--from-pc')
        self.assertEqual(self.unit.release('b'), release_line(self.NEW))
        [wget] = self.sent('wget ')
        self.assertIn('http://127.0.0.1:', wget)
        self.assertNotIn('example.invalid', wget)

    def test_a_download_left_by_an_earlier_run_is_used(self):
        folder = self.unit.path('data', 'techo5-linux', 'switch')
        os.makedirs(folder)
        shutil.copyfile(self.tarball, os.path.join(folder, os.path.basename(self.tarball)))
        self.run_tool('--force', '--no-watch')
        self.assertEqual(self.unit.release('b'), release_line(self.NEW))
        self.assertEqual(self.sent('wget '), [])

    def test_the_server_gives_out_one_file_and_then_ends(self):
        opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))
        with inst.serve_one(self.tarball, '127.0.0.1') as url:
            with opener.open(url, timeout=10) as r:
                self.assertEqual(hashlib.sha256(r.read()).hexdigest(), lib.hash_file(self.tarball))
            for other in (url.rsplit('/', 2)[0] + '/' + os.path.basename(self.tarball), url + 'x'):
                with self.assertRaises(urllib.error.HTTPError) as c:
                    opener.open(other, timeout=10)
                self.assertEqual(c.exception.code, 404)
                c.exception.close()
        with self.assertRaises(OSError):
            opener.open(url, timeout=5)

    # -------------------------------------------------------------------------------------- stopping

    def test_wrong_sha256_installs_nothing(self):
        rootfs(os.path.join(self.unit.net, 'swapped.tar.gz'), 'v9.9.9')
        self.unit.set_faults(swapped=True)
        try:
            self.run_tool('--force')
            said = 'went through'
        except Fail as e:
            said = str(e)
        self.assert_nothing_installed()
        self.assertIn('does not match the signed manifest', said)
        self.assertFalse(os.path.exists(self.unit.path('data', 'techo5-linux', 'switch')))

    def test_a_download_that_fails_installs_nothing(self):
        self.unit.set_faults(wget_fails=True)
        said = self.refused('--force')
        self.assertIn('could not download', said)
        self.assertIn('--from-pc', said)
        self.assert_nothing_installed()

    def test_a_running_slot_on_trial_stops_before_any_write(self):
        self.slot('a', self.OLD, 'trial 2')
        before = self.snapshot()
        self.assertIn('not good', self.refused('--force'))
        self.assertEqual(self.snapshot(), before)

    def test_a_waiting_restart_stops(self):
        write(self.unit.path('store', 'active'), 'b\n')
        before = self.snapshot()
        self.assertIn('restart is waiting', self.refused('--force'))
        self.assertEqual(self.snapshot(), before)

    def test_another_board_stops(self):
        write(self.unit.path('etc', 'techo5', 'device.conf'), 'T5_BOARD=cronos\n')
        before = self.snapshot()
        self.assertIn('no athena is on USB', self.refused('--force'))
        self.assertIn('athena) only', self.refused('--force', '--serial', SERIAL))
        self.assertEqual(self.snapshot(), before)

    def test_too_little_room_stops(self):
        write(os.path.join(self.unit.ctl, 'free'), '50000\n')
        before = self.snapshot()
        self.assertIn('MB free', self.refused('--force'))
        self.assertEqual(self.snapshot(), before)

    def test_the_release_it_runs_already(self):
        self.slot('a', self.NEW, 'good')
        self.unit.booted('a')
        self.assertIn('already runs', self.refused('--force'))

    def test_the_release_in_the_other_slot_points_to_back(self):
        self.slot('b', self.NEW, 'good')
        before = self.snapshot()
        self.assertIn('--back', self.refused())
        self.assertEqual(self.snapshot(), before)

    def test_an_older_release_needs_a_yes(self):
        self.slot('a', 'v1.6.90', 'good')
        self.unit.booted('a')
        before = self.snapshot()
        self.assertIn('nobody is at the terminal', self.refused())
        self.assertIn('WARNING', self.out)
        self.assertEqual(self.snapshot(), before)
        # At the terminal, the everyday word is not enough for an older release.
        self.patch(inst, 'interactive', lambda: True)
        self.patch(lib, 'interactive', lambda: True)
        lib.input = lambda prompt: 'SWITCH'  # found before the built-in one
        self.addCleanup(delattr, lib, 'input')
        self.assertIn('nothing was changed', self.refused('--serial', SERIAL))
        self.assertEqual(self.snapshot(), before)
        lib.input = lambda prompt: 'OLDER'
        self.run_tool('--serial', SERIAL, '--no-watch')
        self.assertEqual(self.unit.release('b'), release_line(self.NEW))

    def test_force_goes_to_an_older_release(self):
        self.slot('a', 'v1.6.90', 'good')
        self.unit.booted('a')
        self.assertIn('WARNING', self.run_tool('--force', '--no-watch'))
        self.assertEqual(self.unit.release('b'), release_line(self.NEW))

    def test_dry_run_writes_nothing(self):
        for args in (['--dry-run'], ['--dry-run', '--force'], ['--dry-run', '--from-pc'], ['--dry-run', '--back']):
            before = self.snapshot()
            out = self.run_tool(*args)
            self.assertIn('nothing was written', out)
            self.assertEqual(self.snapshot(), before, args)
        self.assertFalse(os.path.exists(os.path.join(self.dir, 'backups')))
        self.assertFalse(os.path.exists(os.path.join(self.dir, 'build')))

    def test_an_earlier_run_still_at_work_stops(self):
        self.unit.set_faults(busy=True)
        self.assertIn('still at work', self.refused('--force'))
        self.assertEqual(self.sent('slotctl install'), [])

    def test_several_units_and_nobody_to_ask(self):
        self.unit.set_faults(two_units=True)
        self.assertIn('pass --serial', self.refused('--force'))

    def test_what_slotctl_refuses_is_said(self):
        rootfs(self.tarball, self.NEW, boot_sh=False)
        self.release = FakeRelease(self.NEW, self.tarball)
        said = self.refused('--force')
        self.assertIn('did not install', said)
        self.assertIn('slot b now holds nothing', said)
        self.assertEqual(read(self.unit.path('store', 'active')), 'a\n')
        self.assertEqual(self.sent('reboot'), [])

    # -------------------------------------------------------------------------------------- a bad line, a bad slot

    def test_console_lost_while_downloading(self):
        self.unit.set_faults(lose_at_download=10000)
        said = self.refused('--force')
        self.assertIn('Nothing was installed', said)
        self.assertIn('run this again', said)
        self.assert_nothing_installed()

    def test_console_lost_for_a_moment_while_downloading(self):
        self.unit.set_faults(lose_at_download=3)
        self.run_tool('--force', '--no-watch')
        self.assertEqual(self.unit.release('b'), release_line(self.NEW))

    def test_a_slot_that_does_not_start_falls_back_and_is_said(self):
        self.unit.set_faults(fail_boot='b')
        said = self.refused('--force')
        self.assertIn('did not start', said)
        self.assertIn('runs %s from slot a again' % self.OLD, said)
        self.assertIn('Slot b is bad', said)
        self.assertNotIn('Done.', self.out)
        self.assertFalse(os.path.exists(self.unit.path('data', 'techo5-linux', 'switch')))

    # -------------------------------------------------------------------------------------- back

    def test_back(self):
        out = self.run_tool('--back', '--force')
        self.assertEqual(read(self.unit.path('run', 'techo5', 'slot')), 'b\n')
        self.assertEqual(read(self.unit.path('store', 'active')), 'b\n')
        self.assertIn('runs %s from slot b' % self.SPARE, out)
        self.assertEqual(self.sent('wget '), [])

    def test_back_without_a_good_slot(self):
        for state in ('bad', 'trial 3'):
            self.slot('b', self.SPARE, state)
            before = self.snapshot()
            self.assertIn('nothing good to go back to', self.refused('--back', '--force'))
            self.assertEqual(self.snapshot(), before)
        shutil.rmtree(self.unit.path('store', 'slots', 'b'))
        os.remove(self.unit.path('store', 'slots', 'b.state'))
        self.assertIn('nothing good to go back to', self.refused('--back', '--force'))


if __name__ == '__main__':
    unittest.main()
