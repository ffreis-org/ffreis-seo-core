#!/usr/bin/env python3
"""Prove that shrinking a fixture changed no answer, on either side.

Two independent checks, because they fail on different mistakes:

1.  The five archived Python checkers are run twice over the *same set of
    files* — once with the original bytes, once with the reduced bytes — and
    must produce identical stdout and stderr. Comparing the same file set is
    what makes the comparison mean something: one checker (hreflang) is
    corpus-level, so running it over the whole dist and then over a curated
    subset would differ for reasons that have nothing to do with the
    reduction. This check is the one that catches anything the body
    contributed: the Python collectors overwrite on each match, so the LAST
    <link rel=canonical> in a document wins, body included.

2.  Each reduced file's bytes are compared against its original with the same
    reduction re-applied. That is what guarantees the Go side cannot move:
    every check in pkg/seorules reads <title>, <meta>, <link> and ld+json
    <script> bodies only, all of which the reduction leaves byte for byte, and
    all of which pkg/htmlscan resolves FIRST-match.

Check 1 is about semantics and check 2 is about bytes. Passing both is what
lets a 4 KB fixture stand in for a 75 KB page.
"""
import argparse
import os
import pathlib
import shutil
import subprocess
import sys
import tempfile

sys.path.insert(0, str(pathlib.Path(__file__).parent))
from reduce import reduce_html  # noqa: E402

SCRIPTS = [
    "01-structured-data.py",
    "02-meta-completeness.py",
    "03-hreflang-graph.py",
    "04-canonical.py",
    "05-sitemap.py",
]


def run_baseline(baseline: pathlib.Path, dist: str, base: str):
    out = {}
    for script in SCRIPTS:
        env = dict(os.environ, DIST_PATH=dist, BASE_URL=base)
        proc = subprocess.run(
            [sys.executable, str(baseline / script)],
            env=env, capture_output=True, text=True,
        )
        out[script] = (
            proc.returncode,
            sorted(proc.stdout.splitlines()),
            sorted(proc.stderr.splitlines()),
        )
    return out


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--full", required=True, help="the untouched built dist")
    ap.add_argument("--reduced", required=True, help="the curated corpus case")
    ap.add_argument("--base-url", required=True)
    ap.add_argument("--baseline", required=True, help="testdata/python-baseline")
    args = ap.parse_args()

    full = pathlib.Path(args.full)
    reduced = pathlib.Path(args.reduced)
    baseline = pathlib.Path(args.baseline)

    failures = []

    # ── check 2: bytes ───────────────────────────────────────────────────────
    for page in sorted(reduced.rglob("*.html")):
        rel = page.relative_to(reduced)
        original = full / rel
        if not original.is_file():
            failures.append(f"{rel}: no original under {full}")
            continue
        want = reduce_html(original.read_text(encoding="utf-8", errors="replace"))
        got = page.read_text(encoding="utf-8", errors="replace")
        if want != got:
            failures.append(f"{rel}: bytes are not the reduction of the original")

    # ── check 1: semantics, over the identical file set ──────────────────────
    with tempfile.TemporaryDirectory(prefix="seo-corpus-verify-") as tmp:
        mirror = pathlib.Path(tmp) / "full-subset"
        for path in sorted(reduced.rglob("*")):
            if not path.is_file():
                continue
            rel = path.relative_to(reduced)
            dest = mirror / rel
            dest.parent.mkdir(parents=True, exist_ok=True)
            src = full / rel
            shutil.copy2(src if src.is_file() else path, dest)

        a = run_baseline(baseline, str(mirror), args.base_url)
        b = run_baseline(baseline, str(reduced), args.base_url)

    for script in SCRIPTS:
        if a[script] != b[script]:
            failures.append(
                f"{script}: output differs after reduction\n"
                f"    original bytes: {a[script]}\n"
                f"    reduced bytes:  {b[script]}"
            )

    if failures:
        print(f"reduction verification FAILED for {reduced}", file=sys.stderr)
        for f in failures:
            print("  " + f, file=sys.stderr)
        sys.exit(1)


if __name__ == "__main__":
    main()
