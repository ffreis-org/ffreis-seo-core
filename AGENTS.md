# Agent Context

**This repo:** `ffreis-seo-core` — the fleet's single Go library for SEO and
structural site checks, plus the declared criteria that turn findings into a
scored report. Consumed by `ffreis-website-compiler` (the CI gate),
`ffreis-workflows-website` (the reusable workflow), and the SEO audit product.

Read `README.md` first: it records what was lifted from where, the two defects
the Python port fixed, and why there are two rule corpora.

## The invariant this repo exists to hold

A check and the number published from it must not drift apart. Four guards,
all in `pkg/advisor`, and none is optional:

1. `Registry.Validate` — internal soundness, including that an `Opportunity`
   hedges and promises nothing.
2. `Registry.ValidateAgainstChecks` — every check scores something, every
   criterion is fed by a check that exists. **Run from a test with the live
   check names.** Adding a check to `pkg/seorules` must fail the build until it
   is either scored or explicitly declared unscored.
3. `seorules.Assessed` — applicability is reported beside the checks, never
   inferred from an empty finding list. A criterion nothing exercised leaves
   the denominator; it does not earn full marks.
4. Bands cover 0..1 in order.

Bump `advisor.DefaultVersion` in the same commit as any edit to a weight, a
band, or a piece of reader-facing copy.

## Things that must not be "simplified" away

- **`FreeReport` is a separate type, not a flag on `Report`.** The paid fields
  must be structurally absent. Do not add `Fix`, `AskPrompt` or `Examples` to
  `FreeHeadline`.
- **`Discretionary` criteria carry weight 0 and `Validate` enforces it.** A
  matter of taste that moves the score is how a report earns the reaction that
  it does not understand the business.
- **`seorules.Suite` refuses to build without a base URL.** Degrading the
  canonical check to "looks like a URL" under the same name would pass a page
  canonicalised to a staging host — the most consequential canonical defect
  there is.
- **`loader.FromZip` never extracts to disk**, and enforces size on bytes read
  rather than on the zip header's claim.
- **One tokenizer.** `pkg/htmlscan` is the only HTML parse in this module. A
  second way to read a meta tag is the duplication this library exists to
  prevent. It deliberately avoids `golang.org/x/net/html` — see the file
  header for why, inherited from the compiler.

## The score is a declared metric

`metrics/metrics.json` is the registry; `pkg/advisor` is its renderer. The Go
side is a **projection** of the JSON, not a second copy — `make validate-metrics`
gates the file and `pkg/advisor/registry_projection_test.go` gates the link:
change `Default().MinSample` without changing `min_sample` and the build fails.
Both directions of the coverage list are asserted, and every mapped scenario is
checked against `go test -list` rather than a grep.

`population` is `artifact-census` on all four metrics — these numbers describe
submitted pages, not people. That value is **not yet on `main`** upstream; it is
ffreis-platform-standards PR #115, and `metrics/SOURCE_COMMIT` records the branch
pin. Re-vendor from `origin/main` once it merges.

`docs/SCORING-BAR.md` holds the pre-registered bar for whether the scoring is any
good — five falsifiable conditions, written before measuring, none yet evaluated.
Record results there, failures included, rather than in a commit message.

## Consumer rewiring status

- [ ] `ffreis-website-compiler` imports `pkg/conventions` pinned and deletes
      `internal/{outputcheck,conventions,linkcheck,sitemap}`. Its public API is
      unchanged, so this should verify as a no-op on its test suite.
- [ ] `ffreis-workflows-website/.github/workflows/website-quality-seo.yml`
      replaces its five Python heredocs with `seo check`.
- [ ] `website-quality-live.yml` drops its duplicate copy.
- [ ] The `TODO(consolidation)` in `pkg/seorules` — re-express the overlapping
      conventions rules as adapters over the audit checks, *after* the compiler
      is on this module.
- [x] `pkg/sitemap` coverage: 69% → 94%. `cmd/seo`: 0% → 89%.
- [ ] `pkg/sitemap`'s YAML parser rejects a list marker alone on its line
      (`-` or `- `), because `parseLine` trims before testing the `"- "`
      prefix, and the resulting error names the *following* line. Fix it
      **after** the compiler is on this module, so the lift stays verifiable
      as a no-op. `startNewURLItem`'s `itemKV == ""` branch is dead code for
      the same reason and goes with it. Pinned by
      `TestLoadConfigRejectsAListMarkerAloneOnItsLine`.

## Development

Fleet standards: hooks and CI consumed from `ffreis-platform-standards` /
`ffreis-workflows-go` by pinned reference. `make setup` installs hooks,
`make ci` runs the local gate. Go module path is
`github.com/ffreis-org/ffreis-seo-core`; the repo is public because
`ffreis-website-compiler` is public and imports it.
