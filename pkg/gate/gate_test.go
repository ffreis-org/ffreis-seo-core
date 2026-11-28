package gate

import (
	"sort"
	"strings"
	"testing"

	"github.com/ffreis-org/ffreis-seo-core/pkg/outputcheck"
	"github.com/ffreis-org/ffreis-seo-core/pkg/seorules"
)

// liveCheckNames asks the engine what checks it has, rather than restating a
// list beside the policy.
//
// advisor's equivalent wrote the list out by hand, so that adding a check could
// not satisfy the drift test by widening both sides of the comparison at once.
// That reasoning applies to a list maintained beside the *declaration*; here
// both sides are derived from the implementation — the suite the engine
// actually builds — while the policy remains the only thing written by hand. So
// adding a rule to seorules.Suite fails this test until the policy names it,
// which is the behaviour AGENTS.md requires and which a hand-written list only
// approximates.
func liveCheckNames(t *testing.T) []string {
	t.Helper()
	suite, err := seorules.Suite(seorules.Options{BaseURL: "https://example.com"})
	if err != nil {
		t.Fatalf("building the live suite: %v", err)
	}
	seen := map[string]bool{}
	var out []string
	add := func(name string) {
		if seen[name] {
			t.Errorf("check %q is registered twice in the suite", name)
			return
		}
		seen[name] = true
		out = append(out, name)
	}
	for _, rule := range suite.Rules {
		for _, check := range rule.Checks {
			add(check.Name())
		}
	}
	for _, corpus := range suite.Corpus {
		add(corpus.Name())
	}
	sort.Strings(out)
	return out
}

func TestDefaultPolicyIsValid(t *testing.T) {
	if err := Default().Validate(); err != nil {
		t.Fatalf("shipped policy is not valid: %v", err)
	}
}

// TestDefaultPolicyClassifiesEveryLiveCheck is the guard this package exists to
// hold, and the one that replaced advisor's. It is the test that an edit to
// pkg/seorules has to get past.
func TestDefaultPolicyClassifiesEveryLiveCheck(t *testing.T) {
	if err := Default().ValidateAgainstChecks(liveCheckNames(t)); err != nil {
		t.Fatalf("%v", err)
	}
}

// TestDriftIsDetectedInBothDirections proves the guard above is not vacuous.
func TestDriftIsDetectedInBothDirections(t *testing.T) {
	live := liveCheckNames(t)

	t.Run("a classified check that does not exist", func(t *testing.T) {
		p := Default()
		p.Classes["no_such_check"] = Blocking
		err := p.ValidateAgainstChecks(live)
		if err == nil || !strings.Contains(err.Error(), "does not exist") {
			t.Errorf("got %v, want a missing-check error", err)
		}
	})

	t.Run("a live check that is not classified", func(t *testing.T) {
		err := Default().ValidateAgainstChecks(append(live, "newly_added_check"))
		if err == nil || !strings.Contains(err.Error(), "is not classified") {
			t.Errorf("got %v, want an unclassified-check error", err)
		}
	})
}

// Every name seorules.Assessed can report must be a check the suite runs, or
// the two halves of the engine's own output disagree about what exists and the
// policy cannot be complete against both.
func TestAssessedNamesAreAllLiveChecks(t *testing.T) {
	live := map[string]bool{}
	for _, n := range liveCheckNames(t) {
		live[n] = true
	}
	// A corpus that exercises every conditional check as well as the
	// unconditional ones, so Assessed returns everything it can return. The
	// sitemap is part of that: it is the one input that is not a page.
	page := `<!doctype html><html lang="en"><head><title>t</title>` +
		`<link rel="alternate" hreflang="pt" href="https://example.com/pt/">` +
		`<script type="application/ld+json">{"@context":"https://schema.org","@type":"WebSite"}</script>` +
		`</head><body></body></html>`
	assessed := seorules.Assessed(
		[]outputcheck.Target{{Route: "/", Lang: "en", HTML: page}},
		seorules.Options{
			BaseURL: "https://example.com",
			Sitemap: []byte(`<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">` +
				`<url><loc>https://example.com/</loc></url></urlset>`),
		})
	if len(assessed) == 0 {
		t.Fatal("Assessed reported nothing for a corpus built to exercise everything")
	}
	for _, name := range assessed {
		if !live[name] {
			t.Errorf("Assessed reports %q, which the suite does not run", name)
		}
		if _, ok := Default().ClassOf(name); !ok {
			t.Errorf("Assessed reports %q, which the policy does not classify", name)
		}
	}
}

func TestTheShippedClassification(t *testing.T) {
	// Spelled out rather than loop-checked: this is the mapping derived from
	// the advisor registry at the split, and a change to any line of it is a
	// change to what fails somebody's build.
	want := map[string]Class{
		seorules.CheckMetaComplete:       Blocking,
		seorules.CheckCanonicalBelongs:   Blocking,
		seorules.CheckJSONLDValid:        Blocking,
		seorules.CheckHreflangReciprocal: Blocking,
		seorules.CheckSocialPreviewAsset: Advisory,
		// Blocking by exception, not by the derivation rule: it is a check
		// that already failed builds as Python, arriving late in Go. See the
		// package doc.
		seorules.CheckSitemapValid: Blocking,
		// Blocking by exception for a blunter reason: each detects a page
		// that has removed itself from the index outright, and there is no
		// reading of "advisory" that fits a page absent from search results.
		seorules.CheckIndexable:     Blocking,
		seorules.CheckCanonicalSelf: Blocking,
		seorules.CheckRobotsAllows:  Blocking,
	}
	p := Default()
	if len(p.Classes) != len(want) {
		t.Fatalf("policy classifies %d checks, want %d: %v", len(p.Classes), len(want), p.Names())
	}
	for name, class := range want {
		got, ok := p.ClassOf(name)
		if !ok {
			t.Errorf("%q is not classified", name)
			continue
		}
		if got != class {
			t.Errorf("%q is %s, want %s", name, got, class)
		}
	}
}

// Default must not hand out the policy everybody else is using.
func TestDefaultIsNotShared(t *testing.T) {
	first := Default()
	first.Classes[seorules.CheckCanonicalBelongs] = Advisory
	if class, _ := Default().ClassOf(seorules.CheckCanonicalBelongs); class != Blocking {
		t.Error("mutating one Default() reclassified the gate for every other caller")
	}
}

func TestValidateRejectsUnsoundPolicies(t *testing.T) {
	cases := []struct {
		name   string
		policy Policy
		want   string
	}{
		{"no checks", Policy{}, "classifies no checks"},
		{
			"empty check name",
			Policy{Classes: map[string]Class{"": Blocking, "a": Blocking}},
			"empty name",
		},
		{
			"a class that is neither",
			Policy{Classes: map[string]Class{"a": Blocking, "b": Class(7)}},
			"neither blocking nor advisory",
		},
		{
			"nothing blocks",
			Policy{Classes: map[string]Class{"a": Advisory, "b": Advisory}},
			"cannot fail",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.policy.Validate()
			if err == nil {
				t.Fatalf("validated an unsound policy")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error %q does not mention %q", err, tc.want)
			}
		})
	}
}

func finding(check, route string) outputcheck.Finding {
	return outputcheck.Finding{Rule: "r", Route: route, Lang: "en", Check: check, Message: "m"}
}

func TestVerdictSplitsFindingsAndLosesNone(t *testing.T) {
	findings := []outputcheck.Finding{
		finding(seorules.CheckCanonicalBelongs, "/"),
		finding(seorules.CheckSocialPreviewAsset, "/"),
		finding(seorules.CheckMetaComplete, "/about/"),
		finding(seorules.CheckSocialPreviewAsset, "/about/"),
	}
	v := Default().Verdict(findings)
	if len(v.Blocking) != 2 {
		t.Errorf("Blocking = %v, want 2 findings", v.Blocking)
	}
	if len(v.Advisory) != 2 {
		t.Errorf("Advisory = %v, want 2 findings", v.Advisory)
	}
	if len(v.Unclassified) != 0 {
		t.Errorf("Unclassified = %v, want none", v.Unclassified)
	}
	if total := len(v.Blocking) + len(v.Advisory) + len(v.Unclassified); total != len(findings) {
		t.Errorf("verdict holds %d of %d findings — one was dropped", total, len(findings))
	}
	if !v.Failed() {
		t.Error("a verdict with a blocking finding did not fail")
	}
}

// A site whose only findings are discretionary must pass the gate — the whole
// reason the two classes exist.
func TestAdvisoryFindingsAloneDoNotFail(t *testing.T) {
	v := Default().Verdict([]outputcheck.Finding{
		finding(seorules.CheckSocialPreviewAsset, "/"),
		finding(seorules.CheckSocialPreviewAsset, "/about/"),
	})
	if v.Failed() {
		t.Error("advisory findings failed the gate")
	}
	if len(v.Advisory) != 2 {
		t.Errorf("Advisory = %v", v.Advisory)
	}
}

func TestNoFindingsPasses(t *testing.T) {
	v := Default().Verdict(nil)
	if v.Failed() {
		t.Error("an empty verdict failed")
	}
	if v.UnclassifiedChecks() != nil {
		t.Errorf("UnclassifiedChecks = %v, want nil", v.UnclassifiedChecks())
	}
}

// An unclassified check is the enricher case: a check the engine never shipped,
// arriving at runtime from whoever ran Lighthouse. It must fail the gate and it
// must say so as drift rather than as a decided defect.
func TestUnclassifiedFindingsFailAndAreNamed(t *testing.T) {
	v := Default().Verdict([]outputcheck.Finding{
		finding("lighthouse_lcp", "/"),
		finding("lighthouse_lcp", "/about/"),
		finding("axe_contrast", "/"),
		finding(seorules.CheckSocialPreviewAsset, "/"),
	})
	if len(v.Blocking) != 0 {
		t.Errorf("Blocking = %v, want none — an unknown check is not a decided defect", v.Blocking)
	}
	if len(v.Unclassified) != 3 {
		t.Errorf("Unclassified = %v, want 3 findings", v.Unclassified)
	}
	if !v.Failed() {
		t.Error("an unclassified finding did not fail the gate — a renamed check would become a silent hole")
	}
	got := v.UnclassifiedChecks()
	want := []string{"axe_contrast", "lighthouse_lcp"}
	if len(got) != len(want) {
		t.Fatalf("UnclassifiedChecks = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("UnclassifiedChecks = %v, want %v", got, want)
		}
	}
}

func TestClassStrings(t *testing.T) {
	if Blocking.String() != "blocking" || Advisory.String() != "advisory" {
		t.Errorf("got %q and %q", Blocking, Advisory)
	}
	if got := Class(9).String(); got != "Class(9)" {
		t.Errorf("Class(9) = %q", got)
	}
}

func TestNamesAreSorted(t *testing.T) {
	got := Default().Names()
	if len(got) != len(Default().Classes) {
		t.Fatalf("Names = %v", got)
	}
	if !sort.StringsAreSorted(got) {
		t.Errorf("Names = %v, not sorted", got)
	}
	if empty := (Policy{}).Names(); len(empty) != 0 {
		t.Errorf("Names on a policy with no classes = %v", empty)
	}
}

func TestClassOfReportsWhetherItKnows(t *testing.T) {
	if _, ok := Default().ClassOf("nope"); ok {
		t.Error("ClassOf claimed to know an unknown check")
	}
	if class, ok := Default().ClassOf(seorules.CheckMetaComplete); !ok || class != Blocking {
		t.Errorf("ClassOf(meta_complete) = %s, %v", class, ok)
	}
}
