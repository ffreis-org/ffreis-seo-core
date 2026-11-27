# The real-dist corpus

Compiled output from the fleet's own websites, curated into one directory per
case. Each case is a miniature `dist/`: point either implementation at it with
the case's base URL and you get the same question CI asks.

Before this existed, every fixture in the repo was an HTML string written
inline in a Go test — which is fine for asserting that a rule fires, and
useless for asserting that a port of that rule behaves like the thing it
replaced. These pages were not written to make anything pass.

`MANIFEST.md` is the readable index: per case, the repositories and commits it
was built from, the compiler ref, the build flags, the shapes it covers and
every file with its size. `manifest.json` is the same thing for machines —
`pkg/seorules/python_differential_test.go` reads the base URLs from it.

## Rebuilding it

```bash
tools/corpus/regen.sh                      # every case
tools/corpus/regen.sh flemming-flat        # one case
```

Clones and build output go to a cache directory (`~/.cache-tier/...` when that
exists, otherwise `$TMPDIR`), never into this repo and never onto the projects
disk — the script refuses outright if the resolved cache path is under
`/media/ffreis/second`, which has filled to zero bytes more than once. Only
the curated fixtures land here.

The local checkouts under `/media/ffreis/second/projects/` are **not** touched:
the tool clones each repository fresh into its cache, because those checkouts
carry uncommitted work and a fixture built from a dirty tree has no commit to
cite.

## Why the files are smaller than real pages

A page out of this compiler is 50–80 KB, of which the inlined CSS, inlined JS
and body markup are 90% and are read by no check on either side. So
`tools/corpus/regen.sh` replaces three things with a byte-count marker: the
inner text of every `<style>`, the inner text of every `<script>` that is not
`application/ld+json`, and everything between `<body>` and `</body>`.
`<title>`, every `<meta>`, every `<link>` and every `ld+json` body survive
byte for byte.

That claim is checked rather than asserted. `tools/corpus/verify_reduction.py`
runs for every case and fails the build on either of two things:

- the five archived Python checkers producing different output on the original
  bytes and on the reduced bytes, over the identical file set — which is what
  catches anything the body contributed, since the Python collectors keep the
  *last* matching tag and so a body-level `<link rel=canonical>` does change
  their answer;
- a reduced file not being byte-identical to its original with the same
  reduction re-applied — which is what guarantees the Go side cannot move,
  since every check in `pkg/seorules` reads head elements only and `htmlscan`
  takes the *first* match.

One body is kept whole rather than elided wherever it carries a `<meta>`, a
`<link rel="canonical">`, a `<link rel="alternate">` or an `ld+json` block.
Inline SVG `<title>` elements are not on that list, deliberately; the reasoning
is at `READ_IN_BODY` in `tools/corpus/reduce.py`.

## The two cases that are not straight compiler output

Both are labelled in the manifest and both exist because a shape the
differential has to cover has no real producer:

- **`jsonld-array-derived`** — flemming's real home page with its real
  `ld+json` blocks collapsed into one JSON array. **No site in this fleet
  emits the array form**; every page declares each entity in its own
  `<script>`. Without this case the array half of the first documented
  divergence has no fixture at all.
- **`flemming-wrong-base`** — the same bytes as `flemming-flat`, audited
  against `https://flemming.com.br` instead of `https://www.flemming.com.br`.
  It is the only case that exercises the off-site canonical and off-site
  `<loc>` paths, because every correctly built site in the corpus agrees with
  its own base URL. Both spellings of that host are live in the fleet, so the
  mistake is a realistic one.

`knowalchemy-graph` is real compiled output but is **not** one of the four
sites `website-quality-seo.yml` gates. It is here because it is the only page
in the fleet whose compiled output uses the `@graph` form, which is the other
half of that same documented divergence.

## What CI does differently from this corpus

Worth knowing before treating a corpus case as "what the gate sees", and worth
fixing upstream independently of this library:

1. **Production is built with `-clean-urls` and the SEO gate is not.**
   `ffreis-website-deployer`'s `deploy.yml` passes `-clean-urls`
   unconditionally, so every live page is `<name>/index.html`.
   `website-quality-seo.yml` passes no such flag, so the gate judges
   `<name>.html`. Every accessibility, link, markup and SEO gate in the fleet
   is therefore grading a differently-shaped artefact than the one that ships.
   `ffreis-flat` is the gate's shape and `ffreis-deployed-clean` is
   production's; they do not produce the same findings.

2. **The gate builds one language at a time; production serves all of them
   under prefixes.** Each deployment is a separate build published under
   `en/`, `pt/`, `jp/`. The SEO gate builds a single language into the dist
   root, so every `hreflang` and `canonical` URL in the output carries a
   language prefix the dist does not contain. That is not a site defect, but
   it is why the Python's hreflang step silently resolves nothing on
   `ffreis-flat`.

3. **`shared-js-repo` exists as a workflow input and none of the four gated
   sites passes it, and two of them have not run an SEO check in weeks as a
   result.** `ffreis-website` and `flemming-website` reference
   `js/ffreis-ask.js` and `js/ffreis-web-forms.js` from
   `FelipeFuhr/ffreis-web-forms`; without them the compiler fails
   `validate-assets` with `missing local asset reference` before emitting a
   page. That is not a prediction — on both repositories the latest
   `Quality / SEO` run fails at **Inject data and build**, with all five
   Python steps reported as skipped
   (`FelipeFuhr/ffreis-website` run `40532953524`, scheduled, failing since
   2026-10-26; `FelipeFuhr/flemming-website` run `45242951785`,
   2026-11-23). `petlook-website` and `casaboa-website` need no shared
   scripts and are green.

   This corpus therefore injects the scripts each site actually needs (see
   `shared_js_files` in the manifest), because the alternative was no fixtures
   from either site. `flemming-website` needs only `ffreis-ask.js`; copying
   both fails the build the other way, on `unused local js asset`.

4. **Three of the four sites pin a workflow revision that has no
   `compiler-ref` input.** `ffreis-website` and `petlook-website` pin
   `4e3362c0`, `casaboa-website` pins `94dce2d4`, and `flemming-website` pins
   `d22ff128`; the `compiler-ref` input with its `v1.1.2` default only exists
   on `origin/main`. At those pins the compiler checkout takes the repository's
   default branch instead. This corpus builds with `v1.1.2`, which is what the
   workflow on `main` would use.

5. **`posts-dir` is not passed either.** The input's own description says a
   site whose templates link to a posts-driven section dies in link validation
   without it. `ffreis-website` has a posts source in its inventory entry and
   its `quality-seo.yml` does not pass `posts-dir`; it happens to build anyway
   at this commit, so the corpus does not pass it.
