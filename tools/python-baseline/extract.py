#!/usr/bin/env python3
"""Extract (or verify) the archived Python checkers from their source workflow.

The five checkers that `pkg/seorules` ports live as `python3 - <<'PYEOF'`
heredocs inside ffreis-workflows-website's website-quality-seo.yml, plus a
sixth, condensed copy in website-quality-live.yml. They are about to be
deleted upstream and replaced by `seo check`. Once they are gone the baseline
this library is supposed to be equivalent to is unrecoverable, so
testdata/python-baseline/ is the archive.

This tool is how the archive was produced and how it can be re-checked while
the heredocs still exist:

    tools/python-baseline/extract.py --verify            # fetch + diff
    tools/python-baseline/extract.py --write             # fetch + overwrite
    tools/python-baseline/extract.py --from-file x.yml   # use a local copy

--verify exits non-zero on any difference, which is the only way the claim
"this is the upstream baseline, verbatim" stays true. After the heredocs are
deleted upstream the fetch will fail and --verify will say so rather than
silently pass: an archive that validates against nothing is not an archive.

The extraction is mechanical: find each heredoc, dedent it by the heredoc's
own indentation, write it out. No edits. Each script already reads DIST_PATH
and BASE_URL from the environment and exits non-zero on findings, exactly as
the workflow runs it, so the archived file is runnable as-is.
"""
import argparse
import difflib
import hashlib
import json
import pathlib
import re
import subprocess
import sys

REPO = "ffreis-org/ffreis-workflows-website"

# step name -> (workflow file, archive filename)
WANTED = {
    "Validate structured data (JSON-LD)":
        ("website-quality-seo.yml", "01-structured-data.py"),
    "Validate HTML meta completeness":
        ("website-quality-seo.yml", "02-meta-completeness.py"),
    "Validate hreflang structure and reciprocal graph":
        ("website-quality-seo.yml", "03-hreflang-graph.py"),
    "Validate canonical URLs":
        ("website-quality-seo.yml", "04-canonical.py"),
    "Validate sitemap XML":
        ("website-quality-seo.yml", "05-sitemap.py"),
    "SEO structural check":
        ("website-quality-live.yml", "06-live-seo-structural.py"),
}

OPEN = re.compile(r"^(\s*)python3 - <<'PYEOF'\s*$")
NAME = re.compile(r"^\s*- name:\s*(.+?)\s*$")


def heredocs(text: str):
    """Yield (step name, first body line, last body line, dedented body)."""
    lines = text.split("\n")
    i = 0
    while i < len(lines):
        m = OPEN.match(lines[i])
        if not m:
            i += 1
            continue
        indent = m.group(1)
        name = ""
        for j in range(i, -1, -1):
            n = NAME.match(lines[j])
            if n:
                name = n.group(1)
                break
        start = i + 1
        end = start
        while end < len(lines) and lines[end].strip() != "PYEOF":
            end += 1
        body = []
        for ln in lines[start:end]:
            if ln.startswith(indent):
                body.append(ln[len(indent):])
            elif ln.strip() == "":
                body.append("")
            else:
                raise SystemExit(
                    f"line {start + 1}: body line is not indented by "
                    f"{len(indent)} spaces: {ln!r}"
                )
        yield name, start + 1, end, "\n".join(body) + "\n"
        i = end + 1


def gh_json(path: str):
    out = subprocess.run(["gh", "api", path], capture_output=True, text=True)
    if out.returncode != 0:
        raise SystemExit(f"gh api {path} failed: {out.stderr.strip()}")
    return json.loads(out.stdout)


def fetch(ref: str, workflow: str) -> str:
    import base64
    blob = gh_json(
        f"repos/{REPO}/contents/.github/workflows/{workflow}?ref={ref}")
    return base64.b64decode(blob["content"]).decode("utf-8")


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--ref", default="main",
                    help="ref or SHA in ffreis-workflows-website")
    ap.add_argument("--from-file", action="append", default=[],
                    help="read a workflow from a local path instead of GitHub")
    mode = ap.add_mutually_exclusive_group(required=True)
    mode.add_argument("--verify", action="store_true")
    mode.add_argument("--write", action="store_true")
    args = ap.parse_args()

    archive = pathlib.Path(__file__).resolve().parents[2] / "testdata" / "python-baseline"
    archive.mkdir(parents=True, exist_ok=True)

    local = {pathlib.Path(p).name: pathlib.Path(p).read_text(encoding="utf-8")
             for p in args.from_file}

    sources = {}
    for workflow in sorted({wf for wf, _ in WANTED.values()}):
        sources[workflow] = local.get(workflow) or fetch(args.ref, workflow)

    provenance = {"repo": REPO, "ref": args.ref, "workflows": {}}
    diffs = []
    found = set()

    for workflow, text in sources.items():
        provenance["workflows"][workflow] = {
            "sha256": hashlib.sha256(text.encode("utf-8")).hexdigest(),
            "scripts": {},
        }
        for name, lo, hi, body in heredocs(text):
            if name not in WANTED:
                continue
            wf, filename = WANTED[name]
            if wf != workflow:
                continue
            found.add(filename)
            provenance["workflows"][workflow]["scripts"][filename] = {
                "step": name,
                "body_lines": f"{lo}-{hi}",
                "bytes": len(body.encode("utf-8")),
                "sha256": hashlib.sha256(body.encode("utf-8")).hexdigest(),
            }
            target = archive / filename
            if args.write:
                target.write_text(body, encoding="utf-8")
            else:
                have = target.read_text(encoding="utf-8") if target.exists() else ""
                if have != body:
                    diffs.append("".join(difflib.unified_diff(
                        have.splitlines(keepends=True),
                        body.splitlines(keepends=True),
                        fromfile=f"archive/{filename}",
                        tofile=f"{workflow}:{lo}-{hi}",
                    )))

    missing = set(f for _, f in WANTED.values()) - found
    if missing:
        print("heredocs not found upstream (deleted?): "
              + ", ".join(sorted(missing)), file=sys.stderr)
        sys.exit(1)

    if args.write:
        (archive / "SOURCE.json").write_text(
            json.dumps(provenance, indent=2) + "\n", encoding="utf-8")
        print(f"wrote {len(found)} scripts + SOURCE.json to {archive}")
        return

    if diffs:
        for d in diffs:
            sys.stderr.write(d)
        print("archive differs from upstream", file=sys.stderr)
        sys.exit(1)
    print(f"archive matches {REPO}@{args.ref} ({len(found)} scripts)")


if __name__ == "__main__":
    main()
