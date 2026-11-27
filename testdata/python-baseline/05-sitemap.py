import os, pathlib, sys, xml.etree.ElementTree as ET

dist = pathlib.Path(os.environ["DIST_PATH"])
base_url = os.environ["BASE_URL"].rstrip("/")
sitemap = dist / "sitemap.xml"
errors = []

if not sitemap.exists():
    print("sitemap: no sitemap.xml found — skipping", file=sys.stderr)
    sys.exit(0)

try:
    tree = ET.parse(sitemap)
except ET.ParseError as e:
    print(f"sitemap: invalid XML: {e}", file=sys.stderr)
    sys.exit(1)

ns = {"sm": "http://www.sitemaps.org/schemas/sitemap/0.9"}
urls = tree.findall(".//sm:loc", ns)
if not urls:
    errors.append("sitemap: no <loc> elements found")

for loc in urls:
    href = (loc.text or "").strip()
    if not href.startswith("http"):
        errors.append(f"sitemap: non-absolute <loc>: {href!r}")
    elif not href.startswith(base_url):
        errors.append(f"sitemap: <loc> {href!r} does not start with base URL {base_url!r}")

if errors:
    print("\n".join(errors), file=sys.stderr)
    sys.exit(1)
print(f"sitemap: OK ({len(urls)} URLs)")
