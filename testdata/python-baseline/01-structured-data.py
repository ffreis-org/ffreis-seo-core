import json, os, pathlib, re, sys
dist = pathlib.Path(os.environ["DIST_PATH"])
errors = []
count = 0
for f in sorted(dist.rglob("*.html")):
    html = f.read_text(encoding="utf-8", errors="replace")
    for m in re.finditer(
        r'<script[^>]*type=["\']application/ld\+json["\'][^>]*>(.*?)</script>',
        html, re.DOTALL | re.IGNORECASE
    ):
        count += 1
        raw = m.group(1).strip()
        try:
            obj = json.loads(raw)
        except json.JSONDecodeError as e:
            errors.append(f"{f.name}: invalid JSON-LD: {e}")
            continue
        if "schema.org" not in str(obj.get("@context", "")):
            errors.append(f"{f.name}: JSON-LD @context missing schema.org")
        if "@type" not in obj:
            errors.append(f"{f.name}: JSON-LD missing @type")
if errors:
    print("\n".join(errors), file=sys.stderr)
    sys.exit(1)
print(f"structured-data: OK ({count} blocks across {len(list(dist.rglob('*.html')))} pages)")
