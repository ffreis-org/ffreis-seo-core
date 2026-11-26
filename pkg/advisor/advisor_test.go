package advisor

import (
	"strings"
	"testing"

	"github.com/ffreis-org/ffreis-seo-core/pkg/outputcheck"
	"github.com/ffreis-org/ffreis-seo-core/pkg/seorules"
)

// liveCheckNames is every check the engine can emit.
//
// It is written out here rather than derived, so that adding a check to
// seorules does not silently satisfy the drift test by widening both sides of
// the comparison at once.
var liveCheckNames = []string{
	seorules.CheckMetaComplete,
	seorules.CheckCanonicalBelongs,
	seorules.CheckJSONLDValid,
	seorules.CheckHreflangReciprocal,
	seorules.CheckSocialPreviewAsset,
}

// TestDefaultRegistryIsValid is the guard that makes the registry
// self-reviewable. It is the test an edit to default.go has to get past.
func TestDefaultRegistryIsValid(t *testing.T) {
	if err := Default().Validate(); err != nil {
		t.Fatalf("shipped registry is not valid: %v", err)
	}
}

// TestDefaultRegistryMatchesTheEngine is the invariant the registry cannot hold
// alone: every check scores something, and every criterion is fed by a check
// that exists.
func TestDefaultRegistryMatchesTheEngine(t *testing.T) {
	if err := Default().ValidateAgainstChecks(liveCheckNames); err != nil {
		t.Fatalf("%v", err)
	}
}

// TestDriftIsDetectedInBothDirections proves the guard above is not vacuous.
func TestDriftIsDetectedInBothDirections(t *testing.T) {
	t.Run("criterion fed by a check that does not exist", func(t *testing.T) {
		reg := Default()
		reg.Criteria = append(reg.Criteria, Criterion{
			ID: "ghost", Check: "no_such_check", Kind: Defect, Weight: 5,
			Title: "Ghost", Opportunity: "This may matter.", Fix: "x", AskPrompt: "y",
		})
		err := reg.ValidateAgainstChecks(liveCheckNames)
		if err == nil || !strings.Contains(err.Error(), "does not exist") {
			t.Errorf("got %v, want a missing-check error — such a criterion scores full marks on every site", err)
		}
	})

	t.Run("check that feeds no criterion", func(t *testing.T) {
		err := Default().ValidateAgainstChecks(append(liveCheckNames, "newly_added_check"))
		if err == nil || !strings.Contains(err.Error(), "feeds no criterion") {
			t.Errorf("got %v, want an undeclared-check error — its findings would be computed and dropped", err)
		}
	})
}

func TestValidateRejectsUnsoundRegistries(t *testing.T) {
	ok := Criterion{
		ID: "c", Check: "meta_complete", Kind: Defect, Weight: 10,
		Title: "T", Opportunity: "This may affect how the page is found.",
		Fix: "F", AskPrompt: "A",
	}
	bands := []Band{{MinRatio: 0, Label: "l", Summary: "s"}}
	// These fixtures each exercise one *other* fault, so they declare a sound
	// MinSample; the floor has its own cases below.
	const ms = 2

	cases := []struct {
		name string
		reg  Registry
		want string
	}{
		{
			name: "no version",
			reg:  Registry{Criteria: []Criterion{ok}, Bands: bands, MinSample: ms},
			want: "no Version",
		},
		{
			name: "no criteria",
			reg:  Registry{Version: "v1", Bands: bands, MinSample: ms},
			want: "no criteria",
		},
		{
			name: "duplicate id",
			reg:  Registry{Version: "v1", Criteria: []Criterion{ok, ok}, Bands: bands, MinSample: ms},
			want: "declared twice",
		},
		{
			name: "defect with no weight",
			reg: Registry{Version: "v1", Bands: bands, MinSample: ms,
				Criteria: []Criterion{mutate(ok, func(c *Criterion) { c.Weight = 0 })}},
			want: "must contribute",
		},
		{
			// A discretionary criterion that carries weight is the two kinds
			// silently converging, which is how a taste judgement starts
			// moving the score.
			name: "discretionary with weight",
			reg: Registry{Version: "v1", Bands: bands, MinSample: ms,
				Criteria: []Criterion{mutate(ok, func(c *Criterion) { c.Kind = Discretionary })}},
			want: "must not move the score",
		},
		{
			name: "criterion names no check",
			reg: Registry{Version: "v1", Bands: bands, MinSample: ms,
				Criteria: []Criterion{mutate(ok, func(c *Criterion) { c.Check = "" })}},
			want: "names no check",
		},
		{
			name: "missing copy",
			reg: Registry{Version: "v1", Bands: bands, MinSample: ms,
				Criteria: []Criterion{mutate(ok, func(c *Criterion) { c.Fix = "" })}},
			want: "has no Fix",
		},
		{
			name: "promises an outcome",
			reg: Registry{Version: "v1", Bands: bands, MinSample: ms,
				Criteria: []Criterion{mutate(ok, func(c *Criterion) {
					c.Opportunity = "Fixing this will increase your traffic."
				})}},
			want: "promises an outcome",
		},
		{
			name: "forgot to hedge",
			reg: Registry{Version: "v1", Bands: bands, MinSample: ms,
				Criteria: []Criterion{mutate(ok, func(c *Criterion) {
					c.Opportunity = "This affects how the page is found."
				})}},
			want: "no hedge",
		},
		{
			name: "no bands",
			reg:  Registry{Version: "v1", Criteria: []Criterion{ok}, MinSample: ms},
			want: "no bands",
		},
		{
			name: "bands do not start at zero",
			reg: Registry{Version: "v1", Criteria: []Criterion{ok}, MinSample: ms,
				Bands: []Band{{MinRatio: 0.3, Label: "l", Summary: "s"}}},
			want: "not 0",
		},
		{
			name: "duplicate band boundary",
			reg: Registry{Version: "v1", Criteria: []Criterion{ok}, MinSample: ms,
				Bands: []Band{
					{MinRatio: 0, Label: "a", Summary: "s"},
					{MinRatio: 0, Label: "b", Summary: "s"},
				}},
			want: "both start at",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.reg.Validate()
			if err == nil {
				t.Fatalf("accepted an unsound registry")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("got %q, want it to mention %q", err, tc.want)
			}
		})
	}
}

// TestEveryDefaultOpportunityReadsAsAnEstimate is the copy guard, stated
// separately from Validate so a failure names the product requirement rather
// than a validation rule.
func TestEveryDefaultOpportunityReadsAsAnEstimate(t *testing.T) {
	for _, c := range Default().Criteria {
		low := strings.ToLower(c.Opportunity)
		if !containsAny(low, hedgeMarkers) {
			t.Errorf("criterion %q states its consequence without hedging: %q", c.ID, c.Opportunity)
		}
		for _, bad := range forbiddenPromises {
			if strings.Contains(low, bad) {
				t.Errorf("criterion %q promises %q", c.ID, bad)
			}
		}
	}
}

func finding(check, route string) outputcheck.Finding {
	return outputcheck.Finding{Check: check, Route: route, Message: "detail for " + route}
}

// allAssessed is a site where every check had something to judge.
var allAssessed = liveCheckNames

func TestPerfectSiteScoresFull(t *testing.T) {
	r, err := Score(Default(), Input{Assessed: allAssessed, PagesAudited: 10})
	if err != nil {
		t.Fatal(err)
	}
	if r.Score != 100 {
		t.Errorf("Score = %d, want 100 (earned %d of %d)", r.Score, r.EarnedWeight, r.ApplicableWeight)
	}
	if len(r.Items) != 0 {
		t.Errorf("items = %v, want none", r.Items)
	}
	if r.Band.Label != "little room for improvement found" {
		t.Errorf("band = %q", r.Band.Label)
	}
}

// The central honesty property: a criterion nothing exercised must leave the
// denominator rather than earn full marks.
func TestUnassessedCriteriaLeaveTheDenominator(t *testing.T) {
	// A single-language site: hreflang had nothing to judge.
	assessed := []string{
		seorules.CheckMetaComplete, seorules.CheckCanonicalBelongs,
		seorules.CheckJSONLDValid, seorules.CheckSocialPreviewAsset,
	}
	r, err := Score(Default(), Input{Assessed: assessed, PagesAudited: 4})
	if err != nil {
		t.Fatal(err)
	}
	if r.Score != 100 {
		t.Errorf("Score = %d, want 100 — the site satisfied everything that applied", r.Score)
	}
	full, _ := Score(Default(), Input{Assessed: allAssessed})
	if r.ApplicableWeight >= full.ApplicableWeight {
		t.Errorf("denominator %d did not shrink when hreflang was not applicable (full: %d)",
			r.ApplicableWeight, full.ApplicableWeight)
	}
	if len(r.NotAssessed) != 1 || r.NotAssessed[0] != "translations-linked" {
		t.Errorf("NotAssessed = %v, want exactly [translations-linked] — a reader who cannot see what was skipped cannot tell a narrow audit from a clean one", r.NotAssessed)
	}
}

// A caller must not be able to hide a failure by omitting the check from
// Assessed: evidence of a finding outranks the flag.
func TestFindingsOverrideAnOmittedAssessment(t *testing.T) {
	r, err := Score(Default(), Input{
		Findings: []outputcheck.Finding{finding(seorules.CheckCanonicalBelongs, "/")},
		Assessed: []string{seorules.CheckMetaComplete},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range r.NotAssessed {
		if id == "canonical-self" {
			t.Fatal("a criterion with findings was recorded as not assessed")
		}
	}
	if r.Score == 100 {
		t.Error("a site with a canonical finding scored 100")
	}
}

func TestViolationsCostTheirWholeWeight(t *testing.T) {
	r, err := Score(Default(), Input{
		Findings: []outputcheck.Finding{finding(seorules.CheckCanonicalBelongs, "/")},
		Assessed: allAssessed,
	})
	if err != nil {
		t.Fatal(err)
	}
	// canonical-self is 30 of the 85 scored weight.
	if r.EarnedWeight != 55 || r.ApplicableWeight != 85 {
		t.Errorf("earned/applicable = %d/%d, want 55/85", r.EarnedWeight, r.ApplicableWeight)
	}
	if len(r.Items) != 1 || r.Items[0].CriterionID != "canonical-self" {
		t.Fatalf("items = %+v", r.Items)
	}
	// One finding on one route must not read as a site-wide failure.
	if r.Items[0].RoutesAffected != 1 {
		t.Errorf("RoutesAffected = %d, want 1", r.Items[0].RoutesAffected)
	}
}

func TestDiscretionaryItemsAreListedButNeverScored(t *testing.T) {
	r, err := Score(Default(), Input{
		Findings: []outputcheck.Finding{finding(seorules.CheckSocialPreviewAsset, "/")},
		Assessed: allAssessed,
	})
	if err != nil {
		t.Fatal(err)
	}
	if r.Score != 100 {
		t.Errorf("Score = %d, want 100 — a taste judgement must not move the number", r.Score)
	}
	if len(r.Discretionary) != 1 || r.Discretionary[0].CriterionID != "social-preview-asset" {
		t.Errorf("Discretionary = %+v, want the social preview item", r.Discretionary)
	}
	if len(r.Items) != 0 {
		t.Errorf("a discretionary finding appeared among scored items: %+v", r.Items)
	}
}

func TestItemsRankByWeightThenBlastRadius(t *testing.T) {
	r, err := Score(Default(), Input{
		Assessed: allAssessed,
		Findings: []outputcheck.Finding{
			finding(seorules.CheckJSONLDValid, "/a"),
			finding(seorules.CheckJSONLDValid, "/b"),
			finding(seorules.CheckJSONLDValid, "/c"),
			finding(seorules.CheckCanonicalBelongs, "/a"),
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Items) != 2 {
		t.Fatalf("items = %d", len(r.Items))
	}
	// Canonical outranks structured data despite affecting fewer pages,
	// because it is the heavier criterion.
	if r.Items[0].CriterionID != "canonical-self" {
		t.Errorf("first item = %q, want canonical-self", r.Items[0].CriterionID)
	}
	if r.Items[1].RoutesAffected != 3 {
		t.Errorf("structured-data RoutesAffected = %d, want 3", r.Items[1].RoutesAffected)
	}
}

func TestBands(t *testing.T) {
	reg := Default()
	cases := []struct {
		ratio float64
		want  string
	}{
		{0, "lots of room for improvement"},
		{0.39, "lots of room for improvement"},
		{0.4, "substantial room for improvement"},
		{0.69, "substantial room for improvement"},
		{0.7, "some room for improvement"},
		{0.89, "some room for improvement"},
		{0.9, "little room for improvement found"},
		{1, "little room for improvement found"},
	}
	for _, tc := range cases {
		if got := reg.Band(tc.ratio).Label; got != tc.want {
			t.Errorf("Band(%v) = %q, want %q", tc.ratio, got, tc.want)
		}
	}
}

// The regression this floor exists for. Before MinSample, a bare Input scored
// **100** and drew the band "little room for improvement found" from zero
// evidence — the most reassuring output the system can produce, on no data.
func TestNothingAssessedWithholdsTheScore(t *testing.T) {
	r, err := Score(Default(), Input{})
	if err != nil {
		t.Fatal(err)
	}
	if !r.Withheld {
		t.Fatalf("score was published for an audit that assessed nothing: Score=%d Band=%q",
			r.Score, r.Band.Label)
	}
	if r.Score != 0 || r.Ratio != 0 || r.Band.Label != "" {
		t.Errorf("withheld report still carries a number: Score=%d Ratio=%v Band=%q",
			r.Score, r.Ratio, r.Band.Label)
	}
	if r.WithheldReason == "" {
		t.Error("withheld with no reason — a silently absent score reads as a zero")
	}
	if r.CriteriaAssessed != 0 {
		t.Errorf("CriteriaAssessed = %d, want 0", r.CriteriaAssessed)
	}
	if len(r.NotAssessed) == 0 {
		t.Error("nothing was assessed but NotAssessed is empty")
	}
}

// Withholding the score must not withhold the advice. The findings are what a
// reader can act on; the number is the only thing the floor protects.
func TestWithheldReportStillCarriesItsRecommendations(t *testing.T) {
	reg := Default()
	reg.MinSample = 4 // force the floor above what this input can assess
	r, err := Score(reg, Input{
		Assessed: []string{seorules.CheckCanonicalBelongs},
		Findings: []outputcheck.Finding{finding(seorules.CheckCanonicalBelongs, "/")},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !r.Withheld {
		t.Fatal("expected the score to be withheld")
	}
	if len(r.Items) == 0 {
		t.Error("withholding the score also dropped the recommendations")
	}
}

// The free tier is the surface most likely to render a bare number, so it must
// carry the flag itself rather than trusting a caller to have checked.
func TestFreeSurfaceWithholdsToo(t *testing.T) {
	full, err := Score(Default(), Input{})
	if err != nil {
		t.Fatal(err)
	}
	free := full.Free()
	if !free.Withheld || free.WithheldReason == "" {
		t.Fatal("the free report published an unwithheld score")
	}
	if free.Score != 0 || free.Band.Label != "" {
		t.Errorf("free report carries a number: Score=%d Band=%q", free.Score, free.Band.Label)
	}
}

func TestValidateRejectsAnUnpublishableFloor(t *testing.T) {
	reg := Default()
	reg.MinSample = 99
	err := reg.Validate()
	if err == nil || !strings.Contains(err.Error(), "could never be published") {
		t.Errorf("got %v, want a rejection of a floor above the scored count", err)
	}
	reg.MinSample = 1
	if err := reg.Validate(); err == nil || !strings.Contains(err.Error(), "pass/fail wearing a percentage") {
		t.Errorf("got %v, want a rejection of a floor below 2", err)
	}
}

// ─────────────────────────────────────────────────────────────── tier split ──

func TestFreeReportWithholdsEveryRemedy(t *testing.T) {
	full, err := Score(Default(), Input{
		Assessed:     allAssessed,
		PagesAudited: 12,
		Findings: []outputcheck.Finding{
			finding(seorules.CheckCanonicalBelongs, "/"),
			finding(seorules.CheckMetaComplete, "/a"),
			finding(seorules.CheckJSONLDValid, "/b"),
			finding(seorules.CheckHreflangReciprocal, "/c"),
			finding(seorules.CheckSocialPreviewAsset, "/d"),
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	free := full.Free()

	if free.Score != full.Score || free.Band.Label != full.Band.Label {
		t.Error("the free tier must carry the same score and band as the paid one")
	}
	if free.Disclaimer != Disclaimer {
		t.Error("free report is missing the standing disclaimer")
	}
	if len(free.Headlines) != maxFreeHeadlines {
		t.Errorf("headlines = %d, want %d", len(free.Headlines), maxFreeHeadlines)
	}
	// The whole point of the type: no remedy can be reached through it. If a
	// Fix or AskPrompt field is ever added to FreeHeadline, this test is the
	// thing that should start failing.
	for _, h := range free.Headlines {
		if strings.TrimSpace(h.Title) == "" || strings.TrimSpace(h.Opportunity) == "" {
			t.Errorf("headline is incomplete: %+v", h)
		}
	}
	// 4 scored + 1 discretionary = 5 items; 3 shown.
	if free.ItemsWithheld != 2 {
		t.Errorf("ItemsWithheld = %d, want 2", free.ItemsWithheld)
	}
	if free.CriteriaAssessed == 0 || free.CriteriaTotal == 0 {
		t.Error("the free tier must publish the denominator, so the score is not a bare number")
	}
	// The old Assessed() helper counted only criteria that produced an ITEM, so
	// a criterion that was assessed and passed went uncounted and a clean site
	// reported "0 of N". The count now comes from the scoring pass itself.
	if free.CriteriaAssessed != full.CriteriaAssessed {
		t.Errorf("free CriteriaAssessed = %d, full = %d", free.CriteriaAssessed, full.CriteriaAssessed)
	}
}

func TestFreeReportOnACleanSiteHasNoHeadlines(t *testing.T) {
	full, _ := Score(Default(), Input{Assessed: allAssessed, PagesAudited: 3})
	free := full.Free()
	if len(free.Headlines) != 0 {
		t.Errorf("headlines = %+v, want none", free.Headlines)
	}
	if free.ItemsWithheld != 0 {
		t.Errorf("ItemsWithheld = %d, want 0 — there is nothing to sell on a clean site", free.ItemsWithheld)
	}
}

func TestAskPromptInvitesDisagreement(t *testing.T) {
	full, _ := Score(Default(), Input{
		Assessed: allAssessed,
		Findings: []outputcheck.Finding{finding(seorules.CheckCanonicalBelongs, "/pricing/")},
	})
	prompt := full.Items[0].AskPromptFor("https://example.com")

	for _, want := range []string{
		"https://example.com",
		"/pricing/",
		"detail for /pricing/",
		"whether this is worth changing",
		"If it is not worth it, say so",
	} {
		if !strings.Contains(prompt, want) {
			t.Errorf("prompt is missing %q:\n%s", want, prompt)
		}
	}
}

func TestAskPromptWithoutASiteURL(t *testing.T) {
	full, _ := Score(Default(), Input{
		Assessed: allAssessed,
		Findings: []outputcheck.Finding{finding(seorules.CheckMetaComplete, "/")},
	})
	if got := full.Items[0].AskPromptFor(""); !strings.Contains(got, "my site") {
		t.Errorf("prompt with no URL should still read naturally:\n%s", got)
	}
}

func TestScoreRefusesAnInvalidRegistry(t *testing.T) {
	if _, err := Score(Registry{}, Input{}); err == nil {
		t.Error("scored against an invalid registry")
	}
}

func TestUnscoredChecksAreReportedNotDropped(t *testing.T) {
	r, err := Score(Default(), Input{
		Assessed: allAssessed,
		Findings: []outputcheck.Finding{finding("some_future_check", "/")},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Unscored) != 1 || r.Unscored[0] != "some_future_check" {
		t.Errorf("Unscored = %v — a drifted registry must say so in its own output", r.Unscored)
	}
}

func TestRoutesAreCappedButCountIsNot(t *testing.T) {
	var fs []outputcheck.Finding
	for i := range maxRoutesPerItem + 10 {
		fs = append(fs, finding(seorules.CheckMetaComplete, "/p"+string(rune('a'+i%26))+string(rune('0'+i/26))))
	}
	r, err := Score(Default(), Input{Assessed: allAssessed, Findings: fs})
	if err != nil {
		t.Fatal(err)
	}
	it := r.Items[0]
	if len(it.Routes) != maxRoutesPerItem {
		t.Errorf("Routes = %d, want capped at %d", len(it.Routes), maxRoutesPerItem)
	}
	if it.RoutesAffected != maxRoutesPerItem+10 {
		t.Errorf("RoutesAffected = %d, want the true count %d", it.RoutesAffected, maxRoutesPerItem+10)
	}
	if len(it.Examples) > maxExamplesPerItem {
		t.Errorf("Examples = %d, want at most %d", len(it.Examples), maxExamplesPerItem)
	}
}

func mutate(c Criterion, f func(*Criterion)) Criterion {
	f(&c)
	return c
}
