package seorules

import (
	"fmt"
	"strings"
	"testing"

	"github.com/ffreis-org/ffreis-seo-core/pkg/outputcheck"
)

// Benchmarks for the whole rule set over a corpus.
//
// Measured on the development host (AMD Ryzen 7 5800X, Go 1.25, no -race), over
// corpusOf(500): 500 pages averaging 6.9 KB, 3,451,960 bytes in total, two
// language subtrees, every page carrying a full head, a canonical, a JSON-LD
// block and a three-way hreflang set.
//
//	BenchmarkSuiteRun-16                        5    242 ms/op   14.3 MB/s   340 MB/op   1140632 allocs/op
//	BenchmarkAssessed-16                    12817   94.2 µs/op                136 KB/op       456 allocs/op
//	BenchmarkHreflangReciprocal-16             21   48.2 ms/op   71.7 MB/s  68.8 MB/op    232057 allocs/op
//	BenchmarkHreflangWideSetAmplification/100-16   1405   890 µs/op   568 KB/op   12169 allocs/op
//	BenchmarkHreflangWideSetAmplification/200-16    412   2.96 ms/op  1.55 MB/op  44280 allocs/op
//	BenchmarkHreflangWideSetAmplification/400-16    100   11.0 ms/op  4.79 MB/op 168495 allocs/op
//
// SuiteRun is the number the budget is built on, and it dominates because each
// check tokenizes the page for itself: metaComplete, canonicalBelongs,
// socialPreviewAsset and jsonLDValid each call parse(), and hreflangReciprocal
// tokenizes it again, so a document is parsed five times per run. That is a
// property of the outputcheck.Check seam — a Check receives a Target, not a
// parse — rather than a defect, and 48 ms of the 242 is the corpus check alone.
//
// Assessed is three orders of magnitude cheaper than it looks like it should
// be because it stops as soon as it has seen one JSON-LD block and one
// hreflang, which on this corpus is the first page. On a corpus where neither
// appears it reads every page, so treat 94 µs as the best case.
//
// The amplification group is a scaling curve: 3.3× and 3.7× per doubling of a
// corpus that doubles. See TestHreflangMismatchMessagesGrowQuadratically.

const benchBaseURL = "https://example.com"

// benchPage is a page of the size this fleet's compiler emits, with everything
// all five checks want to look at.
func benchPage(route, lang string, sections int) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "<!DOCTYPE html>\n<html lang=%q>\n<head>\n"+
		"<meta charset=\"utf-8\">\n<title>Page %s</title>\n"+
		"<meta name=\"description\" content=\"A page about %s.\">\n"+
		"<meta name=\"robots\" content=\"index,follow\">\n"+
		"<meta property=\"og:title\" content=\"%s\">\n"+
		"<meta property=\"og:description\" content=\"A page about %s.\">\n"+
		"<meta property=\"og:image\" content=\"https://example.com/og%s.png\">\n"+
		"<link rel=\"canonical\" href=\"https://example.com%s\">\n"+
		"<link rel=\"alternate\" hreflang=\"en\" href=\"https://example.com/en%s\">\n"+
		"<link rel=\"alternate\" hreflang=\"pt\" href=\"https://example.com/pt%s\">\n"+
		"<link rel=\"alternate\" hreflang=\"x-default\" href=\"https://example.com/en%s\">\n"+
		`<script type="application/ld+json">`+
		`{"@context":"https://schema.org","@type":"WebPage","name":"%s"}</script>`+"\n"+
		"<style>body{margin:0}main>section{padding:2rem}</style>\n"+
		"</head>\n<body>\n",
		lang, route, route, route, route, route, route, route, route, route, route)
	for i := range sections {
		fmt.Fprintf(&sb, "<section id=\"s%d\"><h2>Heading %d</h2>"+
			"<p>Body copy long enough to resemble a real paragraph, with an "+
			"<a href=\"/other/%d\">inline link</a>.</p></section>\n", i, i, i)
	}
	sb.WriteString("<script>var x=1;if(x<2){console.log('<ok>')}</script>\n")
	sb.WriteString("</body>\n</html>\n")
	return sb.String()
}

// corpusOf builds a bilingual site whose hreflang graph is fully reciprocal, so
// the corpus check does all of its work rather than bailing out on the first
// mismatch.
func corpusOf(pages int) []outputcheck.Target {
	targets := make([]outputcheck.Target, 0, pages)
	for i := range pages {
		route := "/"
		if i > 0 {
			route = fmt.Sprintf("/p%03d", i/2)
		}
		lang := "en"
		if i%2 == 1 {
			lang = "pt"
		}
		targets = append(targets, outputcheck.Target{
			Route: route, Lang: lang, HTML: benchPage(route, lang, 40),
		})
	}
	return targets
}

func corpusSize(targets []outputcheck.Target) int64 {
	var total int64
	for _, tg := range targets {
		total += int64(len(tg.HTML))
	}
	return total
}

func BenchmarkSuiteRun(b *testing.B) {
	targets := corpusOf(500)
	suite, err := Suite(Options{BaseURL: benchBaseURL})
	if err != nil {
		b.Fatal(err)
	}
	b.Logf("%d pages, %d bytes", len(targets), corpusSize(targets))
	b.SetBytes(corpusSize(targets))
	b.ReportAllocs()
	for b.Loop() {
		suite.Run(targets)
	}
}

func BenchmarkAssessed(b *testing.B) {
	targets := corpusOf(500)
	b.SetBytes(corpusSize(targets))
	b.ReportAllocs()
	for b.Loop() {
		if len(Assessed(targets, Options{BaseURL: benchBaseURL})) != 7 {
			b.Fatal("the bench corpus should exercise every check but sitemap_valid")
		}
	}
}

// The corpus check alone, because it is the only one whose cost could grow
// faster than the corpus: it keys three maps by route and walks every annotated
// page's language set against them.
func BenchmarkHreflangReciprocal(b *testing.B) {
	targets := corpusOf(500)
	check := hreflangReciprocal{origin: benchBaseURL}
	b.SetBytes(corpusSize(targets))
	b.ReportAllocs()
	for b.Loop() {
		check.CheckAll(targets)
	}
}

// BenchmarkHreflangWideSetAmplification is a scaling curve, not a throughput
// number. One page advertising n languages beside n pages advertising one each
// makes every mismatch message embed both sets, so the output grows as n² in a
// corpus that grows as n. See TestHreflangMismatchMessagesGrowQuadratically.
func BenchmarkHreflangWideSetAmplification(b *testing.B) {
	for _, n := range []int{100, 200, 400} {
		targets := wideHreflangCorpus(n)
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			check := hreflangReciprocal{origin: benchBaseURL}
			b.SetBytes(corpusSize(targets))
			b.ReportAllocs()
			for b.Loop() {
				check.CheckAll(targets)
			}
		})
	}
}

// wideHreflangCorpus: one hub page advertising n languages, and n pages each
// advertising exactly one. Every one of the n pages mismatches the hub.
func wideHreflangCorpus(n int) []outputcheck.Target {
	var hub strings.Builder
	for i := range n {
		fmt.Fprintf(&hub, `<link rel="alternate" hreflang="l%d" href="https://example.com/p%d">`, i, i)
	}
	targets := []outputcheck.Target{
		{Route: "/", HTML: "<html><head>" + hub.String() + "</head></html>"},
	}
	for i := range n {
		targets = append(targets, outputcheck.Target{
			Route: fmt.Sprintf("/p%d", i),
			HTML: fmt.Sprintf(
				`<html><head><link rel="alternate" hreflang="l%d" href="https://example.com/p%d"></head></html>`, i, i),
		})
	}
	return targets
}
