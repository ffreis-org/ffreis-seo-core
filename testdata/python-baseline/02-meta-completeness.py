import html.parser, os, pathlib, sys

class MetaCollector(html.parser.HTMLParser):
    def __init__(self):
        super().__init__()
        self.tags, self.title_text, self._in_title = {}, None, False
    def handle_starttag(self, tag, attrs):
        a = dict(attrs)
        if tag == "title": self._in_title = True
        elif tag == "meta":
            key = a.get("name", a.get("property", ""))
            if key: self.tags[key.lower()] = a.get("content", "")
        elif tag == "link" and a.get("rel") == "canonical":
            self.tags["canonical"] = a.get("href", "")
    def handle_data(self, d):
        if self._in_title: self.title_text = (self.title_text or "") + d
    def handle_endtag(self, tag):
        if tag == "title": self._in_title = False

REQUIRED = [
    ("title",          lambda p: p.title_text and p.title_text.strip(),   "empty or missing <title>"),
    ("description",    lambda p: p.tags.get("description"),               "missing <meta name=description>"),
    ("canonical",      lambda p: p.tags.get("canonical","").startswith("http"), "missing or relative canonical"),
    ("robots",         lambda p: "robots" in p.tags,                      "missing <meta name=robots>"),
    ("og:title",       lambda p: p.tags.get("og:title"),                  "missing og:title"),
    ("og:description", lambda p: p.tags.get("og:description"),            "missing og:description"),
    ("og:image",       lambda p: p.tags.get("og:image","").startswith("http"), "missing or relative og:image"),
]

dist = pathlib.Path(os.environ["DIST_PATH"])
errors = []
for f in sorted(dist.rglob("*.html")):
    p = MetaCollector()
    p.feed(f.read_text(encoding="utf-8", errors="replace"))
    for _, check, msg in REQUIRED:
        if not check(p):
            errors.append(f"{f.name}: {msg}")

if errors:
    print("\n".join(errors), file=sys.stderr)
    sys.exit(1)
print(f"meta: OK ({len(list(dist.rglob('*.html')))} pages)")
