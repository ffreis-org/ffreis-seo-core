# The Python baseline, archived

`pkg/seorules` is a port of five Python checkers that live as
`python3 - <<'PYEOF'` heredocs inside a reusable GitHub Actions workflow, plus
a sixth, condensed copy of the same checks in a second workflow. They are
being deleted upstream and replaced by `seo check`. **These files are the
archive**: once the heredocs are gone, the behaviour this library claims to be
equivalent to is unrecoverable from anything but history.

They are byte-for-byte the heredoc bodies, dedented by the heredoc's own
indentation and otherwise unedited. Each one already reads `DIST_PATH` (and
`BASE_URL` where it needs one) from the environment, prints findings to stderr
and exits non-zero, exactly as the workflow runs it — so it runs as-is:

```bash
DIST_PATH=testdata/corpus/ffreis-flat BASE_URL=https://ffreis.com \
  python3 testdata/python-baseline/02-meta-completeness.py
```

## Source

| archive file | source file | step | body lines |
| --- | --- | --- | --- |
| `01-structured-data.py` | `.github/workflows/website-quality-seo.yml` | Validate structured data (JSON-LD) | 310–334 |
| `02-meta-completeness.py` | `.github/workflows/website-quality-seo.yml` | Validate HTML meta completeness | 343–384 |
| `03-hreflang-graph.py` | `.github/workflows/website-quality-seo.yml` | Validate hreflang structure and reciprocal graph | 394–475 |
| `04-canonical.py` | `.github/workflows/website-quality-seo.yml` | Validate canonical URLs | 485–513 |
| `05-sitemap.py` | `.github/workflows/website-quality-seo.yml` | Validate sitemap XML | 523–555 |
| `06-live-seo-structural.py` | `.github/workflows/website-quality-live.yml` | SEO structural check | 279–377 |

Repository: `ffreis-org/ffreis-workflows-website`
Commit: `973b0e62e35e547cde5bc56ea84d6ab93cafb020`
(`main` as of 2026-11-27, "feat(quality): add shared-js-files so a site can
take only what it loads (#33)")

Per-file byte counts and SHA-256s, and the SHA-256 of each whole workflow file
they came out of, are in `SOURCE.json`. Line numbers are the body only, i.e.
between the `python3 - <<'PYEOF'` line and the `PYEOF` line.

The local checkout of `ffreis-workflows-website` under
`/media/ffreis/second/projects/devops/` was stale when this archive was made —
parked on a deleted branch and missing the commits the four gated sites pin —
so the archive was taken from `origin/main` through the GitHub API, not from
disk.

## Re-verifying it

While the heredocs still exist upstream:

```bash
tools/python-baseline/extract.py --verify --ref 973b0e62e35e547cde5bc56ea84d6ab93cafb020
```

That fetches the workflows and diffs them against these files, exiting
non-zero on any difference. When the heredocs are deleted the fetch finds
nothing and `--verify` fails loudly rather than passing against an empty
result — an archive that validates against nothing is not an archive.

## The sixth copy

`06-live-seo-structural.py` is the duplicate in `website-quality-live.yml`.
It is **not** run by the differential, because it fetches pages over HTTP from
a live site rather than reading a built directory, and a test that needs the
internet to tell you whether a port is correct is a test that will be skipped.

It is archived anyway, and worth reading, because it independently confirms
the first documented divergence: it too calls `obj.get("@context")` on the
parsed value of each `ld+json` block, so the array form raises
`AttributeError` there as well. Two copies of the same defect is the reason
the fleet wanted one library.

## What these scripts do *not* cover

They are the whole SEO gate, but not the whole of `pkg/seorules`. In
particular there is no Python equivalent of the "social preview asset"
distinction: `02-meta-completeness.py` treats a missing `og:image` as a defect
in the same list as a missing `<title>`, while the Go splits an *absent*
preview image (a decision the site owner makes) from a *relative* one (a
broken implementation of a decision already taken). The differential maps both
Go checks onto the one Python finding so the comparison is still total; see
the normalisation table in `pkg/seorules/python_differential_test.go`.
