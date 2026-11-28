package seorules

import (
	"sort"
	"strings"
	"testing"

	"github.com/ffreis-org/ffreis-seo-core/pkg/outputcheck"
)

// Fuzzing the corpus walk.
//
// Four of the five checks look at one page, and a fuzz target over one page
// would be a slower copy of FuzzTokenizeAndHeadAccessors. What is only here is
// reasoning *across* pages: the hreflang reciprocity graph builds three maps
// keyed by normalised route and then walks every annotated page's language set
// against them, and the canonical check compares against a base URL. Those are
// where a malformed graph could dereference nothing, or where the comparison
// could turn quadratic. So the fuzz input is a whole corpus.
//
// The encoding is one page per "\n===\n"-separated chunk, with the chunk's
// first line read as "route|lang" and the rest as HTML. It is a text format on
// purpose: the mutator keeps short literal separators alive, so a seed
// describing a reciprocal pair stays a corpus of two pages for many generations
// rather than collapsing into one page of noise on the first flip.
//
// Suite is given a fixed, valid base URL. Its refusal to build without one is
// deliberate — a canonical check with no base URL can only ask whether the
// value looks like a URL, which passes a page canonicalised to a staging host —
// so the refusal is asserted once, in TestSuiteRequiresUsableBaseURL, and not
// weakened here to widen the search.
//
// Asserted for any corpus: no panic; every finding names a rule, a check and a
// message, and attributes itself to a route and language that were actually in
// the input; Assessed returns a sorted subset of the declared check names and
// never names a check for a corpus that cannot exercise it; and both are
// deterministic, which matters because three of the intermediate structures are
// maps and a report that reorders between runs cannot be diffed.

const (
	fuzzBaseURL = "https://example.com"
	pageSep     = "\n===\n"

	maxFuzzCorpusBytes = 32 << 10
	maxFuzzCorpusPages = 64
)

func FuzzCorpusChecks(f *testing.F) {
	f.Add("")
	f.Add("/|en\n<html><head><title>t</title></head></html>")

	f.Fuzz(func(t *testing.T, raw string) {
		if len(raw) > maxFuzzCorpusBytes {
			t.Skip("larger than maxFuzzCorpusBytes")
		}
		// Owned by htmlscan's TestTokenizeMisreadsADocumentWhoseLowercaseIsADifferentLength:
		// every page here is tokenized, and a document whose lowercase is a
		// different length makes the tokenizer index out of range. Quarantined
		// so this target explores the graph rather than re-finding that.
		// REMOVE with the fix.
		targets := decodeCorpus(raw)
		if len(targets) > maxFuzzCorpusPages {
			t.Skip("more than maxFuzzCorpusPages pages")
		}

		opts := Options{BaseURL: fuzzBaseURL}
		suite, err := Suite(opts)
		if err != nil {
			t.Fatalf("Suite refused a valid base URL: %v", err)
		}

		findings := suite.Run(targets)
		assertFindings(t, targets, findings)

		assessed := Assessed(targets, opts)
		assertAssessed(t, targets, assessed)

		if again := suite.Run(targets); !sameFindings(findings, again) {
			t.Fatalf("Suite.Run is not deterministic over %d pages", len(targets))
		}
		if again := Assessed(targets, opts); strings.Join(again, ",") != strings.Join(assessed, ",") {
			t.Fatalf("Assessed is not deterministic: %v then %v", assessed, again)
		}
	})
}

// decodeCorpus turns the fuzz string into pages.
//
// It is deliberately total: any input decodes to some corpus rather than being
// rejected, because a decoder that skips malformed input would hand the checks
// only the shapes it already understood.
func decodeCorpus(raw string) []outputcheck.Target {
	if raw == "" {
		return nil
	}
	var targets []outputcheck.Target
	for _, chunk := range strings.Split(raw, pageSep) {
		header, body, _ := strings.Cut(chunk, "\n")
		route, lang, _ := strings.Cut(header, "|")
		targets = append(targets, outputcheck.Target{Route: route, Lang: lang, HTML: body})
	}
	return targets
}

func assertFindings(t *testing.T, targets []outputcheck.Target, findings []outputcheck.Finding) {
	t.Helper()

	// Derived from the live suite rather than listed. A hand-written list goes
	// stale the first time a check is added, and goes stale as a *failure*
	// here, which reads as the new check being wrong rather than this list
	// being out of date.
	known := map[string]bool{}
	for _, name := range liveCheckNames(t) {
		known[name] = true
	}
	// A finding is addressed to a page. One naming a route that is not in the
	// corpus would be a report sending a reader to a page they did not submit —
	// the shape a mis-keyed route map would produce.
	pages := map[string]bool{}
	for _, tg := range targets {
		pages[tg.Lang+"\x00"+tg.Route] = true
	}

	for _, fn := range findings {
		switch {
		case fn.Rule == "":
			t.Fatalf("finding %+v names no rule", fn)
		case fn.Message == "":
			t.Fatalf("finding %+v carries no message", fn)
		case !known[fn.Check]:
			t.Fatalf("finding %+v names check %q, which is not one this package declares", fn, fn.Check)
		case !pages[fn.Lang+"\x00"+fn.Route]:
			t.Fatalf("finding %+v is attributed to a page that is not in the corpus", fn)
		}
	}
}

func assertAssessed(t *testing.T, targets []outputcheck.Target, assessed []string) {
	t.Helper()
	if len(targets) == 0 {
		if assessed != nil {
			t.Fatalf("Assessed(empty corpus) = %v, want nothing", assessed)
		}
		return
	}
	if !sortedUnique(assessed) {
		t.Fatalf("Assessed returned %v, which is not sorted and unique", assessed)
	}
	// Applicability is the guard against awarding marks for absent
	// functionality, so the generous direction is the one worth asserting: a
	// check may only be named when some page could exercise it.
	for _, name := range assessed {
		switch name {
		case CheckJSONLDValid:
			if !anyPageHas(targets, "ld+json") {
				t.Fatalf("Assessed named %s for a corpus with no ld+json script", name)
			}
		case CheckHreflangReciprocal:
			if !anyPageHas(targets, "hreflang") {
				t.Fatalf("Assessed named %s for a corpus with no hreflang attribute", name)
			}
		case CheckMetaComplete, CheckCanonicalBelongs, CheckSocialPreviewAsset,
			CheckCanonicalSelf, CheckIndexable:
			// Every page that exists can carry these, so they always apply.
			// Unlike hreflang and ld+json, silence and correctness are
			// distinguishable: a page either permits indexing or forbids it,
			// and either claims a canonical or does not.
		case CheckSitemapValid:
			t.Fatalf("Assessed named %s, but this fuzzer supplies no sitemap", name)
		default:
			// Derived from the live suite rather than restated, so adding a
			// check to the engine fails here with a useful message instead of
			// this list silently going stale.
			t.Fatalf("Assessed named %q, which is not one of the suite's checks %v",
				name, liveCheckNames(t))
		}
	}
}

func anyPageHas(targets []outputcheck.Target, needle string) bool {
	for _, tg := range targets {
		if strings.Contains(strings.ToLower(tg.HTML), needle) {
			return true
		}
	}
	return false
}

func sortedUnique(s []string) bool {
	for i := 1; i < len(s); i++ {
		if s[i-1] >= s[i] {
			return false
		}
	}
	return true
}

func sameFindings(a, b []outputcheck.Finding) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// liveCheckNames is every check the suite actually builds, so an assertion
// about the check set cannot drift from the engine.
func liveCheckNames(tb testing.TB) []string {
	tb.Helper()
	suite, err := Suite(Options{BaseURL: fuzzBaseURL})
	if err != nil {
		tb.Fatal(err)
	}
	var names []string
	for _, r := range suite.Rules {
		for _, c := range r.Checks {
			names = append(names, c.Name())
		}
	}
	for _, c := range suite.Corpus {
		names = append(names, c.Name())
	}
	sort.Strings(names)
	return names
}
