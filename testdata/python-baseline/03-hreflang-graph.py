import html.parser, os, pathlib, sys

class HreflangCollector(html.parser.HTMLParser):
    def __init__(self):
        super().__init__(); self.entries = {}
    def handle_starttag(self, tag, attrs):
        a = dict(attrs)
        if tag == "link" and a.get("rel") == "alternate" and "hreflang" in a:
            self.entries[a["hreflang"]] = a.get("href", "")

dist = pathlib.Path(os.environ["DIST_PATH"])
base_url = os.environ["BASE_URL"].rstrip("/")
errors = []

page_hreflang = {}
for f in sorted(dist.rglob("*.html")):
    c = HreflangCollector()
    c.feed(f.read_text(encoding="utf-8", errors="replace"))
    if c.entries:
        page_hreflang[f] = c.entries

if not page_hreflang:
    print("hreflang: no hreflang entries found — skipping")
    sys.exit(0)

for f, entries in page_hreflang.items():
    for lang, href in entries.items():
        if not href.startswith("http"):
            errors.append(f"{f.name}: hreflang[{lang}] is not an absolute URL: {href!r}")
    if "x-default" not in entries:
        errors.append(f"{f.name}: hreflang set is missing x-default")

lang_sets = {f: frozenset(e.keys()) for f, e in page_hreflang.items()}
canonical_set = next(iter(lang_sets.values()))
for f, ls in lang_sets.items():
    if ls != canonical_set:
        errors.append(
            f"{f.name}: hreflang lang set {sorted(ls)} differs from "
            f"{sorted(canonical_set)} (first seen in {next(iter(lang_sets)).name})"
        )

def href_to_local(href):
    if not href.startswith(base_url):
        return None
    rel = href[len(base_url):].lstrip("/")
    for candidate in [
        dist / (rel.rstrip("/") + "/index.html"),
        dist / (rel or "index.html"),
        dist / (rel.rstrip("/") + ".html"),
    ]:
        if candidate.is_file():
            return candidate
    return None

href_source = {}
for f, entries in page_hreflang.items():
    for lang, href in entries.items():
        if lang != "x-default":
            href_source.setdefault(href, []).append((f, lang))

for href, sources in href_source.items():
    target = href_to_local(href)
    if target is None:
        continue
    if target not in page_hreflang:
        errors.append(
            f"{target.name}: referenced via hreflang from "
            f"{sources[0][0].name} but has no hreflang entries"
        )
        continue
    target_entries = page_hreflang[target]
    for src_file, src_lang in sources:
        if src_lang not in target_entries:
            errors.append(
                f"{target.name}: missing hreflang[{src_lang}] "
                f"(expected to reference back to {src_file.name})"
            )

if errors:
    print("\n".join(errors), file=sys.stderr)
    sys.exit(1)
print(f"hreflang: OK ({len(page_hreflang)} pages with hreflang)")
