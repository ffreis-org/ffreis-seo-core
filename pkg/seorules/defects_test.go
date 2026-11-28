package seorules

import (
	"archive/zip"
	"bytes"
	"strings"
	"testing"

	"github.com/ffreis-org/ffreis-seo-core/pkg/loader"
)

// Defects that fuzzing and benchmarking the corpus walk turned up. All three
// are now FIXED, and each test below asserts the fix rather than the defect it
// was originally written to pin.
//
// Worth keeping rather than deleting: each goes through the real loader or
// measures a real cost, which is how the first two were found at all. The unit
// tests beside them could not see any of this.

// ───────────────────────── 1. hreflang resolution vs. the loader's contract ──

// FIXED. The reciprocity check could not resolve an alternate on any site
// whose languages live in path prefixes, which is the only site shape the
// check exists for.
//
// The two packages disagreed about what a Route is. loader.split strips the
// language prefix, so `pt/pricing.html` becomes Target{Route: "/pricing",
// Lang: "pt"}; hreflangReciprocal.routeOf kept it, producing "pt/pricing" and
// looking that up in a map the loader had keyed "pricing". So every alternate
// on every page of a correctly annotated multi-language site was reported as
// "on this site but was not found in the pages audited — a broken alternate",
// which is a paid report telling an owner their working hreflang graph is
// broken.
//
// Both halves of the original diagnosis are addressed by keying the graph on
// (Lang, Route) via pagePath: resolution now agrees, and the two translations
// no longer collapse onto one map key where a bilingual pair would compare
// against whichever was indexed last.
//
// This test goes through FromZip on purpose. The unit tests missed the defect
// because they construct Targets with the prefix still in Route — a shape the
// loader never produces — which is exactly what the next test pins.
func TestHreflangResolvesAlternatesOnALanguagePrefixedSite(t *testing.T) {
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
		"en/pricing.html": head("/en/pricing"),
		"pt/pricing.html": head("/pt/pricing"),
	})

	site, err := loader.FromZip(bytes.NewReader(raw), int64(len(raw)), loader.Options{})
	if err != nil {
		t.Fatal(err)
	}

	// The shape the loader actually hands over. If this changes, the identity
	// this check depends on changed with it: re-derive before trusting below.
	routes := map[string]string{}
	for _, tg := range site.Targets {
		routes[tg.Lang+"|"+tg.Route] = tg.Route
	}
	for _, want := range []string{"en|/pricing", "pt|/pricing"} {
		if _, ok := routes[want]; !ok {
			t.Fatalf("loader no longer produces %q; it produced %v.\n"+
				"The route contract changed — re-derive this test before trusting it.", want, keysOf(routes))
		}
	}

	for _, f := range (hreflangReciprocal{origin: "https://example.com"}).CheckAll(site.Targets) {
		t.Errorf("correctly annotated bilingual site reported: %s", f.Message)
	}
}

// The reason the defect above stayed invisible: the shape the old unit tests
// used is one the loader cannot produce. A Target with Route "/en/pricing" and
// Lang "en" describes a page at /en/en/pricing.
func TestLoaderNeverPutsTheLanguagePrefixInRoute(t *testing.T) {
	raw := zipOf(t, map[string]string{
		"en/pricing.html": "<html></html>",
		"pt/pricing.html": "<html></html>",
	})
	site, err := loader.FromZip(bytes.NewReader(raw), int64(len(raw)), loader.Options{})
	if err != nil {
		t.Fatal(err)
	}
	for _, tg := range site.Targets {
		if tg.Lang != "" && strings.HasPrefix(tg.Route, "/"+tg.Lang+"/") {
			t.Errorf("Route %q still carries the %q prefix that Lang already holds; "+
				"a corpus built this way describes a page at /%s%s", tg.Route, tg.Lang, tg.Lang, tg.Route)
		}
	}
}

// ───────────────────────────────── 2. quadratic mismatch-message expansion ──

// FIXED. The language-set mismatch message embedded both the page's own set
// and the reference page's set in full, so one page advertising n languages
// beside n pages advertising one each produced n messages of O(n) text each.
// Measured before the fix, message text grew ~3.7x per doubling of a corpus
// that doubled:
//
//	n = 50    corpus   8 KB   101 findings    25 KB of message text
//	n = 100   corpus  16 KB   201 findings    69 KB
//	n = 200   corpus  33 KB   401 findings   238 KB
//	n = 400   corpus  66 KB   801 findings   876 KB
//
// Bounded by DefaultLimits, but loosely: extrapolating to the 5000-page cap
// put the text in the hundreds of megabytes, all held live because findings
// are collected rather than streamed. On an intake fed by strangers' uploads
// that is a memory-exhaustion path.
//
// The message now names the difference and the two counts, with the long tail
// summarised as "and N others", so its length is bounded however large the
// sets are.
func TestHreflangMismatchMessagesStayBounded(t *testing.T) {
	measure := func(n int) (findings, msgBytes int) {
		got := (hreflangReciprocal{origin: "https://example.com"}).CheckAll(wideHreflangCorpus(n))
		for _, f := range got {
			msgBytes += len(f.Message)
		}
		return len(got), msgBytes
	}

	const small, large = 200, 400
	smallFindings, smallBytes := measure(small)
	largeFindings, largeBytes := measure(large)

	ratio := float64(largeBytes) / float64(smallBytes)
	t.Logf("%d languages: %d findings, %d bytes of message text; %d languages: %d findings, %d bytes (%.2fx)",
		small, smallFindings, smallBytes, large, largeFindings, largeBytes, ratio)

	// Findings still grow linearly — one per inconsistent page is the point of
	// the check. What must not grow is the text per finding. Pure string
	// length, so this is exactly reproducible and the bound can sit close.
	if ratio > 2.3 {
		t.Errorf("doubling the corpus multiplied message text by %.2fx; linear is ~2.0. "+
			"The mismatch message is embedding something that scales with the language set again.", ratio)
	}
	if per := largeBytes / max(largeFindings, 1); per > 400 {
		t.Errorf("average message is %d bytes at n=%d; it should be bounded regardless of n", per, large)
	}
}

// And the bounded message still has to say something useful.
func TestHreflangMismatchMessageNamesTheDifference(t *testing.T) {
	got := (hreflangReciprocal{origin: "https://example.com"}).CheckAll(wideHreflangCorpus(40))
	var msg string
	for _, f := range got {
		if strings.Contains(f.Message, "inconsistent set") {
			msg = f.Message
			break
		}
	}
	if msg == "" {
		t.Fatal("no inconsistent-set finding on a corpus built to produce one")
	}
	t.Logf("message: %s", msg)
	for _, want := range []string{"language(s)", "missing "} {
		if !strings.Contains(msg, want) {
			t.Errorf("message does not mention %q: %s", want, msg)
		}
	}
	if strings.Contains(msg, "others") && len(msg) > 400 {
		t.Errorf("summarised message is still %d bytes", len(msg))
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
