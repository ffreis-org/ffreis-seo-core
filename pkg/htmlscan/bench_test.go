package htmlscan

import (
	"fmt"
	"strings"
	"testing"
)

// Benchmarks for the one parse path.
//
// Measured on the development host (AMD Ryzen 7 5800X, Go 1.25, no -race,
// `go test -bench=. -benchmem`):
//
//	BenchmarkTokenizeRealisticPage-16              1692    693 µs/op   53.9 MB/s   574 KB/op    1854 allocs/op
//	BenchmarkHeadAccessorsRealisticPage-16       384874   3.04 µs/op                352  B/op       4 allocs/op
//	BenchmarkTokenizeScriptHeavyPage/250-16         360   3.41 ms/op   1.83 MB/s   1.72 MB/op    1260 allocs/op
//	BenchmarkTokenizeScriptHeavyPage/500-16          90   13.3 ms/op   0.94 MB/s   6.96 MB/op    2511 allocs/op
//	BenchmarkTokenizeScriptHeavyPage/1000-16         22   53.4 ms/op   0.47 MB/s   27.7 MB/op    5014 allocs/op
//	BenchmarkTokenizeUnterminatedTagRun/4000-16      63   18.0 ms/op   0.67 MB/s      0  B/op       0 allocs/op
//	BenchmarkTokenizeUnterminatedTagRun/8000-16      18   69.8 ms/op   0.34 MB/s      0  B/op       0 allocs/op
//	BenchmarkTokenizeUnterminatedTagRun/16000-16      4    285 ms/op   0.17 MB/s      0  B/op       0 allocs/op
//
// The first line is worth more than one reading. 693 µs and 574 KB for a 37 KB
// page with 978 tags is 15× the document in allocation, and most of it is not
// the tag stream: the page has four raw-text elements (<title>, <style> and two
// <script>s) and its title carries an em-dash, so each indexCloseTag call takes
// strings.ToLower's non-ASCII path and allocates and rune-decodes a whole copy
// of the document. One non-ASCII byte anywhere in a page is enough to do that.
// See TestTokenizeAllocatesQuadraticallyInRawTextElements.
//
// The accessor line is the contrast: over an existing tag stream the head
// questions cost 3 µs and four allocations, which is why rules parse once.
//
// The last two groups are the two quadratic shapes — four times the work per
// doubling in both. Read them as scaling curves rather than throughput.

// realisticPage builds a page the size and shape of a real marketing page:
// a complete head with JSON-LD and inline style, then a few hundred sections of
// prose with links and ids, then one inline script containing a '<'.
func realisticPage(sections int) string {
	var sb strings.Builder
	sb.WriteString("<!DOCTYPE html>\n<html lang=\"en\">\n<head>\n")
	sb.WriteString("<meta charset=\"utf-8\">\n<title>Pricing — Example</title>\n")
	sb.WriteString("<meta name=\"description\" content=\"What it costs, with no asterisks.\">\n")
	sb.WriteString("<meta name=\"robots\" content=\"index,follow\">\n")
	sb.WriteString("<meta property=\"og:title\" content=\"Pricing\">\n")
	sb.WriteString("<meta property=\"og:description\" content=\"What it costs.\">\n")
	sb.WriteString("<meta property=\"og:image\" content=\"https://example.com/og/pricing.png\">\n")
	sb.WriteString("<link rel=\"canonical\" href=\"https://example.com/pricing\">\n")
	sb.WriteString("<link rel=\"alternate\" hreflang=\"en\" href=\"https://example.com/pricing\">\n")
	sb.WriteString("<link rel=\"alternate\" hreflang=\"pt\" href=\"https://example.com/pt/pricing\">\n")
	sb.WriteString("<link rel=\"alternate\" hreflang=\"x-default\" href=\"https://example.com/pricing\">\n")
	sb.WriteString(`<script type="application/ld+json">` +
		`{"@context":"https://schema.org","@type":"WebPage","name":"Pricing"}</script>` + "\n")
	sb.WriteString("<style>body{margin:0}main>section{padding:2rem}</style>\n")
	sb.WriteString("</head>\n<body>\n<main>\n")
	for i := range sections {
		fmt.Fprintf(&sb,
			"<section id=\"s%d\" class=\"card grid\" data-index=\"%d\">"+
				"<h2>Heading %d</h2>"+
				"<p>Some body copy that is long enough to look like a real paragraph on a real "+
				"page, with an <a href=\"/other/%d\" title=\"link %d\">inline link</a> in it.</p>"+
				"<label for=\"f%d\">Field</label><input id=\"f%d\" required type=\"text\">"+
				"</section>\n", i, i, i, i, i, i, i)
	}
	sb.WriteString("</main>\n<script>var x=1;if(x<2){document.title='<ok>'}</script>\n")
	sb.WriteString("</body>\n</html>\n")
	return sb.String()
}

func BenchmarkTokenizeRealisticPage(b *testing.B) {
	doc := realisticPage(120)
	b.SetBytes(int64(len(doc)))
	b.ReportAllocs()
	for b.Loop() {
		if len(Tokenize(doc)) == 0 {
			b.Fatal("no tags")
		}
	}
}

// The accessors are measured over an already-tokenized page because that is how
// a rule uses them: parse once, ask the head six questions.
func BenchmarkHeadAccessorsRealisticPage(b *testing.B) {
	doc := realisticPage(120)
	tags := Tokenize(doc)
	b.ReportAllocs()
	for b.Loop() {
		_ = TitleText(doc, tags)
		_ = MetaContent(tags, "name", "description")
		_ = MetaContent(tags, "name", "robots")
		_ = MetaContentAny(tags, "og:title")
		_ = MetaContentAny(tags, "og:image")
		_ = LinkHref(tags, "canonical")
		_ = LinksWithRel(tags, "alternate")
		_ = ScriptBodies(doc, tags, "application/ld+json")
	}
}

// BenchmarkTokenizeScriptHeavyPage measures the cost of re-lowercasing the
// whole document once per raw-text element. Read it as a scaling curve, not as
// a throughput number: four times the work per doubling of the element count.
func BenchmarkTokenizeScriptHeavyPage(b *testing.B) {
	for _, n := range []int{250, 500, 1000} {
		doc := strings.Repeat(`<SCRIPT>var a=1;</SCRIPT>`, n)
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			b.SetBytes(int64(len(doc)))
			b.ReportAllocs()
			for b.Loop() {
				Tokenize(doc)
			}
		})
	}
}

// BenchmarkTokenizeUnterminatedTagRun measures the rescan from every '<' that
// never reaches a '>'. Same shape: four times the work per doubling.
func BenchmarkTokenizeUnterminatedTagRun(b *testing.B) {
	for _, n := range []int{4000, 8000, 16000} {
		doc := strings.Repeat("<a ", n)
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			b.SetBytes(int64(len(doc)))
			b.ReportAllocs()
			for b.Loop() {
				Tokenize(doc)
			}
		})
	}
}
