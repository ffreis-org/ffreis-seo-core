package advisor

import (
	"fmt"
	"sort"
	"strings"

	"github.com/ffreis-org/ffreis-seo-core/pkg/outputcheck"
)

// Input is what the audit produced, plus the one thing findings cannot convey.
type Input struct {
	// Findings are every finding from the engine run.
	Findings []outputcheck.Finding
	// Assessed names the checks that actually had something to judge.
	//
	// This field is the difference between an honest score and an inflated
	// one, and it exists because findings alone cannot distinguish "this was
	// checked and was fine" from "there was nothing here to check". A
	// single-language site produces no hreflang findings; so does a site whose
	// hreflang is perfect. Counting the first as a pass awards marks for
	// absent functionality, which quietly raises every score on the simplest
	// sites — the ones least able to tell that the number is wrong.
	//
	// The conventions gate in this module learned the same lesson the hard
	// way: an enabled rule that scanned zero files is an error there, not a
	// pass, because the two are indistinguishable in a log.
	Assessed []string
	// PagesAudited is reported alongside the score so a reader can see what
	// the estimate was computed over. A percentile over one page is not a
	// percentile.
	PagesAudited int
}

// Report is the full result. It carries paid-tier content; see [Report.Free]
// for the surface that may be shown before payment.
type Report struct {
	// CriteriaVersion is the registry version this score came from.
	CriteriaVersion string
	// Ratio is earned over applicable weight, in 0..1.
	Ratio float64
	// Score is Ratio as a 0..100 integer, which is the form a reader expects.
	Score int
	// Band is the hedged description of Ratio.
	Band Band
	// PagesAudited is carried through from the input.
	PagesAudited int
	// EarnedWeight and ApplicableWeight are the score's numerator and
	// denominator, published rather than hidden so the number is checkable.
	EarnedWeight, ApplicableWeight int
	// Items are the ranked findings, heaviest first.
	Items []Item
	// Discretionary are items the owner may reasonably decline. They are
	// listed and never scored.
	Discretionary []Item
	// NotAssessed names criteria nothing in this site exercised. They are
	// excluded from the denominator and surfaced by name, because a reader who
	// cannot see what was skipped cannot tell a narrow audit from a clean one.
	NotAssessed []string
	// Withheld is true when fewer than Registry.MinSample scored criteria were
	// assessed. Score, Ratio and Band are then zero and must not be shown —
	// see WithheldReason for what to show instead.
	Withheld bool
	// WithheldReason says why, in words a reader can act on. Non-empty exactly
	// when Withheld.
	WithheldReason string
	// CriteriaAssessed is the ratio's sample size: how many scored criteria had
	// something to judge. Published because a share without its n invites the
	// question "out of what?" and should answer it on the surface.
	CriteriaAssessed int
	// Unscored names checks that produced findings but match no criterion.
	// In a validated registry this is always empty; it is reported rather than
	// dropped so that a registry which has drifted says so in its own output.
	Unscored []string
}

// Item is one recommendation.
type Item struct {
	CriterionID string
	Title       string
	Kind        Kind
	Weight      int
	// Opportunity is the hedged consequence. Free tier.
	Opportunity string
	// Fix is the concrete remedy. Paid tier.
	Fix string
	// AskPrompt is a ready-to-paste prompt for working the item with an
	// assistant. Paid tier.
	AskPrompt string
	// Routes are the affected pages, sorted, capped by [maxRoutesPerItem].
	Routes []string
	// RoutesAffected is the true count, which may exceed len(Routes).
	RoutesAffected int
	// Examples are up to [maxExamplesPerItem] verbatim findings, so a reader
	// sees the actual defect rather than a paraphrase. Paid tier.
	Examples []string
}

const (
	maxRoutesPerItem   = 25
	maxExamplesPerItem = 3
)

// FreeReport is the pre-payment surface.
//
// It is a separate type rather than a flag on [Report] because the paid fields
// must be structurally absent, not merely unset. A boolean that one call site
// forgets to check leaks the thing being sold; a type with no Fix field cannot.
type FreeReport struct {
	CriteriaVersion string
	Score           int
	Band            Band
	PagesAudited    int
	Disclaimer      string
	// Withheld mirrors [Report.Withheld]. When true, Score and Band are zero
	// and WithheldReason is what the surface must show in their place. The free
	// tier is the surface most likely to render a bare number, so it carries
	// the flag rather than relying on a caller to have checked the full report.
	Withheld       bool
	WithheldReason string
	// Headlines are the titles and hedged opportunities only — what is wrong
	// in broad terms, with no remedy.
	Headlines []FreeHeadline
	// ItemsWithheld is how many recommendations the full report adds.
	ItemsWithheld int
	// CriteriaAssessed and CriteriaTotal let a reader see the denominator
	// before paying, so the score is not a bare number.
	CriteriaAssessed, CriteriaTotal int
}

// FreeHeadline is one broad statement with no fix attached.
type FreeHeadline struct {
	Title          string
	Opportunity    string
	RoutesAffected int
}

// Disclaimer is the standing statement attached to every free report.
//
// It names what the score is computed from and, more importantly, what it is
// not computed from. Keeping it in one exported constant rather than in page
// copy means the claim cannot be softened in one surface and not another.
const Disclaimer = "This score is an estimate derived from structural checks on the pages submitted. " +
	"It does not measure your search rankings, traffic, impressions or competitors, and it cannot: " +
	"none of those are visible in the HTML. Addressing what it lists may make a page easier to " +
	"index, describe and share correctly, which is a precondition for being found rather than a " +
	"cause of it. No outcome is promised."

// maxFreeHeadlines caps the free tier. Three is enough to show the audit found
// real, specific things, and few enough that the full report remains the
// product rather than a formality.
const maxFreeHeadlines = 3

// Free derives the pre-payment surface from a full report.
func (r Report) Free() FreeReport {
	n := min(len(r.Items), maxFreeHeadlines)
	heads := make([]FreeHeadline, 0, n)
	for _, it := range r.Items[:n] {
		heads = append(heads, FreeHeadline{
			Title:          it.Title,
			Opportunity:    it.Opportunity,
			RoutesAffected: it.RoutesAffected,
		})
	}
	return FreeReport{
		CriteriaVersion:  r.CriteriaVersion,
		Score:            r.Score,
		Band:             r.Band,
		PagesAudited:     r.PagesAudited,
		Disclaimer:       Disclaimer,
		Withheld:         r.Withheld,
		WithheldReason:   r.WithheldReason,
		Headlines:        heads,
		ItemsWithheld:    len(r.Items) + len(r.Discretionary) - n,
		CriteriaAssessed: r.CriteriaAssessed,
		CriteriaTotal:    countScoredIn(r),
	}
}

// countScoredIn recovers how many scored criteria existed, from what the
// report carries. Assessed + NotAssessed is the whole scored set.
func countScoredIn(r Report) int {
	return r.CriteriaAssessed + len(r.NotAssessed)
}

// Score computes the report.
//
// A criterion scores all of its weight when assessed and unviolated, none when
// violated, and is excluded from both numerator and denominator when nothing
// exercised it. Partial credit is deliberately not offered: "three of your
// forty pages lack a description" is a fact the item already carries, and
// folding it into a fraction would make the headline number depend on how a
// site happens to be paginated.
func Score(reg Registry, in Input) (Report, error) {
	if err := reg.Validate(); err != nil {
		return Report{}, fmt.Errorf("criteria registry is not valid: %w", err)
	}

	byCheck := reg.ByCheck()
	assessed := map[string]bool{}
	for _, c := range in.Assessed {
		assessed[c] = true
	}

	type agg struct {
		routes   map[string]bool
		examples []string
	}
	violations := map[string]*agg{}
	var unscored []string
	unscoredSeen := map[string]bool{}

	for _, f := range in.Findings {
		crit, ok := byCheck[f.Check]
		if !ok {
			if !unscoredSeen[f.Check] {
				unscoredSeen[f.Check] = true
				unscored = append(unscored, f.Check)
			}
			continue
		}
		a := violations[crit.ID]
		if a == nil {
			a = &agg{routes: map[string]bool{}}
			violations[crit.ID] = a
		}
		a.routes[f.Route] = true
		if len(a.examples) < maxExamplesPerItem {
			a.examples = append(a.examples, f.Message)
		}
	}

	var (
		earned, applicable int
		assessedCount      int
		items, discretion  []Item
		notAssessed        []string
	)
	for _, c := range reg.Criteria {
		violated := violations[c.ID] != nil

		// A criterion is excluded only when nothing exercised it. A criterion
		// that produced findings was plainly exercised, whatever the caller
		// reported — trusting the flag over the evidence would let a caller
		// hide its own failures by omitting the check name.
		if !assessed[c.Check] && !violated {
			if c.Kind == Defect {
				notAssessed = append(notAssessed, c.ID)
			}
			continue
		}

		if c.Kind == Defect {
			applicable += c.Weight
			assessedCount++
			if !violated {
				earned += c.Weight
				continue
			}
		} else if !violated {
			continue
		}

		a := violations[c.ID]
		routes := sortedSet(a.routes)
		item := Item{
			CriterionID:    c.ID,
			Title:          c.Title,
			Kind:           c.Kind,
			Weight:         c.Weight,
			Opportunity:    c.Opportunity,
			Fix:            c.Fix,
			AskPrompt:      c.AskPrompt,
			RoutesAffected: len(routes),
			Examples:       a.examples,
		}
		if len(routes) > maxRoutesPerItem {
			item.Routes = routes[:maxRoutesPerItem]
		} else {
			item.Routes = routes
		}
		if c.Kind == Discretionary {
			discretion = append(discretion, item)
		} else {
			items = append(items, item)
		}
	}

	rank(items)
	rank(discretion)
	sort.Strings(notAssessed)
	sort.Strings(unscored)

	report := Report{
		CriteriaVersion:  reg.Version,
		PagesAudited:     in.PagesAudited,
		EarnedWeight:     earned,
		ApplicableWeight: applicable,
		CriteriaAssessed: assessedCount,
		Items:            items,
		Discretionary:    discretion,
		NotAssessed:      notAssessed,
		Unscored:         unscored,
	}

	// Below the floor there is no score to publish. Reporting 0 would read as a
	// terrible site and 1 as a perfect one; both are fabrications, and this
	// package shipped the second one — a bare Input scored 100 and drew the band
	// "little room for improvement found" out of nothing at all.
	//
	// The recommendations are still returned. What is withheld is the single
	// number a reader would otherwise act on, not the findings behind it.
	if assessedCount < reg.MinSample {
		report.Withheld = true
		report.WithheldReason = fmt.Sprintf(
			"Only %d of the %d scored criteria could be assessed on what was submitted, which is below the %d needed for a score to mean anything. The recommendations below still stand; the score is withheld rather than guessed.",
			assessedCount, countScored(reg), reg.MinSample)
		return report, nil
	}

	ratio := float64(earned) / float64(applicable)
	report.Ratio = ratio
	report.Score = int(ratio*100 + 0.5)
	report.Band = reg.Band(ratio)
	return report, nil
}

func countScored(reg Registry) int {
	n := 0
	for _, c := range reg.Criteria {
		if c.Kind == Defect {
			n++
		}
	}
	return n
}

// rank orders recommendations by what to do first: heaviest criterion, then
// widest blast radius, then by ID so the order is stable across runs of the
// same site.
func rank(items []Item) {
	sort.Slice(items, func(i, j int) bool {
		if items[i].Weight != items[j].Weight {
			return items[i].Weight > items[j].Weight
		}
		if items[i].RoutesAffected != items[j].RoutesAffected {
			return items[i].RoutesAffected > items[j].RoutesAffected
		}
		return items[i].CriterionID < items[j].CriterionID
	})
}

// AskPromptFor renders an item's prompt with the site's own context
// substituted, so a reader can paste it without editing.
//
// The prompt deliberately invites the assistant to disagree. Several
// recommendations here are only sometimes worth taking, and a prompt that
// assumes the change is correct would walk a reader into edits their site did
// not need — which is the failure the discretionary/defect split exists to
// prevent, carried through to the one surface where a reader acts alone.
func (it Item) AskPromptFor(siteURL string) string {
	var b strings.Builder
	b.WriteString(it.AskPrompt)
	b.WriteString("\n\nContext from an automated audit of ")
	if siteURL == "" {
		b.WriteString("my site")
	} else {
		b.WriteString(siteURL)
	}
	b.WriteString(":\n")
	fmt.Fprintf(&b, "- Finding: %s\n", it.Title)
	fmt.Fprintf(&b, "- Pages affected: %d\n", it.RoutesAffected)
	if len(it.Routes) > 0 {
		fmt.Fprintf(&b, "- Example pages: %s\n", strings.Join(it.Routes[:min(len(it.Routes), 5)], ", "))
	}
	for _, ex := range it.Examples {
		fmt.Fprintf(&b, "- Detail: %s\n", ex)
	}
	b.WriteString("\nTell me whether this is worth changing for my situation before telling me how. " +
		"If it is not worth it, say so and why.")
	return b.String()
}

func sortedSet(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
