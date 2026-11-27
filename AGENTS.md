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

The reason is mechanical. `FelipeFuhr/ffreis-website-compiler` is public and
imports this module, and a public Go module cannot import a private one and stay
buildable. So the engine goes public — the flip follows this split — and the
criteria, which are the product's own, do not go with it.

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

- [ ] Flip this repo to public, after this split lands. It was moved to
      `ffreis-org` at `a23c99a` so that it kept static analysis while private
      (the workspace's `reference/sonar-backend-by-visibility-and-owner.md`);
      check what the visibility change does to that wiring.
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
      replaces its five Python heredocs with `seo check`.
- [ ] `website-quality-live.yml` drops its duplicate copy.
- [ ] The `TODO(consolidation)` in `pkg/seorules` — re-express the overlapping
      conventions rules as adapters over the audit checks, *after* the compiler
      is on this module.
- [x] `pkg/sitemap` coverage: 69% → 94%. `cmd/seo`: 0% → 89%.
- [ ] `pkg/sitemap`'s YAML parser rejects a list marker alone on its line
      (`-` or `- `), because `parseLine` trims before testing the `"- "`
      prefix, and the resulting error names the *following* line. Fix it
      **after** the compiler is on this module — not because the lift must
      "stay verifiable as a no-op" (that check is vacuous, see above) but
      because a divergence from the compiler's parser is a divergence somebody
      then has to reconcile, and `pkg/sitemap` has the thinnest parity
      evidence of the four: upstream holds only a fuzz target for it.
      `startNewURLItem`'s `itemKV == ""` branch is dead code for
      the same reason and goes with it. Pinned by
      `TestLoadConfigRejectsAListMarkerAloneOnItsLine`.

## Development

Fleet standards: hooks and CI consumed from `ffreis-platform-standards` /
`ffreis-workflows-go` by pinned reference. `make setup` installs hooks,
`make ci` runs the local gate. Go module path is
`github.com/ffreis-org/ffreis-seo-core`. Every package stays above the fleet's
75% coverage floor.
