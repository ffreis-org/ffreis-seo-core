package seorules

import (
	"archive/zip"
	"bytes"
	"fmt"
	"runtime"
	"testing"
	"time"

	"github.com/ffreis-org/ffreis-seo-core/pkg/loader"
	"github.com/ffreis-org/ffreis-seo-core/pkg/outputcheck"
)

// The asserted resource budget for one audit.
//
// # Why a test and not just a benchmark
//
// The product accepts an arbitrary upload from a stranger. A benchmark records
// what today costs; it does not fail when tomorrow costs a hundred times more,
// and the way that shows up in production is a worker that dies — which looks
// exactly like a bug in the audit rather than like a limit being hit. So the
// cost of the whole intake path at the scale the product sells at is asserted,
// and the assertion is the one thing standing between "we hope it's fast
// enough" and a number.
//
// # What is asserted, and why those three things
//
//  1. **Allocated bytes and allocation count.** These are the primary
//     assertions because they do not depend on how loaded the machine is. A
//     deterministic program allocates the same amount on an idle laptop and on
//     a CI runner with sixteen other jobs on it, so a ceiling can sit close to
//     the measurement without flaking. Memory is also the resource that
//     actually kills the worker.
//
//  2. **Linear scaling.** The corpus walk reasons across pages — the hreflang
//     graph keys three maps by route, the language-set comparison names a
//     reference page in every mismatch message — so the failure mode worth
//     guarding is not "slower" but "superlinear". Doubling the corpus must
//     roughly double the cost, not quadruple it. This is measured on
//     allocations, for the same determinism reason, and it is the assertion
//     that would catch a quadratic introduced into the graph walk.
//
//  3. **A deliberately loose wall-clock ceiling.** Timing on a shared runner is
//     the one number here that can flake, so it is set two orders of magnitude
//     above the measurement: it cannot catch a 2× slowdown (the allocation
//     ceiling does that), and it is not meant to. It catches the class where
//     the audit stops terminating in a time anyone will wait for — which is
//     already reachable today inside a single page, see
//     pkg/htmlscan/defects_test.go.
//
// # The measurements this is built on
//
// Development host, AMD Ryzen 7 5800X, Go 1.25, `go test` without -race, over
// budgetCorpus: 500 pages averaging 6.9 KB, 3.45 MB in total, two language
// subtrees, every page with a full head, a canonical, a JSON-LD block and a
// three-way hreflang set; packed into a 485,419-byte deflated archive and taken
// through loader.FromZip, Suite.Run and Assessed:
//
//	wall clock        247 ms
//	allocated       357 MB   (103× the corpus)
//	allocations    1.16 M    (2 314 per page)
//
// Of which the rule suite is 242 ms / 340 MB and the loader is 8 ms / 16 MB.
// The suite dominates because a Check receives a Target rather than a parse, so
// metaComplete, canonicalBelongs, socialPreviewAsset and jsonLDValid each
// tokenize the page for themselves, and the corpus check tokenizes it again —
// five parses per document. That is a property of the outputcheck.Check seam,
// not a defect, and it is the largest single term below.
//
// # The ceilings, and the headroom left
//
//	allocated bytes    800 MB   — 2.2× the measured 357 MB
//	allocation count   2.5 M    — 2.2× the measured 1.16 M
//	wall clock          20 s    — 81× the measured 247 ms
//	scaling ratio      ≤ 2.6×   — measured 2.0×, quadratic would be 4.0×
//
// Under `-race`, which is how CI runs it, the same corpus measures 643 ms and
// 362 MB in 1.16 M allocations — 2.6× the wall clock and 1.6% more memory, with
// the scaling ratio still exactly 2.00. So the memory ceilings are headroom for
// a legitimate future check that costs one more pass over the corpus, not for
// the race detector. They are not room for a sixth parse of every page.
//
// # What to do when this trips
//
// The failure message says it, and it is worth repeating here because the first
// instinct is always to raise the number. Raising it is right only when a new
// check was added deliberately and the cost is understood — in which case
// re-measure with `go test -bench='^Benchmark(SuiteRun|FromZip)$'`, update the
// numbers in this comment, and raise the ceiling by the measured amount. If the
// *scaling* assertion is what tripped, do not raise anything: something in the
// corpus walk became superlinear, and raising a ceiling on a quadratic buys one
// doubling of corpus size before it trips again.

const (
	budgetPages = 500

	// Ceilings. See the headroom table above.
	budgetMaxBytes     = 800 << 20
	budgetMaxAllocs    = 2_500_000
	budgetMaxWallClock = 20 * time.Second

	// Linear would be 2.0, quadratic 4.0. 2.6 leaves room for the fixed
	// per-run cost and for map growth landing on a different bucket count.
	budgetMaxScalingRatio = 2.6
)

// budgetArchive packs a corpus into a deflated zip, because the product's input
// is an upload and inflation is a real part of the cost.
func budgetArchive(tb testing.TB, targets []outputcheck.Target) []byte {
	tb.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for i, tg := range targets {
		name := "index.html"
		if i > 0 {
			name = fmt.Sprintf("%s/p%04d.html", tg.Lang, i)
		}
		w, err := zw.Create(name)
		if err != nil {
			tb.Fatal(err)
		}
		if _, err := w.Write([]byte(tg.HTML)); err != nil {
			tb.Fatal(err)
		}
	}
	// The product's input is a real dist, which carries a sitemap, and
	// sitemap_valid plus page_is_indexable both read it. A corpus without one
	// would leave two checks unexercised and measure a different product.
	var sm bytes.Buffer
	sm.WriteString(`<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">`)
	for i, tg := range targets {
		loc := benchBaseURL + "/"
		if i > 0 {
			loc = fmt.Sprintf("%s/%s/p%04d", benchBaseURL, tg.Lang, i)
		}
		sm.WriteString("<url><loc>" + loc + "</loc></url>")
	}
	sm.WriteString(`</urlset>`)
	w, err := zw.Create("sitemap.xml")
	if err != nil {
		tb.Fatal(err)
	}
	if _, err := w.Write(sm.Bytes()); err != nil {
		tb.Fatal(err)
	}

	// And robots.txt, which robots_allows_crawling reads. Written the way the
	// fleet's sites actually write it, so the matcher is measured against the
	// real shape rather than a contrived one.
	rb, err := zw.Create("robots.txt")
	if err != nil {
		tb.Fatal(err)
	}
	if _, err := rb.Write([]byte("User-agent: *\nAllow: /\nSitemap: " + benchBaseURL + "/sitemap.xml\n")); err != nil {
		tb.Fatal(err)
	}

	if err := zw.Close(); err != nil {
		tb.Fatal(err)
	}
	return buf.Bytes()
}

// auditCost runs the whole intake path once and reports what it cost.
func auditCost(tb testing.TB, raw []byte) (elapsed time.Duration, bytesAlloced, allocs uint64) {
	tb.Helper()

	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	start := time.Now()

	site, err := loader.FromZip(bytes.NewReader(raw), int64(len(raw)), loader.Options{})
	if err != nil {
		tb.Fatal(err)
	}
	// Built after the load, not before it, because the suite needs the
	// sitemap the archive carried — which is also the order the product does
	// it in, so Suite construction is now inside the measurement. It builds a
	// handful of structs and does not move the numbers; the alternative is a
	// budget for an intake path nobody runs.
	opts := Options{BaseURL: benchBaseURL, Sitemap: site.Sitemap, Robots: site.Robots}
	suite, err := Suite(opts)
	if err != nil {
		tb.Fatal(err)
	}
	findings := suite.Run(site.Targets)
	assessed := Assessed(site.Targets, opts)

	elapsed = time.Since(start)
	runtime.ReadMemStats(&after)

	// Consume both results so nothing above is optimised away, and check the
	// corpus really exercised the whole rule set — a budget measured on a
	// corpus that skipped two checks would be a budget for a different product.
	// Every check the engine can emit, so the budget is the whole product's.
	if want := len(suite.Rules) + len(suite.Corpus); len(assessed) != want {
		tb.Fatalf("the budget corpus exercised %d of %d checks (%v); it is not representative",
			len(assessed), want, assessed)
	}
	if len(findings) != 0 {
		tb.Logf("budget corpus produced %d findings", len(findings))
	}
	return elapsed, after.TotalAlloc - before.TotalAlloc, after.Mallocs - before.Mallocs
}

func TestAuditOfAProductScaleCorpusStaysInsideItsBudget(t *testing.T) {
	targets := corpusOf(budgetPages)
	raw := budgetArchive(t, targets)
	corpus := corpusSize(targets)

	elapsed, bytesAlloced, allocs := auditCost(t, raw)
	t.Logf("%d pages, %d bytes (%d archived): %v, %d bytes allocated in %d allocations (%.0f× the corpus)",
		len(targets), corpus, len(raw), elapsed, bytesAlloced, allocs,
		float64(bytesAlloced)/float64(corpus))

	if bytesAlloced > budgetMaxBytes {
		t.Errorf("one audit of %d pages (%d bytes) allocated %d bytes, over the %d-byte budget.\n"+
			"Re-measure with `go test -bench='^Benchmark(SuiteRun|HreflangReciprocal)$' ./pkg/seorules` "+
			"and `go test -bench=^BenchmarkFromZip$ ./pkg/loader` to find which term grew. "+
			"Raise this ceiling only for a check that was added deliberately, and update the "+
			"measurements in the comment above when you do.",
			len(targets), corpus, bytesAlloced, int64(budgetMaxBytes))
	}
	if allocs > budgetMaxAllocs {
		t.Errorf("one audit of %d pages made %d allocations, over the budget of %d.\n"+
			"The usual cause is a new parse of every page: a Check receives a Target, so a check "+
			"that calls htmlscan.Tokenize adds one full parse per document. Share the parse "+
			"through the existing page type in seorules.go rather than raising this.",
			len(targets), allocs, int64(budgetMaxAllocs))
	}
	if elapsed > budgetMaxWallClock {
		t.Errorf("one audit of %d pages took %v, over the %v ceiling.\n"+
			"This ceiling is 80× the measured cost, so it does not trip for a slow runner — "+
			"something stopped being linear. Check pkg/htmlscan/defects_test.go first: the "+
			"tokenizer is quadratic in raw-text elements and in unterminated tags, so one "+
			"pathological page is enough. Do not raise this ceiling to make it pass.",
			len(targets), elapsed, budgetMaxWallClock)
	}
}

// The scaling assertion, separate because it is the one that must not be
// answered by raising a ceiling.
func TestAuditCostGrowsLinearlyWithTheCorpus(t *testing.T) {
	const half = budgetPages / 2

	smallRaw := budgetArchive(t, corpusOf(half))
	largeRaw := budgetArchive(t, corpusOf(budgetPages))

	// Warm up once: the first run of either path pays for lazily-built
	// internals, and attributing that to the smaller corpus would flatter the
	// ratio in exactly the wrong direction.
	auditCost(t, smallRaw)

	_, smallBytes, smallAllocs := auditCost(t, smallRaw)
	_, largeBytes, largeAllocs := auditCost(t, largeRaw)

	byteRatio := float64(largeBytes) / float64(smallBytes)
	allocRatio := float64(largeAllocs) / float64(smallAllocs)
	t.Logf("%d pages: %d bytes / %d allocations; %d pages: %d bytes / %d allocations "+
		"(%.2f× bytes, %.2f× allocations)",
		half, smallBytes, smallAllocs, budgetPages, largeBytes, largeAllocs, byteRatio, allocRatio)

	for _, m := range []struct {
		what  string
		ratio float64
	}{
		{"allocated bytes", byteRatio},
		{"allocation count", allocRatio},
	} {
		if m.ratio > budgetMaxScalingRatio {
			t.Errorf("doubling the corpus from %d to %d pages multiplied %s by %.2f, over the %.1f ceiling.\n"+
				"Linear is 2.0 and quadratic is 4.0, so this says something in the corpus walk now "+
				"costs more than one pass per page. The candidates, in order of likelihood: a message "+
				"that embeds another page's data (the hreflang language-set mismatch already does — "+
				"see TestHreflangMismatchMessagesGrowQuadratically), a nested loop over targets, or a "+
				"map lookup replaced by a scan. Do NOT raise this ceiling: it buys one doubling of "+
				"corpus size and then trips again.",
				half, budgetPages, m.what, m.ratio, budgetMaxScalingRatio)
		}
	}
}
