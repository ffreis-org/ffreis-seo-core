# Agent Context

**This repo:** `ffreis-seo-core` — the fleet's single Go library for SEO and
structural site checks, plus the public policy that decides which of them fails
a build. Consumed by `ffreis-website-compiler` (the CI gate),
`ffreis-workflows-website` (the reusable workflow), and the SEO audit product.

Read `README.md` first: it records what was lifted from where, how that lift
then **drifted** and how to detect the next one, the two defects the Python port
fixed, why there are two rule corpora, and the three contracts that cross the
repo boundary.

## The split

The scoring half of this module — `pkg/advisor`, `metrics/` and
`docs/SCORING-BAR.md` — was **split out at commit `3dae8ae`** into the private
`ffreis-org/ffreis-seo-advisor`. That commit is the provenance for anything you
need from it: the criteria registry, the weights and their reasoning, the bands,
`FreeReport`, `Disclaimer`, the metric registry and the pre-registered scoring
bar are all in this repo's history there, and nowhere in its tree.

The split was originally motivated by a planned visibility flip: a public
compiler cannot import a private module, so the engine would go public and the
criteria would not. **That flip was decided against on 2026-11-27 — this repo
stays private.** The split was kept anyway, because its value never depended on
the flip: the criteria are the product, and a gate that decides builds has no
business importing them. See `pkg/gate`.

The consequence is that `ffreis-org/ffreis-website-compiler` (public, and
transferred to that owner — not `FelipeFuhr`, as earlier revisions of this file
said) still cannot consume this module. Resolving that is a decision about the
*compiler's* visibility, not this repo's, and it is not taken here.

**This repo must never regrow a score, a weight, a band, a tier split, or
reader-facing report copy.** Not as a convenience for a consumer, not "just the
numbers so the CLI can print something useful", not behind a flag. The engine
reports what it measured and whether each finding blocks; everything downstream
of that is the advisor's. A test in `cmd/seo` asserts that no remedy prose
appears on any output path, and `seo report` and `seo criteria` are asserted to
stay gone.

## The lifted packages: this repo is upstream now

`pkg/outputcheck`, `pkg/conventions`, `pkg/linkcheck` and `pkg/sitemap` were
lifted verbatim out of `ffreis-website-compiler/internal/`. The standing rule,
and it is not negotiable:

> **A change to any of those four packages lands HERE first, and the compiler
> consumes it by pinned tag.** Never the other direction, never both.

This is written down because the other direction already happened. The compiler
kept developing after the lift and nothing required its changes to come here, so
for five weeks this library was *behind its own source*: `pkg/linkcheck` had
lost a whole parameter (compiler PR #167), `pkg/conventions` a whole rule
(#165) — which made a compiler built against this library fail outright on
`knowalchemy-website` — and `no-html-extension-urls` still carried remediation
advice the compiler had reverted (#159) because following it publishes an
indexing leak. All three are closed; the point is that none of them had to
happen, and a second repo holding the authoritative copy is how they did.

A fix "just in the compiler because that is where it was noticed" forks these
packages again. Port it here, cite the compiler PR, then tag.

### Verifying it — and why the obvious checks do not

Run `hack/verify-compiler-parity.sh` before tagging a release the compiler will
pin, and after porting anything into these four packages
(`--update-baseline` in the same change). Do **not** substitute either of the
checks that look equivalent, because both are vacuous:

- **This repo's own suite proves nothing** about drift. Its tests for these
  packages are the lifted ones; they test the lifted behaviour and are
  satisfied by it.
- **The compiler's suite after adoption proves nothing either.** Every test for
  these packages lives *inside* the package, so deleting `internal/conventions`
  deletes exactly the tests that could have failed. A measured four-package
  swap went 914 test results → 723 with **zero failures**, which any library at
  all would have produced. Do not report that shape of result as evidence.

The harness runs the inverse check — the compiler's own unchanged `_test.go`
files, import line rewritten and nothing else, compiled and run against `pkg/`
— plus an upstream-change ledger in `hack/compiler-parity-baseline.txt` for
drift no test would catch. `#159` is why the ledger exists: it changed no API
and broke no test, because no test asserted on a remediation string.

**Remediation prose is behaviour.** It is the only part of a finding a human
acts on, and it is the part a green suite cannot see. A rule whose advice has a
known-wrong version gets a test pinning the text, as
`pkg/conventions/remediation_test.go` now does for `no-html-extension-urls` —
from both sides, asserting the corrected sentence is present *and* the reverted
one absent, since the two can coexist in one paragraph.

It is not in `make ci`: it needs network and `gh` auth. That is a deliberate
tradeoff, not an oversight — it means the check has to be run, so run it.

## The invariant this repo exists to hold

A check and the verdict published from it must not drift apart. Three guards,
and none is optional:

1. `gate.Policy.ValidateAgainstChecks` — every check is classified, every
   classified name is a real check. **Run from a test against the names the live
   `seorules.Suite` builds**, so adding a rule to `pkg/seorules` fails the build
   until somebody decides whether it blocks. This is the guard that replaced
   `advisor.ValidateAgainstChecks`; it caught a real inconsistency the first
   time it ran, in its advisor form, during the initial build.
2. `gate.Policy.Validate` — internal soundness: no empty policy, no empty check
   name, no class that is neither, and nothing blocking at all. `seo checks`
   validates before printing, so one command answers "is the shipped policy
   sound".
3. `seorules.Assessed`, reported through `seo.Result.Assessed` — applicability
   is reported beside the checks, never inferred from an empty finding list. A
   check nothing exercised is not a pass. This one is now a **cross-repo
   contract**: the private scorer cannot derive it, so a change that drops the
   field, stops populating it, or lets it be reconstructed from `Findings`
   breaks a repo this one cannot see.

At runtime an unclassified check fails the gate and is reported as drift. That
is deliberate: a check nobody classified is more likely a defect than a matter
of taste, and the opposite default would turn every rename into a silent hole.

## Things that must not be "simplified" away

- **`pkg/gate` carries the classification and nothing else.** No weight, no
  band, no score, no prose. The classification is derivable public information
  — "this check exists and it either blocks CI or it does not"; the rest is
  not, which is the whole reason the repos are separate.
- **`pkg/enrich` invokes nothing.** No exec, no HTTP client, no browser, and no
  dependency that could acquire one. It is an interface, a `Func` adapter and a
  sentinel error. The tools live in the product's container worker; the port
  lives here so there is one shape instead of a private arrangement between two
  repos that nothing checks.
- **An enricher's error is not an empty finding list.** `pkg/seo` wraps it in
  `enrich.ErrFailed` and returns it. A browser that would not start must not be
  publishable as a page with nothing wrong with it.
- **The three "has this site closed itself off" checks report a
  contradiction, not a condition.** `page_is_indexable`,
  `canonical_points_at_this_page` and `robots_allows_crawling` each look
  trivially simplifiable — "report every noindex", "report every canonical
  that is not self-referential", "report every `Disallow: /`" — and every one
  of those simplifications has been measured against the real corpora and
  found to fire on correct sites. A 404 is correctly noindexed. `/admin/` is
  correctly disallowed. casaboa.ffreis.com is a dev deployment whose
  robots.txt says `Disallow: /` in a comment-explained line. The fleet builds
  multi-language sites one language at a time, so a dist holds pages whose
  canonicals and alternates name `/en/` URLs the artifact does not contain.
  Each check therefore requires a second fact that makes the first
  unambiguous — usually that sitemap.xml *offers* the page — and the
  partial-build discrimination requires both that stripping one leading
  segment yields this exact page and that the segment looks like a language
  tag. Dropping either half reintroduces findings on sites that are correct,
  and a gate that fails correct sites is one somebody deletes.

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

## This repo publishes no number

It therefore declares no metric, and `make ci` has no `validate-metrics` step.
The only number that ever came out of here was `seo_score`, and it left with its
registry: `metrics/metrics.json`, the vendored validator, the projection test
that gated the Go-side/JSON-side link, and `docs/SCORING-BAR.md`'s five
falsifiable conditions are the advisor's to keep honest now.

If something here starts publishing a number again — a count presented as a
rate, a percentage of checks passed, anything a reader would act on — it needs a
declared metric before it ships, not after. That is the fleet standard
(`ffreis-platform-standards/metrics/metric-registry.schema.json`), and the reason
it exists is in this repo's own history: before `MinSample`, an audit where
nothing was applicable published 100 with the band "little room for improvement
found".

## Consumer rewiring status

- [x] ~~Flip this repo to public~~ — decided against 2026-11-27; it stays
      private. It was moved to `ffreis-org` at `a23c99a` so that it kept static
      analysis while private (the workspace's
      `reference/sonar-backend-by-visibility-and-owner.md`), and staying private
      means that wiring stands: **no SonarCloud**, which analyses nothing on a
      private repo, and the containerized ci-local Lane B instead.
- [ ] `ffreis-org/ffreis-seo-advisor` pins this module and consumes
      `seo.Result` — or `seo findings --json`, which is the same contract
      without the link.
- [ ] `ffreis-website-compiler` imports all four pinned and deletes
      `internal/{outputcheck,conventions,linkcheck,sitemap}`. **Do not verify
      that by running the compiler's suite** — deleting those directories
      deletes their tests, so the run is green by construction (measured: 914
      results → 723, zero failures). The evidence is
      `hack/verify-compiler-parity.sh`, which is currently green on all four.
      Note `linkcheck.Validate`/`ValidateAndReport` take the 4th
      `runtimePrefixes` parameter the compiler already passes, so its call
      sites need no edit; a consumer still on the 3-parameter form does.
- [ ] `ffreis-workflows-website/.github/workflows/website-quality-seo.yml`
      replaces its five Python heredocs with `seo check`. All five now have a
      Go counterpart: `05-sitemap.py` was the last one missing and is ported as
      `seorules.CheckSitemapValid`, so the swap no longer silently drops a
      check that had been failing builds.
- [ ] `website-quality-live.yml` drops its duplicate copy.
- [ ] The `TODO(consolidation)` in `pkg/seorules` — re-express the overlapping
      conventions rules as adapters over the audit checks, *after* the compiler
      is on this module.
- [x] `pkg/sitemap` coverage: 69% → 94%. `cmd/seo`: 0% → 94.5%.
- [ ] `pkg/sitemap`'s YAML parser rejects a list marker alone on its line
      (`-` alone, and equally `-` followed by a space), because `parseLine`
      trims before testing for the marker-plus-space prefix, and the
      resulting error names the *following* line. Fix it **after** the
      compiler is on this module — not because the lift must "stay verifiable
      as a no-op" (that check is vacuous, see above) but because a divergence
      from the compiler's parser is one somebody then has to reconcile, and
      `pkg/sitemap` has the thinnest parity evidence of the four: upstream
      holds only a fuzz target for it.
      That said, now that this repo stays private and the compiler is public,
      "after the compiler is on this module" may never arrive. If the
      visibility decision does not change it, fix this on its own merits
      rather than waiting for a precondition that cannot be met.
      `startNewURLItem`'s `itemKV == ""` branch is dead code for
      the same reason and goes with it. Pinned by
      `TestLoadConfigRejectsAListMarkerAloneOnItsLine`.

## Development

Fleet standards: hooks and CI consumed from `ffreis-platform-standards` /
`ffreis-workflows-go` by pinned reference. `make ci` runs the local gate.

Hooks install with `make lefthook-install` (or `make setup`), which arrive with
the standards adoption in PR #2. If your checkout has no such target, that PR
has not landed yet — earlier revisions of this file claimed `make setup`
existed when it did not, so check rather than assume. Go module path is
`github.com/ffreis-org/ffreis-seo-core`. Every package stays above the fleet's
75% coverage floor.
