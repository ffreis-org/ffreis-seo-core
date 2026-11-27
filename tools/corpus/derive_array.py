#!/usr/bin/env python3
"""Collapse a real page's separate ld+json blocks into one array block.

No site in this fleet emits the array form of JSON-LD: every page declares
each entity in its own <script type="application/ld+json">. The array form is
nonetheless half of the first divergence README.md says the Go port fixed, so
the differential needs a fixture carrying it — and a hand-written one would
prove nothing about real output.

So this takes a real compiled page and rewrites only the nesting: the first
ld+json block becomes a JSON array holding every block's parsed value, in
document order, and the remaining blocks are dropped. Every byte of JSON
inside is the compiler's. The manifest records this case as DERIVED for
exactly that reason.
"""
import json
import re
import sys

BLOCK = re.compile(
    r"<script[^>]*type=[\"']application/ld\+json[\"'][^>]*>(.*?)</script>",
    re.S | re.I,
)


def main():
    src, dst = sys.argv[1], sys.argv[2]
    with open(src, encoding="utf-8") as fh:
        html = fh.read()

    blocks = list(BLOCK.finditer(html))
    if len(blocks) < 2:
        raise SystemExit(
            f"{src}: need at least two ld+json blocks to merge, found {len(blocks)}"
        )

    merged = [json.loads(m.group(1).strip()) for m in blocks]
    payload = json.dumps(merged, ensure_ascii=False, indent=2)

    out = []
    cursor = 0
    for i, m in enumerate(blocks):
        out.append(html[cursor:m.start(1)] if i == 0 else "")
        if i == 0:
            out.append("\n" + payload + "\n")
            cursor = m.end(1)
        else:
            # drop the whole <script>...</script>, keeping the text before it
            out.append(html[cursor:m.start(0)])
            cursor = m.end(0)
    out.append(html[cursor:])

    with open(dst, "w", encoding="utf-8") as fh:
        fh.write("".join(out))


if __name__ == "__main__":
    main()
