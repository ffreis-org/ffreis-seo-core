// Package gate decides which findings fail a build.
//
// # Why the gate needs its own policy
//
// Until the engine and the scorer lived in one module, `seo check` failed when
// the report had any scored item, which made the CI gate's verdict a function
// of the scoring criteria. Those criteria are the product — the weights, the
// bands and the reader-facing copy are what an audit is paid for — and they now
// live in a private repository. A public engine that gates on them cannot be
// built, so the gate declares its own policy instead.
//
// The split is possible because the two answer different questions. A score
// needs to know how much a defect costs, which is an estimate; a gate needs to
// know only whether a defect is one the author chose, which is not. "This check
// exists, and failing it either breaks a build or it does not" is derivable from
// the engine alone, and it is all this package carries. There is deliberately no
// weight, no band, no score and no prose here, and there must never be: see
// AGENTS.md.
//
// # The mapping, and where it came from
//
// Taken from the advisor registry as shipped at commit 3dae8ae, the last commit
// before the split, by the rule: a criterion of kind defect blocks, a
// discretionary one is advisory.
//
//	meta_complete              defect         → Blocking
//	canonical_belongs_to_site  defect         → Blocking
//	jsonld_valid               defect         → Blocking
//	hreflang_reciprocal        defect         → Blocking
//	social_preview_asset       discretionary  → Advisory
//	sitemap_valid              (not scored)   → Blocking, by exception
//	page_is_indexable          (not scored)   → Blocking, by exception
//	canonical_points_at_this_page (not scored) → Blocking, by exception
//	robots_allows_crawling     (not scored)   → Blocking, by exception
//
// # The three exceptions, and why they are exceptions
//
// sitemap_valid is an exception to the rule below it. The registry at 3dae8ae
// scored no sitemap criterion, because the engine had no sitemap check to
// score -- the fifth Python checker in website-quality-seo.yml was never
// ported. By the "unscored becomes advisory" rule it would be advisory.
//
// It blocks instead, because it is not a new check: it is an existing one
// arriving late. That workflow step exits 1 on a malformed or off-site
// sitemap and has been failing builds on it. Classifying it advisory would
// mean the heredoc-to-`seo check` swap silently turned a blocking check
// advisory, and the fleet would read that as the swap being clean. A check
// changing severity is a decision someone should make on purpose; this one is
// made here, in the open, rather than fallen into.
//
// The advisor repo has no criterion for it either, so its cross-repo guard
// will refuse until one is declared. That is the guard working: a check that
// blocks builds but feeds no scored dimension is exactly the drift both
// guards exist to catch.
//
// page_is_indexable, canonical_points_at_this_page and robots_allows_crawling
// are exceptions on the same footing, and for a blunter reason: each detects a page that has removed
// itself from the index outright. There is no reading of "advisory" that fits
// a page which is absent from search results. They postdate 3dae8ae entirely,
// so the registry could not have scored them; the advisor owes all three a
// criterion.
//
// The third rule in that derivation — anything the registry declared unscored
// becomes advisory — matched nothing, because the shipped registry scored or
// declared all five checks. It is still the right default for the next one: a
// check nobody was willing to attach a number to is not a check anybody should
// be willing to fail a build on.
//
// # Applicability is not classification
//
// A check being inapplicable to a corpus (see [seorules.Assessed]) is a separate
// question from its class, and this package answers only the second. A policy
// classifies every check the engine can emit, whether or not a given site
// exercises it.
package gate

import (
	"fmt"
	"sort"
	"strings"

	"github.com/ffreis-org/ffreis-seo-core/pkg/outputcheck"
	"github.com/ffreis-org/ffreis-seo-core/pkg/seorules"
)

// Class is the whole of what this package says about a check.
type Class int

const (
	// Blocking is a defect with no reasonable alternative reading: a build
	// carrying one fails.
	//
	// It is the zero value on purpose. A check that reaches a policy without an
	// explicit class then fails builds until somebody looks at it, rather than
	// silently ceasing to gate anything — the direction of that default is the
	// difference between a noticed mistake and an unnoticed one.
	Blocking Class = iota
	// Advisory is a judgement the site's owner is entitled to make
	// differently. It is reported and never fails a build.
	Advisory
)

func (c Class) String() string {
	switch c {
	case Blocking:
		return "blocking"
	case Advisory:
		return "advisory"
	default:
		return fmt.Sprintf("Class(%d)", int(c))
	}
}

// Policy is the declared classification of every check the engine can emit.
type Policy struct {
	// Classes maps a check name, as emitted in [outputcheck.Finding.Check], to
	// its class. A check absent from this map is unclassified, which
	// [Policy.ValidateAgainstChecks] rejects and [Policy.Verdict] treats as
	// blocking rather than as nothing.
	Classes map[string]Class
}

// Default returns the shipped policy.
//
// It is built fresh on each call so a caller holding one cannot reclassify the
// gate for everybody else in the process.
func Default() Policy {
	return Policy{Classes: map[string]Class{
		seorules.CheckMetaComplete:       Blocking,
		seorules.CheckCanonicalBelongs:   Blocking,
		seorules.CheckJSONLDValid:        Blocking,
		seorules.CheckHreflangReciprocal: Blocking,
		seorules.CheckSocialPreviewAsset: Advisory,
		seorules.CheckSitemapValid:       Blocking,
		seorules.CheckIndexable:          Blocking,
		seorules.CheckCanonicalSelf:      Blocking,
		seorules.CheckRobotsAllows:       Blocking,
	}}
}

// ClassOf reports a check's class and whether it is classified at all.
//
// The second return value matters: a caller that discards it reads an
// unclassified check as [Blocking] by the zero value, which is the right
// default for a gate but the wrong thing to report to an operator as a
// deliberate decision.
func (p Policy) ClassOf(check string) (Class, bool) {
	c, ok := p.Classes[check]
	return c, ok
}

// Names returns every classified check name, sorted.
func (p Policy) Names() []string {
	out := make([]string, 0, len(p.Classes))
	for name := range p.Classes {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// Validate holds the policy's internal invariants.
//
// There are only three, because there is deliberately almost nothing here to
// get wrong — which is the point of a gate policy that carries no numbers:
//
//  1. an empty policy, which would classify nothing;
//  2. an empty check name, which no finding can ever match, so the entry is
//     either a typo or a check that was renamed out from under it;
//  3. a policy in which nothing blocks, which is a gate that cannot fail.
//     A run that is only ever advisory is `seo findings`, not `seo check`.
func (p Policy) Validate() error {
	if len(p.Classes) == 0 {
		return fmt.Errorf("policy classifies no checks — every finding would be unclassified")
	}
	var blocking int
	for _, name := range p.Names() {
		class := p.Classes[name]
		if strings.TrimSpace(name) == "" {
			return fmt.Errorf("policy classifies a check with an empty name — no finding can match it")
		}
		switch class {
		case Blocking:
			blocking++
		case Advisory:
		default:
			return fmt.Errorf("check %q has class %d, which is neither blocking nor advisory", name, int(class))
		}
	}
	if blocking == 0 {
		return fmt.Errorf("policy classifies all %d checks as advisory — a gate that cannot fail is reporting, not gating", len(p.Classes))
	}
	return nil
}

// ValidateAgainstChecks reports checks and classifications that have come
// apart.
//
// This is the guard the policy cannot hold on its own, and it replaces
// advisor's ValidateAgainstChecks, which held the same line for the score
// before the split. Two directions, both of which have been got wrong in this
// fleet already:
//
//   - A classified name that is not a real check is dead weight at best. More
//     often it is a check that was renamed, in which case its findings now
//     arrive unclassified and the entry that was supposed to describe them
//     describes nothing.
//   - A check with no classification is a check whose findings the gate cannot
//     act on deliberately. [Policy.Verdict] fails the build on it, which is the
//     safe behaviour, but it is not a decision anybody made — and adding a
//     check is exactly when nobody is thinking about the gate.
//
// Call it from a test with the live check names, so adding a check to
// [seorules] fails the build until it is classified. Enricher-supplied checks
// (see package enrich) are checks like any other here: an enricher that reports
// a name no policy classifies is the same drift, discovered at runtime instead
// of at build time.
func (p Policy) ValidateAgainstChecks(checkNames []string) error {
	live := map[string]bool{}
	for _, n := range checkNames {
		live[n] = true
	}
	var problems []string
	for _, name := range p.Names() {
		if !live[name] {
			problems = append(problems, fmt.Sprintf(
				"check %q is classified but does not exist — if it was renamed, its findings now arrive unclassified", name))
		}
	}
	for _, n := range checkNames {
		if _, ok := p.Classes[n]; !ok {
			problems = append(problems, fmt.Sprintf(
				"check %q is not classified — the gate would fail builds on it without anybody having decided it should", n))
		}
	}
	if len(problems) > 0 {
		sort.Strings(problems)
		return fmt.Errorf("checks and their classification have drifted:\n  - %s", strings.Join(problems, "\n  - "))
	}
	return nil
}

// Verdict is one run's findings, split by what the policy says about them.
type Verdict struct {
	// Blocking are findings from checks classified [Blocking]. Any one of them
	// fails the build.
	Blocking []outputcheck.Finding
	// Advisory are findings from checks classified [Advisory]. They are
	// reported and never fail the build.
	Advisory []outputcheck.Finding
	// Unclassified are findings from checks the policy does not name. They fail
	// the build, like a blocking finding, but are kept apart from them so the
	// output can say that the gate is out of date rather than quietly treating
	// a drifted check as a decided one.
	Unclassified []outputcheck.Finding
}

// Verdict classifies findings.
//
// Nothing is dropped: every finding lands in exactly one of the three slices,
// so the gate cannot compute a finding and then lose it. Order within each
// slice is the order the findings arrived in, which is the order the engine
// evaluated them.
func (p Policy) Verdict(findings []outputcheck.Finding) Verdict {
	var v Verdict
	for _, f := range findings {
		class, ok := p.ClassOf(f.Check)
		switch {
		case !ok:
			v.Unclassified = append(v.Unclassified, f)
		case class == Advisory:
			v.Advisory = append(v.Advisory, f)
		default:
			v.Blocking = append(v.Blocking, f)
		}
	}
	return v
}

// Failed reports whether this verdict should fail a build.
//
// Unclassified findings count. A check nobody classified is more likely to be a
// defect than a matter of taste — the taste cases are the rare ones — and a
// gate that passed on them would turn every rename into a silent hole.
func (v Verdict) Failed() bool {
	return len(v.Blocking) > 0 || len(v.Unclassified) > 0
}

// UnclassifiedChecks names the checks behind [Verdict.Unclassified], deduped
// and sorted, so a caller can report the drift once rather than per finding.
func (v Verdict) UnclassifiedChecks() []string {
	seen := map[string]bool{}
	var out []string
	for _, f := range v.Unclassified {
		if seen[f.Check] {
			continue
		}
		seen[f.Check] = true
		out = append(out, f.Check)
	}
	sort.Strings(out)
	return out
}
