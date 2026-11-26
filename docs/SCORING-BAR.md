# The bar for whether the scoring is any good

**Status: pre-registered, not yet evaluated.** Written before the measurement
on purpose. Nothing in this document has been run.

## Why this exists

`pkg/advisor` has guards against the criteria *drifting* — `Validate`,
`ValidateAgainstChecks`, the min_sample floor, the projection tests against
`metrics/metrics.json`. Every one of those answers "is the registry internally
honest". None answers "is the score any good", and that is a different question
which no amount of internal consistency reaches.

`ffreis-harness` learned this twice in one day and wrote down why:

> The roadmap said "only past the pre-registered bar" and never recorded one,
> which makes any later verdict unfalsifiable.

A verdict reached after looking at the data is not a verdict. So the conditions
are below, with their thresholds, before any of them has been measured. When
they are measured, the result goes in this file under each condition — including
a failure — rather than into a commit message nobody re-reads.

## The corpus

The fleet's own sites, built from source: `ffreis-website`, `flemming-website`,
`petlook-website`, `casaboa-website`, `knowalchemy-website`, `ffreis-urbs`,
`ffreis-forma`, `ffreis-dashboard`, plus the two markforge web surfaces.

**n ≈ 10, and that is the first thing to say about any result.** Ten sites built
by one person from two template lineages is not a sample of the web; it is a
sample of this fleet's habits. A score that discriminates well here may be
measuring template provenance rather than SEO quality, and conditions 1 and 5
exist partly to catch that. Any conclusion from this corpus is provisional until
the product has paying strangers' sites to re-run it on.

## The conditions

### 1. The score discriminates

No more than **70%** of corpus sites may land in a single band.

A score where everything reads "some room for improvement" carries no
information, and four bands exist to be used. Failing this means either the
bands' boundaries are wrong or the criteria are all satisfied/violated together,
and the diagnosis differs: check the per-criterion violation rate before
touching a boundary.

### 2. The ranking is actionable

For every corpus site with ≥3 items, fixing **only** the top-ranked item must
raise the score by at least as much as fixing only the bottom-ranked one, and
strictly more for at least **70%** of those sites.

Measured by re-running the audit with that criterion's findings suppressed.
Ranking is the product's core claim — "do this first" — so a ranking that does
not predict impact is decoration, and `rank()`'s weight-then-blast-radius order
is the thing on trial.

### 3. The floor almost never fires on real input

At most **1 of 10** corpus sites may have its score withheld.

`MinSample = 2` was reasoned, not measured. If it fires often, the floor is
mis-set or `seorules.Assessed` is too conservative about applicability. If it
fires *never* across a wider corpus including deliberately degenerate uploads,
that is also a finding: the floor would be untested rather than satisfied.

### 4. Discretionary is not an escape hatch

Across the corpus, the median count of discretionary items must be **strictly
less** than the median count of defects.

The defect/discretionary split exists so a report does not score someone down
for a taste judgement. The failure mode is using it to avoid committing: move
everything arguable into discretionary and the score stops meaning anything
while staying technically defensible. One discretionary criterion of five is the
current ratio; this condition is what notices if that creeps.

### 5. An independent judge agrees on the ordering, loosely

Spearman ρ between `seo_score` and Lighthouse's SEO category score across the
corpus must be **≥ 0.3**.

Deliberately loose, and loose in a specific direction: the two *should* disagree
in detail, because this audit checks hreflang reciprocity and canonical
ownership that Lighthouse does not look at, and Lighthouse checks rendered
crawlability that the pure-Go core cannot see. What would be alarming is
**zero** correlation, which would mean one of them is measuring something
unrelated to SEO and this bar does not say which.

ρ ≥ 0.3 is not a success criterion for the score. It is a smoke test for the
score being about the right subject.

## What is explicitly not claimed, now or after measurement

Passing all five conditions would mean the score is internally coherent,
discriminating, and about the right subject. It would **not** mean the score
predicts ranking, traffic, impressions or revenue, and no measurement in this
file is capable of establishing that — none of those is visible in the HTML.
`advisor.Disclaimer` says so on every surface and must keep saying so whatever
this file eventually reports.

## How to run it

Not yet written. It needs the corpus built, which needs the website-compiler
adoption to land first, so the audit runs against the same artifacts CI does.
When it exists it belongs beside the other re-checkable evidence scripts in this
fleet — `ffreis-harness/scripts/routing_evidence.py` is the model: committed, so
the decision can be re-derived rather than taken on trust.
