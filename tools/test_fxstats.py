#!/usr/bin/env python3
"""Offline tests for fxstats.py and for the counting in tools/gpu/techo5-gpu.c.

    python3 tools/test_fxstats.py

The parser and the sums run on lines of the shape the helper and the screen write. The helper's own
counting (the block between its "frame statistics" markers) is compiled on its own with a clock of the
test's and run, when a C compiler is there, and its lines are read by the parser.
"""
import importlib.util
import io
import os
import re
import shutil
import subprocess
import tempfile
import unittest
from contextlib import redirect_stderr, redirect_stdout

HERE = os.path.dirname(os.path.abspath(__file__))
spec = importlib.util.spec_from_file_location('fxstats', os.path.join(HERE, 'fxstats.py'))
fx = importlib.util.module_from_spec(spec)
spec.loader.exec_module(fx)

GPU_LINE = 'techo5-gpu: frames tag=19 n=58 p50=16.7 p95=17.2 max=33.4 over41=0 self=44 req=14 gap=0 sum=968'
SCREEN_LINE = 'time=2026-12-12T10:00:01Z level=INFO msg="screen frames window" tag=19 n=58 p50=16.7 p95=17.2 max=33.4 over41=1 gap=0 sum=970'


class Parse(unittest.TestCase):
    def test_helper_line(self):
        r = fx.parse_line(GPU_LINE)
        self.assertEqual(r['source'], 'gpu')
        self.assertEqual((r['tag'], r['n'], r['p50'], r['p95'], r['max']), (19, 58, 16.7, 17.2, 33.4))
        self.assertEqual((r['over41'], r['self'], r['req'], r['gap'], r['sum']), (0, 44, 14, 0, 968))

    def test_screen_line(self):
        r = fx.parse_line(SCREEN_LINE)
        self.assertEqual(r['source'], 'screen')
        self.assertEqual((r['tag'], r['n'], r['over41'], r['sum']), (19, 58, 1, 970))
        self.assertNotIn('self', r)

    def test_whole_numbers_as_slog_writes_them(self):
        r = fx.parse_line('msg="screen frames window" tag=7 n=3 p50=17 p95=17 max=34 over41=0 gap=0 sum=51')
        self.assertEqual((r['p50'], r['max']), (17, 34))

    def test_other_lines(self):
        for line in ('', 'techo5-gpu: show: the GPU 1.00 ms', 'screen frames count=3 mean_ms=4 worst_ms=9 drawn_by=gpu',
                     'techo5-gpu: frames tag=1', 'techo5-gpu: frames tag=x n=1 p50=1 p95=1 max=1 over41=0'):
            self.assertIsNone(fx.parse_line(line), line)

    def test_tag_names(self):
        self.assertEqual(fx.tag_name(7 | 2 << 3), 'ring/replying')
        self.assertEqual(fx.tag_name(3 | 0 << 3), 'docked/listening')
        self.assertEqual(fx.tag_name(7 | 4 << 3), 'ring/p4')


class Sums(unittest.TestCase):
    def test_a_row_for_each_tag_and_source(self):
        lines = [
            'techo5-gpu: frames tag=23 n=50 p50=20.0 p95=20.0 max=20.0 over41=0 self=40 req=10 gap=0 sum=1000',
            'techo5-gpu: frames tag=23 n=50 p50=20.0 p95=30.0 max=60.0 over41=5 self=30 req=20 gap=1 sum=1000',
            'techo5-gpu: frames tag=15 n=10 p50=16.0 p95=17.0 max=17.0 over41=0 self=0 req=10 gap=0 sum=160',
            SCREEN_LINE.replace('tag=19', 'tag=23'),
        ]
        rows = fx.summarize(filter(None, map(fx.parse_line, lines)))
        by = {(r['source'], r['tag']): r for r in rows}
        self.assertEqual(len(rows), 3)
        r = by[('gpu', 23)]
        self.assertEqual((r['windows'], r['n'], r['over41'], r['gap']), (2, 100, 5, 1))
        self.assertAlmostEqual(r['fps'], 50.0)
        self.assertAlmostEqual(r['p50'], 20.0)
        self.assertAlmostEqual(r['p95'], 25.0)
        self.assertEqual(r['max'], 60.0)
        self.assertAlmostEqual(r['late'], 0.05)
        self.assertAlmostEqual(r['worst'], 0.10)
        self.assertAlmostEqual(r['self_share'], 0.70)
        self.assertAlmostEqual(r['req_per_s'], 15.0)
        r = by[('gpu', 15)]
        self.assertAlmostEqual(r['fps'], 62.5)
        s = by[('screen', 23)]
        self.assertIsNone(s['self_share'])
        self.assertEqual(s['over41'], 1)

    def test_table_and_exit_code(self):
        out, err = io.StringIO(), io.StringIO()
        with tempfile.TemporaryDirectory() as d:
            path = os.path.join(d, 'log')
            with open(path, 'w') as f:
                f.write('boot\n' + GPU_LINE + '\n' + SCREEN_LINE + '\nlater\n')
            with redirect_stdout(out), redirect_stderr(err):
                self.assertEqual(fx.main([path]), 0)
            empty = os.path.join(d, 'empty')
            open(empty, 'w').close()
            with redirect_stdout(out), redirect_stderr(err):
                self.assertEqual(fx.main([empty]), 1)
        text = out.getvalue()
        self.assertIn('docked/replying', text)
        self.assertIn('gpu', text)
        self.assertIn('screen', text)
        self.assertIn('fps', text.splitlines()[0])
        self.assertIn('no frame counts', err.getvalue())


HARNESS = r'''
#define _GNU_SOURCE
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
static const char *log_name = "techo5-gpu";
static double clk;
static double now_ms(void) { return clk; }
#define say(...) do { fprintf(stderr, "%s: ", log_name); fprintf(stderr, __VA_ARGS__); fputc('\n', stderr); } while (0)
@BLOCK@
int main(void)
{
	char op;
	double v;
	char again;
	/* t <tag>: a frame is asked for under that tag; f <ms> [a]: it flips at ms; i: nothing moves any more */
	while (scanf(" %c", &op) == 1) {
		if (op == 't') {
			scanf("%lf", &v);
			fxs_tag((uint32_t)v);
		} else if (op == 'f') {
			scanf("%lf", &clk);
			again = 0;
			if (scanf(" %1[a]", &again) != 1)
				again = 0;
			fxs.again = again == 'a';
			fxs_flip();
			fxs.again = 0;
		} else if (op == 'i') {
			fxs_flush();
		}
	}
	return 0;
}
'''


def helper_block():
    with open(os.path.join(HERE, 'gpu', 'techo5-gpu.c'), encoding='utf-8', newline='') as f:
        src = f.read().replace('\r\n', '\n')
    m = re.search(r'^// ---- frame statistics ----\n.*?^// ---- end of frame statistics ----\n', src, re.S | re.M)
    assert m, 'the frame statistics block is gone from techo5-gpu.c'
    return m.group(0)


@unittest.skipUnless(shutil.which('cc') or shutil.which('gcc'), 'no C compiler')
class HelperCounting(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.dir = tempfile.mkdtemp()
        cls.addClassCleanup(shutil.rmtree, cls.dir)
        c = os.path.join(cls.dir, 'h.c')
        with open(c, 'w') as f:
            f.write(HARNESS.replace('@BLOCK@', helper_block()))
        cls.exe = os.path.join(cls.dir, 'h')
        cc = shutil.which('cc') or shutil.which('gcc')
        r = subprocess.run([cc, '-O2', '-Wall', '-Wextra', '-Werror', '-Wno-unused-parameter', '-Wno-unused-result',
                            '-o', cls.exe, c], capture_output=True, text=True)
        if r.returncode:
            raise AssertionError(r.stderr)

    def run_scenario(self, text):
        r = subprocess.run([self.exe], input=text, capture_output=True, text=True, check=True)
        self.assertEqual(r.stdout, '')
        return [fx.parse_line(line) or line for line in r.stderr.splitlines()]

    def test_a_window_is_a_second_and_the_rest_is_said_when_it_stops(self):
        steps = ['t 5', 'f 1000'] + ['f %d' % (1000 + 20 * k) for k in range(1, 51)]
        steps += ['f 2020 a', 'f 2040 a', 'i']
        got = self.run_scenario('\n'.join(steps))
        self.assertEqual(len(got), 2, got)
        a, b = got
        self.assertEqual((a['tag'], a['n'], a['p50'], a['p95'], a['max'], a['over41']), (5, 50, 20.0, 20.0, 20.0, 0))
        self.assertEqual((a['self'], a['req'], a['gap'], a['sum']), (0, 50, 0, 1000))
        self.assertEqual((b['n'], b['self'], b['req'], b['sum']), (2, 2, 0, 40))

    def test_late_frames_pauses_and_a_new_tag(self):
        steps = ['t 7', 'f 5000', 'f 5010', 'f 5060', 'f 5070', 'f 6000', 'f 6010', 't 0', 'f 6020', 'f 6030']
        got = self.run_scenario('\n'.join(steps))
        self.assertEqual(len(got), 2, got)
        a, b = got
        self.assertEqual((a['n'], a['p50'], a['p95'], a['max'], a['over41'], a['gap']), (3, 10.0, 50.0, 50.0, 1, 0))
        self.assertEqual((b['tag'], b['n'], b['gap'], b['sum']), (7, 1, 1, 10))

    def test_a_tag_changing_closes_its_window(self):
        got = self.run_scenario('\n'.join(['t 3', 'f 100', 'f 116', 'f 133', 't 4', 'f 150', 'f 166', 'i']))
        self.assertEqual([(r['tag'], r['n']) for r in got], [(3, 2), (4, 2)])

    def test_no_tag_counts_and_says_nothing(self):
        steps = ['f %d' % (100 + 17 * k) for k in range(200)] + ['t 0', 'f 9000', 'f 9017', 'i']
        self.assertEqual(self.run_scenario('\n'.join(steps)), [])


if __name__ == '__main__':
    unittest.main()
