#!/usr/bin/env python3
"""Shrink one compiled page to the part either SEO implementation reads.

A page out of ffreis-website-compiler is 50-80 KB, of which the inlined CSS,
the inlined JS and the body markup are 90%+ and are read by no check on
either side. This replaces exactly three things with a byte-count marker and
touches nothing else:

  * the inner text of every <style>
  * the inner text of every <script> whose type is not application/ld+json
  * everything between the <body> start tag and </body>

<title>, every <meta>, every <link> and every ld+json body survive byte for
byte. tools/corpus/verify_reduction.py proves that per file rather than
trusting this docstring.
"""
import re
import sys

STYLE = re.compile(r"(<style\b[^>]*>)(.*?)(</style>)", re.S | re.I)
SCRIPT = re.compile(r"(<script\b([^>]*)>)(.*?)(</script>)", re.S | re.I)
BODY = re.compile(r"(<body\b[^>]*>)(.*?)(</body>)", re.S | re.I)
LDJSON = re.compile(r"type\s*=\s*[\"']?application/ld\+json", re.I)

# Tags either implementation reads. If the body carries one, the body stays:
# both sides tokenize the whole document, and the Python collectors keep the
# LAST match, so dropping a body-level <link rel=canonical> would change the
# answer. Cheaper to keep the body than to argue it does not matter.
#
# <link> is deliberately narrowed to the two rels anything here looks at. Real
# pages in this fleet load a deferred stylesheet from the body, and treating
# that as load-bearing would keep every body in the corpus.
#
# <title> is deliberately NOT in this list even though the Python's collector
# accumulates text from every <title> element in the document, body included —
# knowalchemy's page carries four of them inside inline SVG. A body <title>
# can only add to that accumulated text, and the only question asked of a
# title is whether it is non-empty, so dropping one can only matter on a page
# whose *head* title is empty. That case is caught by
# tools/corpus/verify_reduction.py, which re-runs the Python checkers on both
# byte sequences. This guard is for the common case; the verification is what
# makes the reduction correct.
READ_IN_BODY = re.compile(
    r"<\s*meta\b"
    r"|<\s*link\b[^>]*\brel\s*=\s*[\"']?(canonical|alternate)\b"
    r"|application/ld\+json",
    re.I,
)

MARK = "/* {n} bytes elided by tools/corpus/regen.sh */"


def reduce_html(html: str) -> str:
    def style(m):
        return m.group(1) + MARK.format(n=len(m.group(2))) + m.group(3)

    def script(m):
        if LDJSON.search(m.group(2) or ""):
            return m.group(0)
        return m.group(1) + MARK.format(n=len(m.group(3))) + m.group(4)

    def body(m):
        if READ_IN_BODY.search(m.group(2)):
            return m.group(0)
        return (
            m.group(1)
            + "\n<!-- {n} bytes of body markup elided by tools/corpus/regen.sh -->\n".format(
                n=len(m.group(2))
            )
            + m.group(3)
        )

    html = STYLE.sub(style, html)
    html = SCRIPT.sub(script, html)
    html = BODY.sub(body, html)
    return html


def main():
    src, dst = sys.argv[1], sys.argv[2]
    with open(src, encoding="utf-8") as fh:
        html = fh.read()
    with open(dst, "w", encoding="utf-8") as fh:
        fh.write(reduce_html(html))


if __name__ == "__main__":
    main()
