package seorules

import (
	"archive/zip"
	"bytes"
	"strings"
	"testing"

	"github.com/ffreis-org/ffreis-seo-core/pkg/loader"
	"github.com/ffreis-org/ffreis-seo-core/pkg/outputcheck"
)

// Defects found while fuzzing and benchmarking the corpus walk, pinned rather
// than fixed. pkg/seo and cmd/seo are being restructured in parallel and that
// work is verified as a no-op against this suite, so a behaviour change here
// would forfeit the verification. Each test asserts today's behaviour and tells
// the next reader what to do.

// ───────────────────────── 1. hreflang resolution vs. the loader's contract ──

// DIVERGENCE — the hreflang reciprocity check cannot resolve an alternate on
// any site whose languages live in path prefixes, which is the only site shape
// the check exists for.
//
// The two packages disagree about what a Route is:
//
//   - loader.split strips the language prefix. `pt/pricing.html` on a bilingual
//     site becomes Target{Route: "/pricing", Lang: "pt"} — the prefix is moved
//     out of the route and into Lang, which is what lets one assertion be
//     written per route rather than per translation.
//   - hreflangReciprocal.routeOf does not. It takes the href
//     `https://example.com/pt/pricing`, strips the base URL and normalises what
//     is left, producing "pt/pricing" — and then looks that up in a byRoute map
//     the loader keyed as "pricing".
//
// So every alternate on every page of a correctly annotated multi-language site
// is reported as "on this site but was not found in the pages audited — a
// broken alternate removes this page from that language's results". That is a
// paid report telling a site owner their working hreflang graph is broken.
//
// It also collapses the two translations into one map key, because byRoute and
// annotated are keyed by route alone while the loader gives both translations
// the same route. Even with resolution fixed, a bilingual pair would compare
// against whichever of the two was indexed last.
//
// This is the same class of defect the README says the Python port fixed —
// "hreflang reciprocity depended on URL style" — with the dependency moved from
// the file layout to the language prefix. The existing unit tests do not catch
// it because they construct Targets with the prefix still in Route
// (`target("/pt/pricing/", "pt", …)`), a shape loader never produces for a
// multi-language site. That is why this test goes through FromZip.
//
// The fix is a route identity both packages agree on: either resolve an href by
// stripping a known language prefix before the lookup, or key the graph by
// (Lang, Route). Either way it needs a decision about which package owns the
// mapping, which is why it is recorded rather than patched here.
func TestHreflangCannotResolveAlternatesOnALanguagePrefixedSite(t *testing.T) {
	// A site that is annotated exactly right: absolute hrefs, an x-default, and
	// every page pointing at both translations including itself.
	head := func(self string) string {
		return `<!DOCTYPE html><html><head><title>Pricing</title>` +
			`<meta name="description" content="d"><meta name="robots" content="index">` +
			`<meta property="og:title" content="t"><meta property="og:description" content="d">` +
			`<meta property="og:image" content="https://example.com/og.png">` +
			`<link rel="canonical" href="https://example.com` + self + `">` +
			`<link rel="alternate" hreflang="en" href="https://example.com/en/pricing">` +
			`<link rel="alternate" hreflang="pt" href="https://example.com/pt/pricing">` +
			`<link rel="alternate" hreflang="x-default" href="https://example.com/en/pricing">` +
			`</head><body><h1>Pricing</h1></body></html>`
	}
	raw := zipOf(t, map[string]string{
		"index.html":      head("/"),
		"en/pricing.html": head("/en/pricing"),
		"pt/pricing.html": head("/pt/pricing"),
	})

	targets, err := loader.FromZip(bytes.NewReader(raw), int64(len(raw)), loader.Options{})
	if err != nil {
		t.Fatal(err)
	}

	// First, the shape the loader actually hands over. If this changes, the
	// divergence may have been closed from the other side.
	routes := map[string]string{}
	for _, tg := range targets {
		routes[tg.Lang+"|"+tg.Route] = tg.Route
	}
	for _, want := range []string{"en|/pricing", "pt|/pricing", "|/"} {
		if _, ok := routes[want]; !ok {
			t.Fatalf("loader no longer produces %q; it produced %v.\n"+
				"The route contract changed — re-derive this test before trusting it.", want, keysOf(routes))
		}
	}

	findings := hreflangReciprocal{base: "https://example.com"}.CheckAll(targets)

	var broken int
	for _, f := range findings {
		if strings.Contains(f.Message, "was not found in the pages audited") {
			broken++
		}
	}
	if broken == 0 {
		t.Fatalf("a correctly annotated bilingual site now resolves its alternates — "+
			"the divergence is fixed. Delete this test, and check whether the loader or "+
			"seorules took ownership of the mapping. Findings were: %v", findings)
	}
	t.Logf("recorded: a correctly annotated bilingual site produces %d false "+
		"\"broken alternate\" findings out of %d total, because loader.split moved the "+
		"language prefix out of Route and hreflangReciprocal.routeOf expects it there",
		broken, len(findings))
}

// The same defect from the other side: a corpus whose Routes *do* carry the
// language prefix resolves cleanly. This is the shape the existing unit tests
// use, and it passes — which is why the divergence was invisible.
func TestHreflangResolvesWhenTheRouteKeepsItsLanguagePrefix(t *testing.T) {
	pairs := `<link rel="alternate" hreflang="en" href="https://example.com/en/pricing">` +
		`<link rel="alternate" hreflang="pt" href="https://example.com/pt/pricing">` +
		`<link rel="alternate" hreflang="x-default" href="https://example.com/en/pricing">`
	page := `<html><head>` + pairs + `</head></html>`

	findings := hreflangReciprocal{base: "https://example.com"}.CheckAll([]outputcheck.Target{
		{Route: "/en/pricing", Lang: "en", HTML: page},
		{Route: "/pt/pricing", Lang: "pt", HTML: page},
	})
	for _, f := range findings {
		if strings.Contains(f.Message, "was not found in the pages audited") {
			t.Errorf("a prefixed-route corpus also fails to resolve: %s", f.Message)
		}
	}
}

// ───────────────────────────────── 2. quadratic mismatch-message expansion ──

// The language-set mismatch message embeds both the page's own set and the
// reference page's set, in full. One page advertising n languages beside n
// pages advertising one each therefore produces n messages of O(n) each: the
// output grows as n² over a corpus that grows as n.
//
// Measured on the development host, with the hub page advertising n languages:
//
//	n = 50    corpus   8 KB   101 findings    25 KB of message text
//	n = 100   corpus  16 KB   201 findings    69 KB
//	n = 200   corpus  33 KB   401 findings   238 KB
//	n = 400   corpus  66 KB   801 findings   876 KB
//
// Message text grows about 3.7× per doubling of a corpus that doubles. It is
// bounded — loader.DefaultLimits caps the corpus at 5000 pages, and the hub
// page at 8 MiB — but the bound is large: extrapolating to the 5000-page cap
// puts the message text in the hundreds of megabytes, all of it held live
// because findings are collected rather than streamed.
//
// This is the least severe of the four and the easiest to fix: name the count
// and the difference rather than printing both sets. It is recorded here
// because it is the term that would make
// TestAuditCostGrowsLinearlyWithTheCorpus trip if a real corpus ever had this
// shape, and the next reader should know which message to look at.
func TestHreflangMismatchMessagesGrowQuadratically(t *testing.T) {
	measure := func(n int) (findings, msgBytes int) {
		got := hreflangReciprocal{base: "https://example.com"}.CheckAll(wideHreflangCorpus(n))
		for _, f := range got {
			msgBytes += len(f.Message)
		}
		return len(got), msgBytes
	}

	const small, large = 200, 400
	smallFindings, smallBytes := measure(small)
	largeFindings, largeBytes := measure(large)

	ratio := float64(largeBytes) / float64(smallBytes)
	t.Logf("%d languages: %d findings, %d bytes of message text; %d languages: %d findings, %d bytes (%.2f×)",
		small, smallFindings, smallBytes, large, largeFindings, largeBytes, ratio)

	// Message text is pure string length — no GC, no allocator, no timing — so
	// this ratio is exactly reproducible and the threshold can sit close to it.
	if ratio < 3 {
		t.Fatalf("doubling the corpus multiplied the message text by %.2f, not the ~3.7 this "+
			"test records. If the mismatch message no longer embeds both language sets in full, "+
			"the amplification is fixed: delete this test and the note in budget_test.go.", ratio)
	}
}

// ─────────────────────────────────────────────────────────────── plumbing ──

func zipOf(tb testing.TB, files map[string]string) []byte {
	tb.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range files {
		w, err := zw.Create(name)
		if err != nil {
			tb.Fatal(err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
			tb.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		tb.Fatal(err)
	}
	return buf.Bytes()
}

func keysOf(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}
