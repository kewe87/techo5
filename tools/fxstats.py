#!/usr/bin/env python3
"""Sums up the frame counts of a device log, a row for each tag.

    python3 tools/fxstats.py techo5.log [more logs]       (or the log on stdin)

With TECHO5_FXSTATS=1 in the daemon's environment the GPU helper (techo5-gpu) and the screen count the
frames the display tags: the time from one flip to the next, in windows of up to a second. This reads
their lines,

    techo5-gpu: frames tag=19 n=58 p50=16.7 p95=17.2 max=33.4 over41=0 self=44 req=14 gap=0 sum=968
    ... screen frames window tag=19 n=58 p50=16.7 p95=17.2 max=33.4 over41=0 gap=0 sum=968

and gives each tag and source (gpu: the helper's flips; screen: the end of each Present) one row:
fps is the frames over the time they took, pauses (gaps over 500 ms) left out; p50 and p95 are the
windows' own, averaged by how many frames each had (the log has no more than those), max the largest;
over41 is the frames later than 41.7 ms (under 24 a second), and its share, with the share in the worst
window; self is the share of the helper's frames it drew again by itself, req/s the frames that came of
a request.
"""
import re
import sys
from collections import OrderedDict

STATES = {1: 'full', 2: 'docking', 3: 'docked', 4: 'fading', 5: 'undocking', 6: 'standing', 7: 'ring'}
PHASES = {0: 'listening', 1: 'thinking', 2: 'replying', 3: 'lingering'}

LINE = re.compile(r'(?:(?P<gpu>techo5-gpu: frames)|(?P<screen>screen frames window)"?)(?P<kv>(?:\s+[\w.]+=\S+)+)')


def parse_line(line):
    """One of the counting lines as a dict (source 'gpu' or 'screen', the numbers as numbers); None for any
    other line."""
    m = LINE.search(line)
    if not m:
        return None
    rec = {'source': 'gpu' if m.group('gpu') else 'screen'}
    for kv in m.group('kv').split():
        k, _, v = kv.partition('=')
        try:
            rec[k] = float(v) if '.' in v else int(v)
        except ValueError:
            return None
    for k in ('tag', 'n', 'p50', 'p95', 'max', 'over41'):
        if k not in rec:
            return None
    return rec


def tag_name(tag):
    """The tag the display gives (state in the low three bits, the turn's phase above): "ring/replying"."""
    state, phase = tag & 7, tag >> 3
    return '%s/%s' % (STATES.get(state, 's%d' % state), PHASES.get(phase, 'p%d' % phase))


def summarize(records):
    """A row for each (source, tag), in the order they first came."""
    rows = OrderedDict()
    for r in records:
        key = (r['source'], r['tag'])
        row = rows.setdefault(key, dict(source=r['source'], tag=r['tag'], windows=0, n=0, sum=0.0, p50=0.0, p95=0.0,
                                       max=0.0, over41=0, worst=0.0, self=0, req=0, gap=0, has_self=False))
        n = r['n']
        row['windows'] += 1
        row['n'] += n
        row['p50'] += r['p50'] * n
        row['p95'] += r['p95'] * n
        row['max'] = max(row['max'], r['max'])
        row['over41'] += r['over41']
        row['worst'] = max(row['worst'], r['over41'] / n if n else 0.0)
        row['gap'] += r.get('gap', 0)
        # sum is the time the window's frames took; a log without it is taken as the mean of p50 and p95.
        row['sum'] += r['sum'] if 'sum' in r else n * (r['p50'] + r['p95']) / 2
        if 'self' in r:
            row['has_self'] = True
            row['self'] += r['self']
            row['req'] += r.get('req', 0)
    for row in rows.values():
        n = row['n']
        row['p50'] = row['p50'] / n if n else 0.0
        row['p95'] = row['p95'] / n if n else 0.0
        row['fps'] = 1000.0 * n / row['sum'] if row['sum'] else 0.0
        row['late'] = row['over41'] / n if n else 0.0
        row['self_share'] = row['self'] / n if n and row['has_self'] else None
        row['req_per_s'] = 1000.0 * row['req'] / row['sum'] if row['sum'] and row['has_self'] else None
    return list(rows.values())


def table(rows):
    head = ('source', 'tag', 'name', 'windows', 'n', 'fps', 'p50', 'p95', 'max', 'over41', 'over41%', 'worst%', 'self%', 'req/s', 'gaps')
    out = [head]
    for r in sorted(rows, key=lambda r: (r['source'], r['tag'])):
        out.append((
            r['source'], str(r['tag']), tag_name(r['tag']), str(r['windows']), str(r['n']), '%.1f' % r['fps'],
            '%.1f' % r['p50'], '%.1f' % r['p95'], '%.1f' % r['max'], str(r['over41']), '%.1f' % (100 * r['late']),
            '%.1f' % (100 * r['worst']),
            '-' if r['self_share'] is None else '%.0f' % (100 * r['self_share']),
            '-' if r['req_per_s'] is None else '%.1f' % r['req_per_s'], str(r['gap'])))
    widths = [max(len(row[i]) for row in out) for i in range(len(head))]
    return '\n'.join('  '.join(c.ljust(w) if i < 3 else c.rjust(w) for i, (c, w) in enumerate(zip(row, widths))).rstrip()
                     for row in out)


def main(argv):
    records = []
    streams = [open(p, encoding='utf-8', errors='replace') for p in argv] or [sys.stdin]
    for f in streams:
        with f:
            records.extend(r for r in map(parse_line, f) if r)
    if not records:
        print('no frame counts in the log (TECHO5_FXSTATS=1 in the daemon, and a turn on screen)', file=sys.stderr)
        return 1
    print(table(summarize(records)))
    return 0


if __name__ == '__main__':
    sys.exit(main(sys.argv[1:]))
