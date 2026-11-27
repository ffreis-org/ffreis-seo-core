import html.parser, os, pathlib, sys

class CanonicalCollector(html.parser.HTMLParser):
    def __init__(self):
        super().__init__(); self.canonical = None
    def handle_starttag(self, tag, attrs):
        a = dict(attrs)
        if tag == "link" and a.get("rel") == "canonical":
            self.canonical = a.get("href", "")

dist = pathlib.Path(os.environ["DIST_PATH"])
base_url = os.environ["BASE_URL"].rstrip("/")
errors = []
for f in sorted(dist.rglob("*.html")):
    c = CanonicalCollector()
    c.feed(f.read_text(encoding="utf-8", errors="replace"))
    if c.canonical is None:
        errors.append(f"{f.name}: missing canonical link")
    elif not c.canonical.startswith("http"):
        errors.append(f"{f.name}: canonical is not absolute: {c.canonical!r}")
    elif not c.canonical.startswith(base_url):
        errors.append(
            f"{f.name}: canonical {c.canonical!r} does not start with base URL {base_url!r}"
        )

if errors:
    print("\n".join(errors), file=sys.stderr)
    sys.exit(1)
print(f"canonical: OK ({len(list(dist.rglob('*.html')))} pages)")
