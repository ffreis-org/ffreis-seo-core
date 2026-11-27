# ffreis-seo-core

One Go library for every SEO check in the fleet, and the public policy that says
which of them fails a build. Zero dependencies outside the standard library
except `gopkg.in/yaml.v3`, which only the conventions gate uses.

```bash
seo check    --dist dist --base-url https://example.com          # CI gate; exit 1 on a defect
seo findings --zip site.zip --base-url https://example.com --json # every finding, machine-readable
seo checks                                                       # every check and its classification
```

## Two repos

This is the engine. The scoring criteria — the weights, the bands, the tier
split and the sentences a reader is sold — are the SEO audit product's own and
live in the private `ffreis-org/ffreis-seo-advisor`, split out of this module at
commit `3dae8ae`.

The split is not tidiness. This module's main consumer,
`FelipeFuhr/ffreis-website-compiler`, is public, and a public Go module cannot
import a private one and stay buildable. So the measurement goes public and the
judgement does not.

Three things cross the boundary, and each is load-bearing:

| Contract | Direction | Why it is not optional |
| --- | --- | --- |
| `seo.Result.Assessed` | engine → advisor | Which checks had something to judge. A scorer cannot derive it: a single-language site produces no hreflang findings and so does a perfect one, and counting the first as a pass awards marks for absent functionality. |
| `gate.Policy` | engine, alone | Blocking or advisory, per check. It decides builds, so it cannot depend on criteria a public repo is not allowed to hold. |
| `enrich.Enricher` | worker → engine | Findings from checks that need a browser or a network, which this module deliberately owns neither of. |

`seo findings --json` prints a `Result` whole, so the advisor can read this
binary's output rather than linking the library.

**This repo must never regrow a score, a weight, a band or reader-facing report
copy.** See `AGENTS.md`.

## What it replaced

Before this module the checks were in four places and two languages:

| Was | Where | Now |
| --- | --- | --- |
| Composable assertion engine | `ffreis-website-compiler/internal/outputcheck` | `pkg/outputcheck` |
| 17 named style/structure rules | `ffreis-website-compiler/internal/conventions` | `pkg/conventions` |
| Internal link resolution | `ffreis-website-compiler/internal/linkcheck` | `pkg/linkcheck` |
| Sitemap generation | `ffreis-website-compiler/internal/sitemap` | `pkg/sitemap` |
| Five Python checkers in a YAML heredoc | `ffreis-workflows-website/.github/workflows/website-quality-seo.yml` | `pkg/seorules` |
| A sixth copy of the same Python | `…/website-quality-live.yml` | — |

Everything in the first four rows moved with its tests. It moved with no
behaviour change, and then **drifted**, which is the next section.
The Python was ported, and the port fixed two defects it had:

- **The array form of JSON-LD crashed it.** It called `.get("@context")` on the
  parsed value, which is only valid for a single object. A page declaring an
  Organization *and* a WebSite — the normal way to do that — raised
  `AttributeError` and failed the workflow step with a traceback instead of a
  finding. `@graph` had the same problem. `pkg/seorules` walks all three shapes.
- **hreflang reciprocity depended on URL style.** It resolved an href back to a
  *file* by trying three candidate paths, so a clean-URL site had much of its
  graph silently skipped. Resolution is now by route, the same identity the rest
  of the engine uses, which also makes "this alternate is off-site" (fine) and
  "this alternate is broken" (not fine) distinguishable.

## The lift drifted

This section used to say the four lifted packages moved "with no behaviour
change" and stop there. That was true on the day of the lift and false five
weeks later, in ways that mattered: the compiler kept developing, nothing
required its changes to come here first, and for two of the four packages this
library ended up **behind its own source**.

Three gaps, closed on 2026-11-27 and each ported with its upstream provenance:

| Gap | Compiler PR | What being behind cost |
| --- | --- | --- |
| `pkg/linkcheck` had no `runtimePrefixes` parameter | [#167](https://github.com/ffreis-org/ffreis-website-compiler/pull/167), 2026-11-06 | `Validate`/`ValidateAndReport` were a parameter behind, so **all 34** of the compiler's own linkcheck tests failed to compile. A link to a path a non-static origin serves read as a broken internal link. The fleet inventory declares `runtime_prefixes` for markforge and watermarker-dev and the deployer threads `-runtime-prefixes` through, so this was live. The missing `normaliseRuntimePrefixes` was the more dangerous half: it **rejects a bare `/`**, which would otherwise exempt every path and silently turn link validation into a no-op. |
| `pkg/conventions` was missing `resolvable-asset-refs` and `Tree.Exists` | [#165](https://github.com/ffreis-org/ffreis-website-compiler/pull/165), 2026-10-26 | **10** of the compiler's conventions tests would not compile, and the registry had 16 rules where the compiler had 17. `knowalchemy-website` enables the rule in its committed `conventions.yaml`, and an unknown rule name is a hard config error by design — so a compiler built against this library failed outright on that site with `unknown rule "resolvable-asset-refs"`. |
| `no-html-extension-urls` carried remediation text the compiler had reverted | [#159](https://github.com/ffreis-org/ffreis-website-compiler/pull/159), 2026-10-21 | It advised deleting a committed sitemap so generation takes over. Generation has no `robots:noindex` awareness, so following that advice publishes account, cart, checkout and login URLs in a sitemap — trading a wasted redirect for an indexing leak. |

The third one is the instructive one. It changed no API and broke no test,
because **no test asserted on a remediation string** — so it survived the lift,
`make ci`, and a four-package adoption trial, while still regressing what the
gate tells a human to do. `pkg/conventions/remediation_test.go` now pins that
text from both sides.

### How to detect the next one

Neither repo's own suite can see this drift, and both of the natural checks are
vacuous rather than merely weak:

- **This repo's suite proves nothing.** Its tests for these packages are the
  ones that were lifted. They test the lifted behaviour and are satisfied by it.
- **The compiler's suite after adoption proves nothing either.** Every test for
  these packages lives *inside* the package, so deleting
  `internal/conventions` deletes exactly the tests that could have failed. A
  full four-package swap in the compiler measured 914 test results → 723 with
  **zero failures** — a green result that any library at all would have
  produced.

The check that works is the inverse one, and it is committed:

```bash
hack/verify-compiler-parity.sh                        # vs the compiler's main
hack/verify-compiler-parity.sh main --update-baseline # after porting a change
```

It does two things that catch different failures. **Part 1** takes the
compiler's own unchanged `_test.go` files, rewrites only the import line, and
compiles and runs them against `pkg/`: a lost parameter is a compile error, a
missing rule is a compile error, changed behaviour is a failure. **Part 2** is
an upstream-change ledger — `hack/compiler-parity-baseline.txt` records the
SHA-256 of each lifted file *as it stands in the compiler* at the commit this
library was last reconciled against, and a mismatch names the upstream commits
to port. Part 2 exists because part 1 only catches drift somebody wrote a test
for, which #159 was not.

Hashing upstream rather than diffing the two trees is deliberate: the files are
not byte-identical any more and never will be, because this module has one
tokenizer in `pkg/htmlscan` where the compiler keeps a private copy inside
`internal/conventions`. A diff-and-normalise check needs a rewrite table, and a
table elaborate enough to quiet those shims is elaborate enough to hide real
drift inside itself.

Current state, against compiler `main` at `0739dd3`:

| Package | The compiler's own tests, run against this library |
| --- | --- |
| `pkg/outputcheck` | 25/25 pass |
| `pkg/conventions` | 120/120 pass (97 test functions) |
| `pkg/linkcheck` | 34/34 pass |
| `pkg/sitemap` | 4/4 pass — but upstream has only a fuzz target here, so this row is thin evidence; `pkg/sitemap`'s unit tests are this library's own |
| `pkg/htmlscan` | 8/8 pass (secondary: needs an unexported→exported rename as well as the import rewrite) |

The standing rule that keeps this from recurring is in `AGENTS.md`: a change to
any of these four packages lands **here first**, and the compiler consumes it by
pinned tag.

## Layout

```
pkg/htmlscan     the tokenizer and head accessors — one parse, shared by both rule sets
pkg/outputcheck  the engine: Check, Selector, CorpusCheck, Registry, Suite
pkg/conventions  the CI gate's rule corpus, with its exceptions/baseline machinery
pkg/seorules     the audit rule set: base-URL-aware and corpus-capable
pkg/loader       dist dir / zip archive → []Target
pkg/gate         the defect classification: which checks fail a build
pkg/enrich       the port for checks that need a browser or a network
pkg/seo          the façade: AuditDir, AuditZip, AuditTargets
cmd/seo          the CLI
```

`pkg/conventions` and `pkg/seorules` are both rule corpora, which needs a
reason — see the package doc on `seorules`. Briefly: three audit checks cannot
be expressed as a conventions `Rule` at all (they need a base URL or the whole
corpus), and the gate's opt-in model is wrong for auditing a stranger's site.
The duplication that actually cost something, two tokenizers, is gone.

## Blocking vs. advisory

`seo check`'s exit code used to be "the report has at least one scored item",
which made the CI gate a function of the private scoring criteria. `pkg/gate`
replaces that with a policy the engine can hold on its own: every check is
either **blocking** — a defect with no reasonable alternative reading — or
**advisory** — a judgement the site's owner is entitled to make differently,
reported and never failing a build.

The two kinds of question are genuinely different. "How much is this costing
me" is an estimate and needs weights. "Is this a defect or a choice" does not:
whether a page declares a canonical URL is not a matter of opinion, and whether
it ships a branded social preview image is, because that needs an asset only the
owner can make. So the classification is derivable from the engine alone and
carries no number, no band and no prose.

`seo checks` prints the whole policy, and printing it validates it. The initial
split was taken from the advisor registry at `3dae8ae`: defect criteria block,
the discretionary one is advisory, and anything the registry had declared
unscored would have been advisory too.

### The guard

`Policy.ValidateAgainstChecks` is run from a test against the check names the
live `seorules.Suite` actually builds, in both directions: a classified name
that is not a real check, and a real check nothing classifies. **Adding a check
to `pkg/seorules` fails the build until it is classified.** It replaces
`advisor.ValidateAgainstChecks`, which held the same line for the score before
the split, and it is not optional — see `AGENTS.md`.

At runtime a finding from an unclassified check — which is how an enricher's
findings arrive at a stale consumer — fails the gate and is reported as drift
rather than as a decided defect. The alternative, passing on it, would turn
every rename into a silent hole.

### Applicability is reported, not inferred

`seorules.Assessed` names the checks that had something to judge, and
`seo.Result` carries it. A single-language site produces no hreflang findings
and so does a perfect one; "the gate ran and found nothing" and "the gate had
nothing to run" look identical in a log, and only one of them is a pass. Both
the CLI and the library say which checks were skipped rather than leaving a
reader to assume.

## The enricher port

Rendering performance, accessibility against a real layout and HTML validity by
the W3C's own parser cannot be answered without a browser or a network, and this
module owns neither — that is what lets the same audit run in a CI job, a
Lambda, a container and a test and reach the same verdict. The product's
container worker runs Lighthouse, axe and vnu.

`pkg/enrich` declares the seam so the worker does not have to invent one. An
enricher returns findings named by check, plus the checks it assessed, and its
check names are classified by `pkg/gate` like any other. A failing enricher
returns an error wrapped in `enrich.ErrFailed`: a browser that would not start
must not read as a page with nothing wrong with it. The package contains no tool
invocation, no exec and no HTTP client, and must not acquire one.

## What this never claims

Nothing here measures rank, traffic, impressions, click-through or revenue. The
inputs are structural properties of the HTML that was submitted; a page can
satisfy every check and rank nowhere. The hedged, reader-facing version of that
statement is one exported constant in the advisor, precisely so the claim cannot
be softened in one surface and not another — but it is not softened here either,
because nothing here is phrased as a prediction in the first place.

## Untrusted input

`loader.FromZip` never extracts. Pages are decompressed into memory and handed
straight to the engine, which performs no IO of its own, so there is no path to
traverse out of. Entries naming a path outside the archive root are refused
rather than skipped (including backslash and drive-letter forms), size limits
are enforced on bytes actually read rather than on the header's claim, and the
file count is capped.

## Development

```bash
make ci     # fmt, vet, build, test -race -shuffle=on, coverage
```

Every package is above the fleet's 75% coverage floor; `pkg/gate` and
`pkg/enrich` are at 100%. `pkg/sitemap` arrived from the lift with 69% and only
a fuzz test; it now has unit tests and sits at 94%.

Writing them surfaced two things about its hand-rolled YAML parser, both
recorded in the tests and **deliberately not fixed**: a list marker alone on
its line (`-`, valid YAML) is rejected in both spellings, with an error
pointing at the following line; and `startNewURLItem`'s empty-`itemKV` branch
is unreachable as a result. They stay unfixed because a divergence from the
compiler's parser is a divergence somebody has to reconcile, and this package
is the one of the four with the thinnest parity evidence: upstream has only a
fuzz target for it, so `hack/verify-compiler-parity.sh` can say little about
`pkg/sitemap` beyond "it still compiles and the fuzz seeds still pass".

Note that the *reason* originally given here — "so the compiler's adoption can
be verified as a no-op against its own suite" — does not hold, and is the
vacuous check described under **The lift drifted**: adoption deletes
`internal/sitemap`, and with it every test that could have noticed. The parser
fix should go with `pkg/sitemap`'s own unit tests as the evidence, once the
compiler is on this module. See `AGENTS.md`.
