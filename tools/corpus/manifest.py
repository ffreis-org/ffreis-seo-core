#!/usr/bin/env python3
"""The corpus's single source of truth for provenance, and its writer.

Every case's base URL, source repositories and build recipe notes live in
CASES below, and three consumers read them from here rather than keeping their
own copy:

  * tools/corpus/regen.sh asks for a base URL with --base-url <case>
  * testdata/corpus/manifest.json is generated from this table plus the
    commit each clone is parked on
  * pkg/seorules/python_differential_test.go reads manifest.json

A base URL that drifted between the build and the test would silently turn
every canonical finding into noise, which is why there is one copy of it.
"""
import argparse
import json
import pathlib
import subprocess
import sys

# ── the cases ────────────────────────────────────────────────────────────────
#
# "shapes" names what each case is in the corpus *for*. A fixture nobody can
# say the purpose of is a fixture nobody will maintain.

CASES = {
    "ffreis-flat": {
        "base_url": "https://ffreis.com",
        "gated_by_seo_workflow": True,
        "lang": "en",
        "build_flags": [],
        "layout": "flat .html pages at the dist root (no -clean-urls)",
        "sources": {
            "website": "ffreis-website",
            "data": "ffreis-website-data",
            "shared_js": "shared-js",
        },
        "shared_js_files": ["ffreis-ask.js", "ffreis-web-forms.js"],
        "shapes": [
            "home page",
            "JSON-LD as three separate single-object blocks (Person, WebSite, WebPage)",
            "hreflang alternates in a multi-language site built one language at a time",
            "absolute canonical carrying a language prefix the dist does not contain",
            "sitemap.xml",
            "robots.txt",
            "DEFECTIVE: 404.html has no canonical, no meta description, no og:description",
            "DEFECTIVE: post.html has none of those and no og:image either",
        ],
    },
    "ffreis-deployed-clean": {
        "base_url": "https://ffreis.com",
        "gated_by_seo_workflow": False,
        "lang": "en+pt",
        "build_flags": ["-clean-urls"],
        "layout": "two -clean-urls builds merged under the en/ and pt/ prefixes "
                  "CloudFront serves them from",
        "sources": {
            "website": "ffreis-website",
            "data": "ffreis-website-data",
            "shared_js": "shared-js",
        },
        "shared_js_files": ["ffreis-ask.js", "ffreis-web-forms.js"],
        "shapes": [
            "clean-URL pages (`<name>/index.html`)",
            "a real multi-language tree, both halves present",
            "hreflang alternates that resolve to pages that are actually in the corpus",
            "the shape ffreis-website-deployer ships, which is NOT the shape the "
            "SEO workflow gates",
        ],
        "note": "This is the case the second documented divergence turns on: the "
                "Python resolves these hreflang pairs and the Go does not.",
    },
    "flemming-flat": {
        "base_url": "https://www.flemming.com.br",
        "gated_by_seo_workflow": True,
        "lang": "pt",
        "build_flags": [],
        "layout": "flat .html pages at the dist root (no -clean-urls)",
        "sources": {
            "website": "flemming-website",
            "data": "flemming-data",
            "shared_js": "shared-js",
        },
        "shared_js_files": ["ffreis-ask.js"],
        "shapes": [
            "five single-object JSON-LD blocks on one page "
            "(Organization, WebSite, WebPage, BreadcrumbList, Course)",
            "a clean page with every required meta present",
            "sitemap.xml with 17 URLs",
            "robots.txt",
        ],
    },
    "flemming-wrong-base": {
        "base_url": "https://flemming.com.br",
        "gated_by_seo_workflow": False,
        "lang": "pt",
        "build_flags": [],
        "layout": "the flemming-flat files, audited against the apex host "
                  "instead of the www host",
        "copy_of": "flemming-flat",
        "sources": {
            "website": "flemming-website",
            "data": "flemming-data",
            "shared_js": "shared-js",
        },
        "shared_js_files": ["ffreis-ask.js"],
        "shapes": [
            "every canonical points outside the base URL — the off-site "
            "canonical case, which no correctly configured site produces",
            "every sitemap `<loc>` points outside the base URL",
            "every hreflang alternate is off-site, which is a legitimate "
            "choice and must stay silent on both sides",
        ],
        "note": "Same bytes as flemming-flat, different base URL. Both "
                "spellings of this host are live in the fleet — the SEO "
                "workflow passes `https://www.flemming.com.br` while the "
                "site's inventory entry gives its event collector as "
                "`https://flemming.com.br` — so a one-character base-url "
                "mistake is a realistic misconfiguration rather than an "
                "invented one. It is the only case that exercises the "
                "off-site families at all: every correctly built site in the "
                "corpus agrees with its own base URL.",
    },
    "petlook-flat": {
        "base_url": "https://petlook.app",
        "gated_by_seo_workflow": True,
        "lang": "pt",
        "build_flags": [],
        "layout": "flat .html pages at the dist root (no -clean-urls)",
        "sources": {
            "website": "petlook-website",
            "data": "petlook-data",
        },
        "shared_js_files": [],
        "shapes": [
            "a three-language site (pt/en/jp) built one language at a time",
            "JSON-LD WebApplication / AboutPage / ContactPage types",
            "a page carrying two WebPage blocks",
            "NO sitemap.xml — the Python's sitemap step exits 0 on stderr, which "
            "is the shape a skip takes in that implementation",
        ],
    },
    "casaboa-flat": {
        "base_url": "https://casaboa.ffreis.com",
        "gated_by_seo_workflow": True,
        "lang": "",
        "build_flags": ["-allow-blanket-robots-disallow"],
        "layout": "flat, single page, flat (non-locale) data repo",
        "sources": {
            "website": "casaboa-website",
            "data": "casaboa-data",
        },
        "shared_js_files": [],
        "shapes": [
            "a single-language site with no hreflang at all — the applicability "
            "case both implementations are meant to stay silent on",
            "robots.txt with a deliberate blanket Disallow: / (dev-only site)",
            "one single-object JSON-LD block",
            "no sitemap.xml",
        ],
    },
    "knowalchemy-graph": {
        "base_url": "https://knowalchemy.com",
        "gated_by_seo_workflow": False,
        "lang": "",
        "build_flags": [],
        "layout": "flat, single page, site data in the website repo",
        "sources": {
            "website": "knowalchemy-website",
            "shared_js": "shared-js",
        },
        "shared_js_files": ["ffreis-ask.js"],
        "shapes": [
            "JSON-LD in @graph form (Organization + WebApplication + FAQPage) — "
            "the only real @graph in the fleet's compiled output",
            "sitemap.xml with one URL",
            "robots.txt",
        ],
        "note": "Not gated by website-quality-seo.yml. It is in the corpus "
                "because the @graph form is half of the first documented "
                "divergence and no gated site produces one.",
    },
    "jsonld-array-derived": {
        "base_url": "https://www.flemming.com.br",
        "gated_by_seo_workflow": False,
        "lang": "pt",
        "build_flags": [],
        "layout": "derived from flemming-flat/index.html",
        "derived_from": "flemming-flat/index.html",
        "derived_by": "tools/corpus/derive_array.py",
        "sources": {},
        "shared_js_files": [],
        "shapes": [
            "JSON-LD in array form — every entity in one block",
        ],
        "note": "DERIVED, not compiled. No site in this fleet emits the array "
                "form; the JSON inside is the compiler's, only the nesting is "
                "ours. Without it the array half of the first documented "
                "divergence has no fixture.",
    },
}


def head_sha(src: pathlib.Path, name: str) -> str:
    gitdir = src / name / ".git"
    if not gitdir.exists():
        return "unknown (clone absent)"
    out = subprocess.run(
        ["git", "--git-dir", str(gitdir), "rev-parse", "HEAD"],
        capture_output=True, text=True, check=True,
    )
    return out.stdout.strip()


def remote_url(src: pathlib.Path, name: str) -> str:
    gitdir = src / name / ".git"
    if not gitdir.exists():
        return ""
    out = subprocess.run(
        ["git", "--git-dir", str(gitdir), "remote", "get-url", "origin"],
        capture_output=True, text=True,
    )
    return out.stdout.strip()


def build(corpus: pathlib.Path, src: pathlib.Path, compiler_ref: str,
          compiler_sha: str) -> dict:
    cases = {}
    for name, spec in CASES.items():
        case_dir = corpus / name
        if not case_dir.is_dir():
            continue
        files = []
        for path in sorted(case_dir.rglob("*")):
            if not path.is_file():
                continue
            files.append({
                "path": str(path.relative_to(case_dir)),
                "bytes": path.stat().st_size,
            })
        sources = {}
        for role, clone in spec.get("sources", {}).items():
            sources[role] = {
                "repo": remote_url(src, clone),
                "commit": head_sha(src, clone),
            }
        entry = {
            "base_url": spec["base_url"],
            "gated_by_seo_workflow": spec["gated_by_seo_workflow"],
            "data_lang": spec["lang"],
            "layout": spec["layout"],
            "build_flags": spec["build_flags"],
            "shared_js_files": spec["shared_js_files"],
            "sources": sources,
            "shapes": spec["shapes"],
            "files": files,
        }
        for optional in ("note", "derived_from", "derived_by", "copy_of"):
            if optional in spec:
                entry[optional] = spec[optional]
        cases[name] = entry
    return {
        "generated_by": "tools/corpus/regen.sh",
        "compiler": {
            "repo": remote_url(src, "compiler"),
            "ref": compiler_ref,
            "commit": compiler_sha,
        },
        "cases": cases,
    }


def write_markdown(manifest: dict, path: pathlib.Path) -> None:
    header = [
        "# Corpus manifest",
        "",
        "Generated by `tools/corpus/regen.sh`. Do not edit by hand — rerun the tool.",
        "",
        f"Compiler: `{manifest['compiler']['repo']}` @ `{manifest['compiler']['ref']}` "
        f"(`{manifest['compiler']['commit']}`)",
        "",
    ]
    lines = []
    total = 0
    for name, case in manifest["cases"].items():
        lines += [f"## `{name}`", ""]
        lines += [f"- Base URL: `{case['base_url']}`"]
        lines += [f"- Gated by `website-quality-seo.yml`: "
                  f"{'yes' if case['gated_by_seo_workflow'] else 'no'}"]
        lines += [f"- Layout: {case['layout']}"]
        if case["build_flags"]:
            lines += [f"- Build flags: `{' '.join(case['build_flags'])}`"]
        if case["data_lang"]:
            lines += [f"- Data language: `{case['data_lang']}`"]
        if case["shared_js_files"]:
            lines += [f"- Shared JS injected: `{' '.join(case['shared_js_files'])}`"]
        if case.get("derived_from"):
            lines += [f"- Derived from: `{case['derived_from']}` "
                      f"via `{case['derived_by']}`"]
        if case.get("copy_of"):
            lines += [f"- Same bytes as: `{case['copy_of']}`"]
        for role, srcinfo in case["sources"].items():
            lines += [f"- Source ({role}): `{srcinfo['repo']}` @ `{srcinfo['commit']}`"]
        if case.get("note"):
            lines += ["", f"> {case['note']}"]
        lines += ["", "Shapes this case covers:", ""]
        lines += [f"- {s}" for s in case["shapes"]]
        lines += ["", "| file | bytes |", "| --- | --- |"]
        for f in case["files"]:
            total += 1
            lines += [f"| `{f['path']}` | {f['bytes']} |"]
        lines += [""]
    header += [f"{len(manifest['cases'])} cases, {total} files.", ""]
    body = header + lines
    while body and body[-1] == "":
        body.pop()
    path.write_text("\n".join(body) + "\n", encoding="utf-8")


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--base-url", metavar="CASE",
                    help="print one case's base URL and exit")
    ap.add_argument("--corpus")
    ap.add_argument("--src")
    ap.add_argument("--compiler-ref", default="")
    ap.add_argument("--compiler-sha", default="")
    args = ap.parse_args()

    if args.base_url:
        if args.base_url not in CASES:
            print(f"unknown case {args.base_url!r}", file=sys.stderr)
            sys.exit(1)
        print(CASES[args.base_url]["base_url"])
        return

    corpus = pathlib.Path(args.corpus)
    manifest = build(corpus, pathlib.Path(args.src),
                     args.compiler_ref, args.compiler_sha)
    (corpus / "manifest.json").write_text(
        json.dumps(manifest, indent=2, ensure_ascii=False) + "\n", encoding="utf-8")
    write_markdown(manifest, corpus / "MANIFEST.md")


if __name__ == "__main__":
    main()
