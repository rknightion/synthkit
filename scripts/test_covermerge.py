# SPDX-License-Identifier: AGPL-3.0-only
import os
import sys
import tempfile
import unittest

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import covermerge


def profile(directory, name, lines, mode="atomic"):
    path = os.path.join(directory, name)
    with open(path, "w") as handle:
        handle.write(f"mode: {mode}\n" + "".join(line + "\n" for line in lines))
    return path


class MergeTest(unittest.TestCase):
    def test_counts_add_for_shared_blocks_and_disjoint_blocks_survive(self):
        with tempfile.TemporaryDirectory() as d:
            a = profile(d, "a.out", ["p/x.go:1.1,2.2 3 1", "p/x.go:3.1,4.2 2 0"])
            b = profile(d, "b.out", ["p/x.go:1.1,2.2 3 4", "q/y.go:1.1,2.2 1 7"])
            out = os.path.join(d, "m.out")
            covermerge.write_merged(out, [a, b])
            with open(out) as handle:
                merged = handle.read().splitlines()
            self.assertEqual(
                merged,
                ["mode: atomic", "p/x.go:1.1,2.2 3 5", "p/x.go:3.1,4.2 2 0", "q/y.go:1.1,2.2 1 7"],
            )

    def test_a_block_missed_by_every_profile_stays_uncovered(self):
        with tempfile.TemporaryDirectory() as d:
            a = profile(d, "a.out", ["p/x.go:1.1,2.2 3 0"])
            b = profile(d, "b.out", ["p/x.go:1.1,2.2 3 0"])
            _, blocks = covermerge.merge([a, b])
            self.assertEqual(blocks["p/x.go:1.1,2.2"], [3, 0])

    def test_set_mode_keeps_the_maximum(self):
        with tempfile.TemporaryDirectory() as d:
            a = profile(d, "a.out", ["p/x.go:1.1,2.2 3 1"], "set")
            b = profile(d, "b.out", ["p/x.go:1.1,2.2 3 0"], "set")
            self.assertEqual(covermerge.merge([a, b])[1]["p/x.go:1.1,2.2"], [3, 1])

    def test_mixed_modes_and_non_profiles_are_refused(self):
        with tempfile.TemporaryDirectory() as d:
            a = profile(d, "a.out", ["p/x.go:1.1,2.2 3 1"], "atomic")
            b = profile(d, "b.out", ["p/x.go:1.1,2.2 3 1"], "set")
            with self.assertRaises(SystemExit):
                covermerge.merge([a, b])
            junk = os.path.join(d, "junk.out")
            with open(junk, "w") as handle:
                handle.write("not a profile\n")
            with self.assertRaises(SystemExit):
                covermerge.merge([junk])

    def test_a_changed_statement_count_is_refused(self):
        with tempfile.TemporaryDirectory() as d:
            a = profile(d, "a.out", ["p/x.go:1.1,2.2 3 1"])
            b = profile(d, "b.out", ["p/x.go:1.1,2.2 4 1"])
            with self.assertRaises(SystemExit):
                covermerge.merge([a, b])


if __name__ == "__main__":
    unittest.main()
