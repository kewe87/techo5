#!/usr/bin/env python3
"""Early warning for a new upstream release: what .github/workflows/upstream-watch.yml runs.

    python3 tools/ci/upstream_watch.py detect   # newest upstream release, and whether to try it
    python3 tools/ci/upstream_watch.py leg      # one device's tags: merge, then the checks, then the same on the tag alone
    python3 tools/ci/upstream_watch.py report   # the verdict, as Markdown, from every leg's result

The upstream tag is merged into a scratch copy of the fork's base branch, then the fork's feature branches one
after the other; a branch that conflicts is left out and listed. The checks run on that merge and on the tag
alone. A failure counts only if the tag alone does not have it, so what upstream has broken itself shows
(as "known") and does not turn the run red. Nothing is pushed, signed or sent anywhere: every merge lives in a
git worktree of the runner and goes away with it.

Settings come from the environment (the workflow's top): UPSTREAM_URL, BASE_BRANCH, FEATURE_BRANCHES (space
separated, merged in this order), DEVICE_TAGS (space separated build-tag sets, "show" for none). The leg reads
the plan detect made from WATCH_PLAN. In a runner's step the output goes to GITHUB_OUTPUT and
GITHUB_STEP_SUMMARY, anywhere else to the terminal.
"""
import argparse
import hashlib
import json
import os
import re
import subprocess
import sys
import time

MODULE = 'github.com/HuskerMinion/techo5/echod'
TAG_RE = re.compile(r'^refs/tags/(v\d+(?:\.\d+)*)$')
IDENT = ['-c', 'user.name=upstream-watch', '-c', 'user.email=upstream-watch@users.noreply.github.com',
         '-c', 'commit.gpgsign=false']
# Files that are made from other files and conflict at every merge (docs/fork-kw87.md, "Keeping up with
# upstream"): a conflict in these alone is not one, the file is made again.
REGENERATED = {'docs/translating.md': ['tools/locale/status.py']}
# Per command, so that a hung test ends the leg with a verdict and not with the job's timeout.
LIMITS = {'vet': 20 * 60, 'arm': 20 * 60, 'test': 40 * 60, 'other': 10 * 60}


# ---------------------------------------------------------------------------------------------- helpers

def run(cmd, cwd=None, env=None, timeout=None):
    """(exit code, output). A command that outlives its timeout gives 124 and what it had printed."""
    try:
        p = subprocess.run(cmd, cwd=cwd, env=env, stdout=subprocess.PIPE, stderr=subprocess.STDOUT,
                           universal_newlines=True, errors='replace', timeout=timeout)
        return p.returncode, p.stdout
    except subprocess.TimeoutExpired as e:
        out = e.stdout.decode('utf-8', 'replace') if isinstance(e.stdout, bytes) else (e.stdout or '')
        return 124, out + '\n(timed out after %d s)\n' % timeout
    except OSError as e:
        return 127, '%s: %s\n' % (cmd[0], e)


def git(*args, **kw):
    return run(['git'] + list(args), **kw)


def must(code_out, what):
    code, out = code_out
    if code != 0:
        die('%s failed (%d):\n%s' % (what, code, out))
    return out


def die(msg, code=2):
    sys.stderr.write('upstream-watch: %s\n' % msg)
    sys.exit(code)


def set_output(key, value):
    path = os.environ.get('GITHUB_OUTPUT')
    if path:
        with open(path, 'a', encoding='utf-8') as f:
            f.write('%s=%s\n' % (key, value))
    else:
        print('output %s=%s' % (key, value))


def summary(text):
    path = os.environ.get('GITHUB_STEP_SUMMARY')
    if path:
        with open(path, 'a', encoding='utf-8') as f:
            f.write(text + '\n')
    else:
        print(text)


def words(name):
    return os.environ.get(name, '').split()


def config(name, default=None):
    v = os.environ.get(name, default)
    if not v:
        die('%s is not set' % name)
    return v


def resolve(ref):
    """The commit of a branch of the fork as the runner's checkout has it (origin/<ref>), or None."""
    for cand in ('refs/remotes/origin/' + ref, 'refs/heads/' + ref):
        code, out = git('rev-parse', '--verify', '--quiet', cand + '^{commit}')
        if code == 0:
            return out.strip()
    return None


def has_commit(sha):
    return git('cat-file', '-e', sha + '^{commit}')[0] == 0


def is_ancestor(a, b):
    return git('merge-base', '--is-ancestor', a, b)[0] == 0


def upstream_tags(url):
    """{tag: commit}, release tags only (vX.Y.Z), newest first by version."""
    out = must(git('ls-remote', '--tags', url), 'git ls-remote ' + url)
    found, peeled = {}, {}
    for line in out.splitlines():
        sha, _, ref = line.partition('\t')
        if ref.endswith('^{}'):
            peeled[ref[:-3]] = sha
            continue
        found[ref] = sha
    tags = {}
    for ref, sha in found.items():
        m = TAG_RE.match(ref)
        if m:
            tags[m.group(1)] = peeled.get(ref, sha)
    order = sorted(tags, key=lambda t: tuple(int(x) for x in t[1:].split('.')), reverse=True)
    return [(t, tags[t]) for t in order]


def fetch_tag(url, tag, commit):
    if has_commit(commit):
        return
    must(git('fetch', '--quiet', '--no-tags', url, '+refs/tags/%s:refs/upstream-watch/%s' % (tag, tag)),
         'fetching ' + tag)
    if not has_commit(commit):
        die('%s does not point at %s any more' % (tag, commit))


def rel(pkg):
    pkg = pkg.split(' ')[0]
    if pkg == MODULE:
        return '.'
    return pkg[len(MODULE) + 1:] if pkg.startswith(MODULE + '/') else pkg


def already_checked(name):
    repo = os.environ.get('GITHUB_REPOSITORY')
    if not repo or not os.environ.get('GH_TOKEN'):
        return False
    code, out = run(['gh', 'api', '-X', 'GET', 'repos/%s/actions/artifacts' % repo, '-f', 'name=' + name,
                     '--jq', '[.artifacts[] | select(.expired | not)] | length'])
    return code == 0 and out.strip() not in ('', '0')


# ---------------------------------------------------------------------------------------------- detect

def cmd_detect(_):
    url = config('UPSTREAM_URL')
    base = config('BASE_BRANCH')
    manual = os.environ.get('MANUAL') == 'true'
    want = os.environ.get('INPUT_TAG', '').strip()

    tags = upstream_tags(url)
    if not tags:
        die('no release tag (vX.Y.Z) at ' + url)
    if want:
        pick = [t for t in tags if t[0] == want]
        if not pick:
            die('%s is not a release tag at %s' % (want, url))
        tag, commit = pick[0]
    else:
        tag, commit = tags[0]

    base_sha = resolve(base)
    if not base_sha:
        die('the base branch %s is not on origin' % base)
    fetch_tag(url, tag, commit)

    branches = []
    for name in words('FEATURE_BRANCHES'):
        branches.append({'name': name, 'sha': resolve(name)})

    key = hashlib.sha1(json.dumps([commit, base_sha, [b['sha'] for b in branches]]).encode()).hexdigest()[:10]
    marker = 'upstream-watch-%s-%s' % (tag, key)
    plan = {'upstream': url, 'tag': tag, 'tag_commit': commit, 'base': base, 'base_sha': base_sha,
            'branches': branches, 'key': key}

    run_it, reason = True, ''
    if not manual and is_ancestor(commit, base_sha):
        run_it, reason = False, '%s is already in %s' % (tag, base)
    elif not manual and already_checked(marker):
        run_it, reason = False, '%s was already tried against these branches (%s)' % (tag, marker)

    matrix = []
    for i, t in enumerate(words('DEVICE_TAGS')):
        matrix.append({'name': t.replace(',', '-'), 'tags': '' if t == 'show' else t, 'extras': i == 0})

    set_output('run', 'true' if run_it else 'false')
    set_output('tag', tag)
    set_output('marker', marker)
    set_output('plan', json.dumps(plan, separators=(',', ':')))
    set_output('matrix', json.dumps({'include': matrix}, separators=(',', ':')))
    if run_it:
        summary('Newest upstream release: `%s`%s. Trying it against `%s` and %d branches.'
                % (tag, ' (asked for by hand)' if manual else '', base, len(branches)))
    else:
        summary('No new upstream release to try: newest is `%s`, and %s.' % (tag, reason))


# ---------------------------------------------------------------------------------------------- merging

def merge_all(tree, plan):
    """Merge the tag, then each branch, in the worktree. Returns [step], tag_ok."""
    steps = []

    def attempt(label, sha, message):
        if not sha:
            return {'name': label, 'status': 'missing', 'files': []}
        head = git('rev-parse', 'HEAD', cwd=tree)[1].strip()
        code, out = git(*(IDENT + ['merge', '--no-edit', '-m', message, sha]), cwd=tree)
        if code == 0:
            now = git('rev-parse', 'HEAD', cwd=tree)[1].strip()
            return {'name': label, 'status': 'merged' if now != head else 'up-to-date', 'files': []}
        files = git('diff', '--name-only', '--diff-filter=U', cwd=tree)[1].split()
        if files and all(f in REGENERATED for f in files):
            # What the fork does by hand after every merge: take the table made again from the catalogs.
            for f in files:
                git('checkout', '--theirs', '--', f, cwd=tree)
            if run([sys.executable, '-B'] + REGENERATED[files[0]], cwd=tree)[0] == 0:
                git('add', '--', *files, cwd=tree)
                if git(*(IDENT + ['commit', '--no-edit']), cwd=tree)[0] == 0:
                    return {'name': label, 'status': 'merged', 'files': [],
                            'note': 'made again: ' + ', '.join(files)}
        git('merge', '--abort', cwd=tree)
        if files:
            return {'name': label, 'status': 'conflict', 'files': files}
        return {'name': label, 'status': 'error', 'files': [], 'detail': out.strip()[-400:]}

    first = attempt('tag ' + plan['tag'], plan['tag_commit'], 'Merge upstream %s' % plan['tag'])
    steps.append(first)
    tag_ok = first['status'] in ('merged', 'up-to-date')
    if tag_ok:
        for b in plan['branches']:
            steps.append(attempt(b['name'], b['sha'], 'Merge branch %s' % b['name']))
    else:
        for b in plan['branches']:
            steps.append({'name': b['name'], 'status': 'not tried', 'files': []})
    return steps, tag_ok


# ---------------------------------------------------------------------------------------------- checks

def package_ids(text, code):
    ids = sorted({rel(m.group(1)) for m in re.finditer(r'^# (\S+)', text, re.M)})
    if code != 0 and not ids:
        ids = ['(exit %d, see the log)' % code]
    return ids


def test_ids(text, code):
    """Failed tests as 'package.Test' from go test -json, and a package that failed with no test failing in it."""
    tests, pkgs = set(), set()
    for line in text.splitlines():
        m = re.match(r'^FAIL\s+(\S+) \[(?:setup|build) failed\]', line)
        if m:
            pkgs.add(m.group(1))
        if not line.startswith('{'):
            continue
        try:
            ev = json.loads(line)
        except ValueError:
            continue
        act = ev.get('Action')
        if act == 'build-fail' and ev.get('ImportPath'):
            pkgs.add(ev['ImportPath'].split(' ')[0])
        elif act == 'fail' and ev.get('Package'):
            if ev.get('Test'):
                tests.add((ev['Package'], ev['Test']))
            else:
                pkgs.add(ev['Package'])
    with_tests = {p for p, _ in tests}
    ids = ['%s.%s' % (rel(p), t) for p, t in tests]
    ids += ['%s [package]' % rel(p) for p in pkgs if p not in with_tests]
    ids = sorted(ids)
    if code != 0 and not ids:
        ids = ['(exit %d, see the log)' % code]
    return ids


def package_of(fid):
    m = re.match(r'^(.*?)\.(?:Test|Example|Fuzz)', fid)
    if m:
        return m.group(1)
    if fid.endswith(' [package]'):
        return fid[:-len(' [package]')]
    return None


def go_env(extra=None):
    env = dict(os.environ)
    env['GOFLAGS'] = (env.get('GOFLAGS', '') + ' -buildvcs=false').strip()
    env.update(extra or {})
    return env


def run_checks(tree, tags, extras, logdir, label):
    """{check: [failure ids]} for one tree; a check that did not run is absent."""
    mod = os.path.join(tree, 'echod')
    fails = {}
    os.makedirs(logdir, exist_ok=True)

    def logged(check, code, out):
        with open(os.path.join(logdir, '%s-%s.log' % (label, check)), 'w', encoding='utf-8') as f:
            f.write(out)
        return code, out

    tagargs = ['-tags', tags] if tags else []

    code, out = logged('vet', *run(['go', 'vet'] + tagargs + ['./...'], cwd=mod, env=go_env(), timeout=LIMITS['vet']))
    fails['vet'] = package_ids(out, code) if code else []

    arm = go_env({'GOOS': 'linux', 'GOARCH': 'arm', 'GOARM': '7'})
    code, out = logged('arm', *run(['go', 'build'] + tagargs + ['./...'], cwd=mod, env=arm, timeout=LIMITS['arm']))
    fails['arm'] = package_ids(out, code) if code else []

    code, out = logged('test', *run(['go', 'test', '-json', '-count=1'] + tagargs + ['./...'], cwd=mod,
                                    env=go_env(), timeout=LIMITS['test']))
    fails['test'] = test_ids(out, code) if code else []

    if extras:
        code, out = logged('gofmt', *run(['gofmt', '-l', '.'], cwd=mod, timeout=LIMITS['other']))
        fails['gofmt'] = sorted(out.split()) if out.strip() else (['(exit %d, see the log)' % code] if code else [])
        code, out = logged('locale', *run([sys.executable, '-B', 'tools/locale/status.py', '--check'], cwd=tree,
                                          timeout=LIMITS['other']))
        fails['locale'] = ['tools/locale/status.py --check'] if code else []
        py = []
        for script in ('tools/test_install_show.py', 'tools/test_build_image.py'):
            if os.path.exists(os.path.join(tree, script)):
                code, out = logged(os.path.basename(script), *run([sys.executable, '-B', script], cwd=tree,
                                                                  timeout=LIMITS['other']))
                if code:
                    py.append(script)
        fails['installer'] = py
    return fails


def retry_failures(tree, tags, ids, logdir):
    """The test failures that fail again, run on their packages alone."""
    pkgs = sorted({package_of(i) for i in ids if package_of(i)})
    if not pkgs:
        return list(ids)
    args = ['./' + p if p != '.' else '.' for p in pkgs]
    tagargs = ['-tags', tags] if tags else []
    code, out = run(['go', 'test', '-json', '-count=1'] + tagargs + args, cwd=os.path.join(tree, 'echod'),
                    env=go_env(), timeout=LIMITS['test'])
    with open(os.path.join(logdir, 'merged-retest.log'), 'w', encoding='utf-8') as f:
        f.write(out)
    again = set(test_ids(out, code)) if code else set()
    return [i for i in ids if i in again]


# ---------------------------------------------------------------------------------------------- leg

def cmd_leg(a):
    plan = json.loads(config('WATCH_PLAN'))
    name = config('LEG_NAME')
    tags = os.environ.get('LEG_TAGS', '')
    extras = os.environ.get('LEG_EXTRAS') == 'true'
    out_dir = a.out
    work = os.path.abspath(a.work)
    logdir = os.path.join(out_dir, 'logs', name)
    os.makedirs(logdir, exist_ok=True)

    fetch_tag(plan['upstream'], plan['tag'], plan['tag_commit'])
    for sha in [plan['base_sha']] + [b['sha'] for b in plan['branches'] if b['sha']]:
        if not has_commit(sha):
            die('%s is not in this checkout (a branch moved since detect?)' % sha)

    merged, ref = os.path.join(work, 'merged'), os.path.join(work, 'ref')
    must(git('worktree', 'add', '--detach', merged, plan['base_sha']), 'worktree for the merge')
    steps, tag_ok = merge_all(merged, plan)
    for s in steps:
        print('merge %-28s %s %s' % (s['name'], s['status'], ' '.join(s['files'])))

    started = time.time()
    result = {'name': name, 'tags': tags, 'extras': extras, 'merge': steps, 'tag_ok': tag_ok, 'checks': {}}
    new_total = 0
    if tag_ok:
        must(git('worktree', 'add', '--detach', ref, plan['tag_commit']), 'worktree for the tag')
        print('::group::checks on the merge (%s)' % (tags or 'show'))
        got = run_checks(merged, tags, extras, logdir, 'merged')
        print('::endgroup::')
        print('::group::the same on %s alone' % plan['tag'])
        base = run_checks(ref, tags, extras, logdir, 'tag')
        print('::endgroup::')
        for check, mine in got.items():
            theirs = base.get(check, [])
            new = [i for i in mine if i not in theirs]
            flaky = []
            if check == 'test' and new:
                again = retry_failures(merged, tags, new, logdir)
                flaky = [i for i in new if i not in again]
                new = again
            result['checks'][check] = {
                'new': new, 'flaky': flaky,
                'known': [i for i in mine if i in theirs],
                'fixed': [i for i in theirs if i not in mine],
            }
            new_total += len(new)
            print('%-9s new=%d known=%d fixed=%d flaky=%d' % (
                check, len(new), len(result['checks'][check]['known']),
                len(result['checks'][check]['fixed']), len(flaky)))
            for i in new:
                print('::error title=new failure (%s, %s)::%s' % (check, name, i))
    result['seconds'] = int(time.time() - started)
    with open(os.path.join(out_dir, 'result-%s.json' % name), 'w', encoding='utf-8') as f:
        json.dump(result, f, indent=1)
    return 1 if new_total else 0


# ---------------------------------------------------------------------------------------------- report

COLS = [('vet', 'vet'), ('arm', 'ARM build'), ('test', 'tests')]
EXTRA_COLS = [('gofmt', 'gofmt'), ('locale', 'locale status'), ('installer', 'installer tests')]


def cell(c):
    if c is None:
        return '-'
    if c['new']:
        text = '**%d new**' % len(c['new'])
    elif c['known']:
        text = 'known %d' % len(c['known'])
    else:
        text = 'ok'
    if c['fixed']:
        text += ', %d fixed' % len(c['fixed'])
    if c['flaky']:
        text += ', %d flaky' % len(c['flaky'])
    return text


def cmd_report(a):
    plan = json.loads(config('WATCH_PLAN'))
    expected = [t.replace(',', '-') for t in words('DEVICE_TAGS')]
    results, missing = {}, []
    for name in expected:
        p = os.path.join(a.results, 'result-%s.json' % name)
        if os.path.exists(p):
            with open(p, encoding='utf-8') as f:
                results[name] = json.load(f)
        else:
            missing.append(name)

    first = next(iter(results.values()), None)
    steps = first['merge'] if first else []
    conflicts = [s for s in steps if s['status'] in ('conflict', 'error')]
    new = []
    for r in results.values():
        for check, c in r['checks'].items():
            new += ['%s / %s: %s' % (r['name'], check, i) for i in c['new']]

    verdict_bad = bool(conflicts or new or missing)
    tag = plan['tag']
    lines = ['## Upstream watch: %s' % tag, '',
             'Upstream tag `%s` (`%s`) merged into `%s` (`%s`), then the fork branches in order. Nothing was pushed.'
             % (tag, plan['tag_commit'][:8], plan['base'], plan['base_sha'][:8]), '',
             'Result: **%s**' % ('FAIL' if verdict_bad else 'OK'), '']
    why = []
    if conflicts:
        why.append('%d merge conflict%s' % (len(conflicts), '' if len(conflicts) == 1 else 's'))
    if new:
        why.append('%d new failure%s' % (len(new), '' if len(new) == 1 else 's'))
    if missing:
        why.append('no result from: ' + ', '.join(missing))
    if why:
        lines += ['- ' + w for w in why] + ['']

    lines += ['### Merge', '', '| Step | Result | Files |', '| --- | --- | --- |']
    for s in steps:
        status = {'merged': 'merged', 'up-to-date': 'already in', 'conflict': '**conflict**',
                  'error': '**error**', 'missing': 'skipped (not on origin)',
                  'not tried': 'not tried (the tag did not merge)'}.get(s['status'], s['status'])
        detail = ', '.join('`%s`' % f for f in s['files']) or s.get('note', '') or s.get('detail', '')
        lines.append('| %s | %s | %s |' % (s['name'], status, detail))
    lines.append('')

    if results:
        lines += ['### Checks', '',
                  'A failure counts only if the tag alone does not have it: **new** fails the run, known ones are '
                  "upstream's own. Build tags `show` means none.", '',
                  '| Build tags | ' + ' | '.join(h for _, h in COLS) + ' | Time |',
                  '| --- | ' + ' | '.join('---' for _ in COLS) + ' | --- |']
        for name in expected:
            r = results.get(name)
            if r:
                lines.append('| %s | %s | %d min |' % (name, ' | '.join(cell(r['checks'].get(k)) for k, _ in COLS),
                                                     (r['seconds'] + 59) // 60))
            else:
                lines.append('| %s | %s | |' % (name, ' | '.join('no result' for _ in COLS)))
        ex = next((r for r in results.values() if r['extras']), None)
        if ex:
            lines += ['', 'Checks that do not depend on the tags: ' + ', '.join(
                '%s %s' % (h, cell(ex['checks'].get(k))) for k, h in EXTRA_COLS), '']
        if new:
            lines += ['### New failures', ''] + ['- `%s`' % n for n in sorted(set(new))] + ['']
        known = sorted({'%s' % i for r in results.values() for c in r['checks'].values() for i in c['known']})
        if known:
            lines += ['### Known failures (the tag alone has them too)', ''] + ['- `%s`' % i for i in known] + ['']
        flaky = sorted({i for r in results.values() for c in r['checks'].values() for i in c['flaky']})
        if flaky:
            lines += ['### Failed once, passed on a second run (not counted)', ''] + ['- `%s`' % i for i in flaky] + ['']
    if verdict_bad:
        lines += ['Logs of every leg are in the `result-*` artifacts of this run.', '']

    text = '\n'.join(lines)
    os.makedirs(a.results, exist_ok=True)
    with open(os.path.join(a.results, 'report.md'), 'w', encoding='utf-8') as f:
        f.write(text)
    summary(text)
    set_output('complete', 'false' if missing else 'true')
    return 1 if verdict_bad else 0


def main():
    ap = argparse.ArgumentParser(description=__doc__.split('\n')[0])
    sub = ap.add_subparsers(dest='cmd', required=True)
    sub.add_parser('detect').set_defaults(fn=cmd_detect)
    p = sub.add_parser('leg')
    p.add_argument('--out', default='watch-out')
    p.add_argument('--work', required=True, help='an empty directory for the two worktrees')
    p.set_defaults(fn=cmd_leg)
    p = sub.add_parser('report')
    p.add_argument('--results', default='watch-out')
    p.set_defaults(fn=cmd_report)
    a = ap.parse_args()
    sys.exit(a.fn(a) or 0)


if __name__ == '__main__':
    main()
