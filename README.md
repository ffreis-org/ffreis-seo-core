# ffreis-seo-core

One Go library for every SEO check in the fleet, and the scoring layer a report
needs on top of them. Zero dependencies outside the standard library except
`gopkg.in/yaml.v3`, which only the conventions gate uses.

```bash
seo check   --dist dist --base-url https://example.com          # CI gate; exit 1 on a defect
seo report  --zip site.zip --base-url https://example.com       # the full report
seo report  --dist dist --base-url https://example.com --free   # score and headlines only
seo criteria                                                    # the declared scoring criteria
```

## What it replaced

Before this module the checks were in four places and two languages:

| Was | Where | Now |
| --- | --- | --- |
| Composable assertion engine | `ffreis-website-compiler/internal/outputcheck` | `pkg/outputcheck` |
| 16 named style/structure rules | `ffreis-website-compiler/internal/conventions` | `pkg/conventions` |
| Internal link resolution | `ffreis-website-compiler/internal/linkcheck` | `pkg/linkcheck` |
| Sitemap generation | `ffreis-website-compiler/internal/sitemap` | `pkg/sitemap` |
| Five Python checkers in a YAML heredoc | `ffreis-workflows-website/.github/workflows/website-quality-seo.yml` | `pkg/seorules` |
| A sixth copy of the same Python | `…/website-quality-live.yml` | — |

Everything in the first four rows moved with its tests and no behaviour change.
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

## Layout

```
pkg/htmlscan     the tokenizer and head accessors — one parse, shared by both rule sets
pkg/outputcheck  the engine: Check, Selector, CorpusCheck, Registry, Suite
pkg/conventions  the CI gate's rule corpus, with its exceptions/baseline machinery
pkg/seorules     the audit rule set: base-URL-aware and corpus-capable
pkg/loader       dist dir / zip archive → []Target
pkg/advisor      the declared criteria registry, scoring, and the tier split
pkg/seo          the façade: AuditDir, AuditZip, AuditTargets
cmd/seo          the CLI
```

`pkg/conventions` and `pkg/seorules` are both rule corpora, which needs a
reason — see the package doc on `seorules`. Briefly: three audit checks cannot
be expressed as a conventions `Rule` at all (they need a base URL or the whole
corpus), and the gate's opt-in model is wrong for auditing a stranger's site.
The duplication that actually cost something, two tokenizers, is gone.

## The scoring criteria

A score is an estimate, and estimates drift. So the criteria are declared data
in `pkg/advisor`, not a scoring function: one `Criterion` per dimension, each
naming the check that feeds it, its weight, whether it is a **defect** or
**discretionary**, and the hedged sentence a reader sees.

Four guards keep it honest, each with a counterpart in the conventions gate
where the same mistake was already made once:

1. **`Validate`** rejects a duplicate ID, a defect with no weight, a
   discretionary criterion *with* weight, missing copy, and — mechanically — an
   `Opportunity` that promises an outcome or forgets to hedge.
2. **`ValidateAgainstChecks`** rejects a criterion fed by a check that does not
   exist (it would score full marks forever) and a check that feeds no criterion
   (its findings would be computed and dropped). This is a test, so adding a
   check to the engine fails the build until it is scored or declared unscored.
   It caught a real inconsistency during the initial build.
3. **Applicability is reported, not inferred.** `seorules.Assessed` names the
   checks that had something to judge. A single-language site produces no
   hreflang findings and so does a perfect one; counting the first as a pass
   awards marks for absent functionality. Unassessed criteria leave the
   denominator and are listed by name in the report.
4. **Bands must cover 0..1 in order**, so no score falls between two bands and
   gets described by neither.

`DefaultVersion` is cited in every report. Bump it in the same commit as any
edit to a weight, a band or a piece of copy — two scores are only comparable
when they cite the same version.

### Defect vs. discretionary

A report that scores a site down for a deliberate choice gets dismissed, and
rightly. Whether a page declares a canonical URL is not a matter of opinion.
Whether it ships a branded social preview image is: it needs an asset only the
owner can make. Discretionary criteria appear in the report and never move the
score. Each item also carries an `AskPrompt` that explicitly invites an
assistant to disagree with the recommendation before implementing it.

### What this never claims

Nothing here measures rank, traffic, impressions, click-through or revenue, and
no band is phrased as a prediction about any of them. See `advisor.Disclaimer`,
which is one exported constant precisely so the claim cannot be softened in one
surface and not another.

## Tiers

`advisor.Report` carries everything. `Report.Free()` returns a `FreeReport` —
a **separate type**, not a flag, so the paid fields are structurally absent. A
boolean one call site forgets to check leaks the thing being sold; a type with
no `Fix` field cannot.

## Untrusted input

`loader.FromZip` never extracts. Pages are decompressed into memory and handed
straight to the engine, which performs no IO of its own, so there is no path to
traverse out of. Entries naming a path outside the archive root are refused
rather than skipped (including backslash and drive-letter forms), size limits
are enforced on bytes actually read rather than on the header's claim, and the
file count is capped.

## Development

```bash
make ci     # fmt, vet, test -race -shuffle=on, coverage
```

Every package is above the fleet's 75% coverage floor. `pkg/sitemap` arrived
from the lift with 69% and only a fuzz test; it now has unit tests and sits at
94%.

Writing them surfaced two things about its hand-rolled YAML parser, both
recorded in the tests and **deliberately not fixed**: a list marker alone on
its line (`-`, valid YAML) is rejected in both spellings, with an error
pointing at the following line; and `startNewURLItem`'s empty-`itemKV` branch
is unreachable as a result. The lift's value is that it was behaviour-preserving,
so the compiler's adoption can be verified as a no-op against its own suite —
changing the parser in the same move would forfeit that. See `AGENTS.md`.
