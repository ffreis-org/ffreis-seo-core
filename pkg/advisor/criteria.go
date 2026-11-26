// Package advisor turns findings into a score and ranked recommendations.
//
// # Why a registry rather than a scoring function
//
// Every check in this module answers a question with a yes or a no. A report
// answers a different kind of question — "how much is this costing me, and what
// should I do first" — and that answer is an estimate. Estimates drift. They
// drift when a weight is nudged to make one site look better, when a band's
// wording softens, when a new check lands with no declared contribution, and
// most of all when a criterion nothing measured is quietly counted as passed.
//
// So the criteria are declared data, not code: one [Criterion] per scored
// dimension, each naming the check that feeds it, its weight, whether it is a
// defect or a matter of taste, and the hedged sentence a reader sees.
// [Validate] then holds four invariants that make the registry self-reviewable,
// and [ValidateAgainstChecks] catches the case no amount of internal
// consistency can: a check that exists and scores nothing, or a criterion fed
// by a check that no longer exists.
//
// The shape is taken from the conventions gate in this same module, where the
// equivalent discipline is already load-bearing — an unknown rule name is a
// config error, and a rule that matched no files is an error rather than a
// pass, because "the gate ran and found nothing" and "the gate had nothing to
// run" look identical in a log. A score has the same failure mode and it is
// worse, because the output is a number somebody will act on.
//
// # What this package will not claim
//
// Nothing here measures rank, traffic, impressions, click-through or revenue,
// and no band is phrased as a prediction about any of them. The inputs are
// structural properties of the HTML that was submitted. A page can satisfy
// every criterion and rank nowhere, and the copy in this file is written so a
// reader cannot come away believing otherwise.
package advisor

import (
	"fmt"
	"sort"
	"strings"
)

// Kind separates a defect from a decision.
//
// The distinction exists because a report that scores a site down for a
// deliberate choice gets dismissed entirely, and rightly. Whether a page
// declares a canonical URL is not a matter of opinion. Whether it ships a
// branded social preview image is: it needs an asset only the owner can make,
// and an owner may reasonably decide their traffic does not come from shared
// links.
type Kind int

const (
	// Defect is a property with no reasonable alternative reading. It scores.
	Defect Kind = iota
	// Discretionary is a judgement the site's owner is entitled to make
	// differently. It appears in the report and is never scored.
	Discretionary
)

func (k Kind) String() string {
	if k == Discretionary {
		return "discretionary"
	}
	return "defect"
}

// Criterion is one declared scored dimension.
type Criterion struct {
	// ID is stable across versions. A report cites it and a caller keys
	// guidance off it, so renaming one is a breaking change.
	ID string
	// Check names the engine check whose findings feed this criterion. It is
	// the join between what was measured and what is being claimed, and
	// [ValidateAgainstChecks] exists to keep it honest.
	Check string
	// Kind decides whether this criterion scores at all.
	Kind Kind
	// Weight is this criterion's share of the score, in arbitrary units
	// compared only against other weights. Zero is only valid for a
	// Discretionary criterion.
	Weight int
	// Title is the short label a reader sees in a ranked list.
	Title string
	// Opportunity is the hedged consequence shown in the free tier. It must
	// read as a possibility, not a promise; [Validate] enforces that
	// mechanically, see forbiddenPromises.
	Opportunity string
	// Fix is the concrete remedy shown in the paid tier.
	Fix string
	// AskPrompt is a prompt a reader can paste into an assistant to work
	// through this item on their own site. It is per-criterion rather than
	// per-report because the useful question differs per item, and because a
	// reader who disagrees with one recommendation should be able to skip it
	// without abandoning the rest.
	AskPrompt string
}

// Registry is the declared criteria set, with a version a report cites.
type Registry struct {
	// Version changes whenever a weight, band or wording changes, so two
	// reports carrying different numbers can be told apart from two reports
	// that merely describe different sites.
	Version  string
	Criteria []Criterion
	// Bands map a ratio to the hedged sentence the free tier shows.
	Bands []Band
	// MinSample is the fewest scored criteria that must have been assessed
	// before a score is published at all. Below it the score is **withheld**,
	// not defaulted.
	//
	// This is the `min_sample` axis of the fleet's metric registry
	// (ffreis-platform-standards/metrics/metric-registry.schema.json), which
	// requires it for every `ratio`, and the reason is this package's own
	// history: before it existed, an audit where nothing was applicable
	// published 100 with the band "little room for improvement found". The
	// ratio's observations are criteria, not pages — so with one applicable
	// criterion the "score" is a pass/fail wearing a percentage's name, which
	// is the registry's stated objection almost verbatim.
	//
	// Withheld rather than omitted: a silently absent score reads as a zero.
	MinSample int
}

// Band is one score range and the language that describes it.
type Band struct {
	// MinRatio is inclusive; a band matches when the ratio is at or above it
	// and below the next band up.
	MinRatio float64
	// Label is the short form, e.g. "lots of room for improvement".
	Label string
	// Summary is the longer hedged sentence.
	Summary string
}

// forbiddenPromises are substrings a criterion's Opportunity may not contain.
//
// This is a blunt instrument on purpose. The failure being prevented is not a
// developer deliberately writing a guarantee; it is the slow slide from "may
// affect how often the page is found" to "will increase your traffic" across a
// dozen well-meaning edits, each defensible alone. A test that fails on the
// word is cheaper than the judgement call it replaces.
var forbiddenPromises = []string{
	"will increase", "will improve", "will boost", "will rank",
	"guarantee", "guaranteed", "ensures that you", "you will see",
	"proven to", "x more traffic", "% more traffic",
}

// hedgeMarkers are substrings at least one of which an Opportunity must
// contain, so a sentence that forgot to hedge cannot ship.
var hedgeMarkers = []string{
	"may ", "can ", "could ", "often ", "tends to", "typically", "usually", "estimate",
}

// Validate holds the registry's internal invariants.
//
// Each of the four has a counterpart in the conventions gate, where the same
// class of mistake has already been made and fixed once:
//
//  1. a duplicate or empty ID — a report citing an ambiguous criterion;
//  2. a scored criterion with no weight, or a discretionary one with a weight
//     — the two kinds silently converging;
//  3. an Opportunity that promises an outcome, or that forgets to hedge;
//  4. bands that do not cover the whole 0..1 range in order — a score that
//     falls between two bands and gets described by neither.
func (r Registry) Validate() error {
	if strings.TrimSpace(r.Version) == "" {
		return fmt.Errorf("registry has no Version — two reports with different numbers would be indistinguishable from two different sites")
	}
	if len(r.Criteria) == 0 {
		return fmt.Errorf("registry declares no criteria")
	}

	seen := map[string]bool{}
	for _, c := range r.Criteria {
		if strings.TrimSpace(c.ID) == "" {
			return fmt.Errorf("criterion with empty ID (check %q)", c.Check)
		}
		if seen[c.ID] {
			return fmt.Errorf("criterion %q declared twice", c.ID)
		}
		seen[c.ID] = true

		if strings.TrimSpace(c.Check) == "" {
			return fmt.Errorf("criterion %q names no check — nothing would ever feed it, so it would score full marks forever", c.ID)
		}
		switch c.Kind {
		case Defect:
			if c.Weight <= 0 {
				return fmt.Errorf("criterion %q is a defect with weight %d — a scored criterion must contribute", c.ID, c.Weight)
			}
		case Discretionary:
			if c.Weight != 0 {
				return fmt.Errorf("criterion %q is discretionary but carries weight %d — a matter of taste must not move the score", c.ID, c.Weight)
			}
		}
		for _, field := range []struct{ name, value string }{
			{"Title", c.Title}, {"Opportunity", c.Opportunity},
			{"Fix", c.Fix}, {"AskPrompt", c.AskPrompt},
		} {
			if strings.TrimSpace(field.value) == "" {
				return fmt.Errorf("criterion %q has no %s", c.ID, field.name)
			}
		}
		low := strings.ToLower(c.Opportunity)
		for _, bad := range forbiddenPromises {
			if strings.Contains(low, bad) {
				return fmt.Errorf("criterion %q promises an outcome (%q) — this text is an estimate and must read as one", c.ID, bad)
			}
		}
		if !containsAny(low, hedgeMarkers) {
			return fmt.Errorf("criterion %q has an Opportunity with no hedge — add one of %v, or the reader reads it as a prediction", c.ID, hedgeMarkers)
		}
	}

	// Ship the gate with the field: a declared axis nobody checks is
	// documentation, not a standard. Checked after the per-criterion loop so a
	// registry with a more specific fault reports that one first.
	if r.MinSample < 2 {
		return fmt.Errorf(
			"registry MinSample is %d — a ratio over fewer than two observations is a pass/fail wearing a percentage's name, so the score must be withheld instead",
			r.MinSample)
	}
	if err := r.validateBands(); err != nil {
		return err
	}
	// Cross-field, so it runs last: a registry whose floor exceeds its own
	// scored count could never publish a score at all.
	if scored := countScored(r); r.MinSample > scored {
		return fmt.Errorf(
			"registry MinSample is %d but only %d criteria are scored — the score could never be published",
			r.MinSample, scored)
	}
	return nil
}

func (r Registry) validateBands() error {
	if len(r.Bands) == 0 {
		return fmt.Errorf("registry declares no bands — a ratio with no band is a number with no meaning attached")
	}
	bands := make([]Band, len(r.Bands))
	copy(bands, r.Bands)
	sort.Slice(bands, func(i, j int) bool { return bands[i].MinRatio < bands[j].MinRatio })
	if bands[0].MinRatio != 0 {
		return fmt.Errorf("lowest band starts at %v, not 0 — a site scoring below it would be described by nothing", bands[0].MinRatio)
	}
	for i, b := range bands {
		if b.MinRatio < 0 || b.MinRatio > 1 {
			return fmt.Errorf("band %q has MinRatio %v outside 0..1", b.Label, b.MinRatio)
		}
		if strings.TrimSpace(b.Label) == "" || strings.TrimSpace(b.Summary) == "" {
			return fmt.Errorf("band at %v has no Label or Summary", b.MinRatio)
		}
		if i > 0 && b.MinRatio == bands[i-1].MinRatio {
			return fmt.Errorf("two bands both start at %v", b.MinRatio)
		}
	}
	return nil
}

// ValidateAgainstChecks reports criteria and checks that have come apart.
//
// This is the invariant the registry cannot hold on its own, and the one that
// matters most. Two directions, both of which have a precedent in this fleet:
//
//   - A criterion naming a check that no longer exists scores full marks
//     forever, silently raising every score. Nothing in the registry notices,
//     because the registry is internally consistent.
//   - A check with no criterion is work being done and thrown away: the audit
//     finds a real defect and the report never mentions it. This is the
//     "undeclared metric" case, and the reason it has to be an error rather
//     than a warning is that adding a check is exactly when nobody is thinking
//     about the score.
//
// Call it from a test with the live check names, so adding a check to the
// engine fails the build until it is either scored or explicitly declared
// unscored.
func (r Registry) ValidateAgainstChecks(checkNames []string) error {
	known := map[string]bool{}
	for _, n := range checkNames {
		known[n] = true
	}
	fed := map[string]bool{}
	var problems []string
	for _, c := range r.Criteria {
		fed[c.Check] = true
		if !known[c.Check] {
			problems = append(problems, fmt.Sprintf(
				"criterion %q is fed by check %q, which does not exist — it would score full marks on every site", c.ID, c.Check))
		}
	}
	for _, n := range checkNames {
		if !fed[n] {
			problems = append(problems, fmt.Sprintf(
				"check %q feeds no criterion — its findings are computed and then dropped from the report", n))
		}
	}
	if len(problems) > 0 {
		sort.Strings(problems)
		return fmt.Errorf("criteria and checks have drifted:\n  - %s", strings.Join(problems, "\n  - "))
	}
	return nil
}

// ByCheck indexes the registry for scoring.
func (r Registry) ByCheck() map[string]Criterion {
	out := make(map[string]Criterion, len(r.Criteria))
	for _, c := range r.Criteria {
		out[c.Check] = c
	}
	return out
}

// Band returns the band describing a ratio.
func (r Registry) Band(ratio float64) Band {
	bands := make([]Band, len(r.Bands))
	copy(bands, r.Bands)
	sort.Slice(bands, func(i, j int) bool { return bands[i].MinRatio < bands[j].MinRatio })
	out := bands[0]
	for _, b := range bands {
		if ratio >= b.MinRatio {
			out = b
		}
	}
	return out
}

func containsAny(s string, subs []string) bool {
	for _, sub := range subs {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}
