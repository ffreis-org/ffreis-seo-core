import html.parser, json, os, pathlib, re, sys, urllib.request
import xml.etree.ElementTree as ET

base = os.environ["SITE_URL"].rstrip("/")
extra = os.environ.get("EXTRA_URLS", "")
paths = ["/"] + [("/" + p.lstrip("/")) for p in extra.splitlines() if p.strip()]

def fetch(path):
    url = base + path
    try:
        req = urllib.request.Request(url, headers={"User-Agent": "SEO-check/1.0"})
        with urllib.request.urlopen(req, timeout=20) as r:
            return r.read().decode("utf-8", errors="replace")
    except Exception as e:
        return f"ERROR: {e}"

class Collector(html.parser.HTMLParser):
    def __init__(self):
        super().__init__()
        self.tags, self.title, self._t = {}, None, False
    def handle_starttag(self, tag, attrs):
        a = dict(attrs)
        if tag == "title": self._t = True
        elif tag == "meta":
            k = a.get("name", a.get("property", ""))
            if k: self.tags[k.lower()] = a.get("content", "")
        elif tag == "link":
            if a.get("rel") == "canonical": self.tags["canonical"] = a.get("href","")
            if a.get("rel") == "alternate" and a.get("hreflang"):
                self.tags.setdefault("hreflang", []).append(a["hreflang"])
    def handle_data(self, d):
        if self._t: self.title = (self.title or "") + d
    def handle_endtag(self, t):
        if t == "title": self._t = False

errors = []
print(f"SEO check: {base}")

for path in paths:
    html_text = fetch(path)
    if html_text.startswith("ERROR"):
        errors.append(f"{path}: fetch failed — {html_text}")
        continue

    c = Collector(); c.feed(html_text)

    lds = re.findall(r'<script[^>]*application/ld\+json[^>]*>(.*?)</script>',
                     html_text, re.DOTALL | re.IGNORECASE)
    for ld in lds:
        raw = ld.strip()
        if not raw:
            errors.append(f"{path}: empty JSON-LD block")
            continue
        try:
            obj = json.loads(raw)
            if "schema.org" not in str(obj.get("@context", "")):
                errors.append(f"{path}: JSON-LD missing schema.org @context")
            if "@type" not in obj:
                errors.append(f"{path}: JSON-LD missing @type")
        except json.JSONDecodeError as e:
            errors.append(f"{path}: invalid JSON-LD — {e}")

    if not (c.title or "").strip():
        errors.append(f"{path}: empty or missing <title>")
    if not c.tags.get("description"):
        errors.append(f"{path}: missing <meta name=description>")
    if not (c.tags.get("canonical","")).startswith("http"):
        errors.append(f"{path}: missing or relative canonical URL")
    if not c.tags.get("og:title"):
        errors.append(f"{path}: missing og:title")
    if not (c.tags.get("og:image","")).startswith("http"):
        errors.append(f"{path}: missing or relative og:image")

    langs = c.tags.get("hreflang", [])
    if langs and "x-default" not in langs:
        errors.append(f"{path}: hreflang set missing x-default")

    print(f"  {path}: {len(lds)} JSON-LD, langs={langs or '—'}, title={repr((c.title or '').strip()[:40])}")

try:
    req = urllib.request.Request(base + "/sitemap.xml",
                                 headers={"User-Agent": "SEO-check/1.0"})
    with urllib.request.urlopen(req, timeout=10) as r:
        tree = ET.fromstring(r.read())
    ns = {"sm": "http://www.sitemaps.org/schemas/sitemap/0.9"}
    locs = tree.findall(".//sm:loc", ns)
    print(f"  /sitemap.xml: {len(locs)} URLs")
    bad = [l.text for l in locs if l.text and not l.text.startswith("http")]
    if bad:
        errors.append(f"sitemap.xml: {len(bad)} non-absolute <loc> URLs")
except Exception as e:
    errors.append(f"sitemap.xml: {e}")

if errors:
    print("\nSEO failures:", file=sys.stderr)
    for e in errors:
        print(f"  {e}", file=sys.stderr)
    sys.exit(1)
print("SEO check: all passed")
