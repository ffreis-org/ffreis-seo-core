package htmlscan

import (
	"runtime"
	"strings"
	"testing"
	"time"
)

// The three defects FuzzTokenizeAndHeadAccessors found. All are now FIXED, and
// every test below asserts the fix; each keeps the original measurement as the
// record of what it was.
//
// They were pinned rather than fixed when first found, because pkg/seo and
// cmd/seo were being restructured in parallel and the value of that work was
// that it verified as a no-op. That restructuring has landed, so these are
// repairs now rather than records.
//
// Worst first:
//
//  1. Lowered-offset drift — wrong findings and a panic, on input a stranger
//     supplies.
//  2. Quadratic raw-text re-lowering — O(n*k) in the number of
//     <script>/<style> elements.
//  3. Quadratic rescan from every unterminated '<'.
//
// (2) and (3) were both reachable inside one 8 MiB page, which is what
// loader.DefaultLimits allows per file.

// ───────────────────────────────────────────────── 1. lowered-offset drift ──

// FIXED. indexCloseTag searched strings.ToLower(s) and then indexed s with the
// offset it found, which is only sound while the fold preserves length. It does
// not: one invalid UTF-8 byte, a latin-1 accent or a Kelvin sign is enough to
// move the resume point, and a long enough run of them moved it past the end of
// the string and panicked.
//
// Every case below is a document whose lowercase is a different length, which
// is asserted as a precondition — if that ever stops being true the test is no
// longer exercising anything.
func TestTokenizeHandlesDocumentsWhoseLowercaseIsADifferentLength(t *testing.T) {
	cases := []struct {
		name     string
		doc      string
		wantTags []string
	}{
		{
			name:     "one invalid UTF-8 byte before a title",
			doc:      "<p>\xff</p><title>t</title>",
			wantTags: []string{"p", "/p", "title", "/title"},
		},
		{
			// A latin-1 page: the single most likely encoding in a zip of an
			// older site, which is exactly what the product is handed.
			name:     "latin-1 accents before a title",
			doc:      "<p>caf\xe9 cr\xe8me</p><title>t</title>",
			wantTags: []string{"p", "/p", "title", "/title"},
		},
		{
			// The lowered copy is *shorter* here, so the old jump landed short
			// of the end tag rather than past it. Written as \u212a rather
			// than pasted: an editor that normalises it to ASCII "K" turns
			// this case into one that tests nothing, which has happened once.
			name:     "Kelvin sign before a title",
			doc:      "<p>\u212a\u212a\u212a\u212a</p><title>t</title>", // U+212A KELVIN SIGN
			wantTags: []string{"p", "/p", "title", "/title"},
		},
		{
			// Used to panic: enough drift to index past the end of the string.
			name:     "enough Kelvin signs to index backwards",
			doc:      "<p>" + strings.Repeat("\u212a", 20) + "</p><title>t</title>",
			wantTags: []string{"p", "/p", "title", "/title"},
		},
		{
			name:     "invalid UTF-8 inside the raw text itself",
			doc:      "<title>\xff\xff\xff\xff\xff\xff\xff\xff</title>",
			wantTags: []string{"title", "/title"},
		},
		{
			// The input FuzzTokenizeAndHeadAccessors crashed on, from the
			// committed seed testdata/fuzz/.../invalid-utf8.
			name:     "the seed that found this",
			doc:      "<p title=\"\xff\xfe\x80\">\xc3</p><title>\xf0\x9f</title>",
			wantTags: []string{"p", "/p", "title", "/title"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if drift := len(strings.ToLower(tc.doc)) - len(tc.doc); drift == 0 {
				t.Fatalf("precondition gone: ToLower no longer changes the length of %q", tc.doc)
			}
			got := tagStream(Tokenize(tc.doc))
			if strings.Join(got, " ") != strings.Join(tc.wantTags, " ") {
				t.Errorf("tag stream is %v, want %v", got, tc.wantTags)
			}
		})
	}
}

// The quiet half of the same defect, stated in the terms the product sells.
//
// A page with a complete head whose <title> contains one byte of latin-1 used
// to be reported as having no title, no description, no robots directive and no
// Open Graph tags, because every tag after the mis-measured <title> fell out of
// the stream. That is a paid report naming five defects a page does not have,
// and nothing downstream could tell it from a page that really was bare.
func TestHeadAccessorsSurviveALatin1Byte(t *testing.T) {
	doc := `<!doctype html><html><head><title>caf` + "\xe9" + `</title>` +
		`<meta name="description" content="d">` +
		`<meta name="robots" content="index,follow">` +
		`<meta property="og:title" content="t">` +
		`<meta property="og:description" content="od">` +
		`</head><body><h1>x</h1></body></html>`
	tags := Tokenize(doc)

	if got := MetaContent(tags, "name", "description"); got != "d" {
		t.Errorf("description = %q, want %q", got, "d")
	}
	if got := MetaContent(tags, "name", "robots"); got != "index,follow" {
		t.Errorf("robots = %q, want %q", got, "index,follow")
	}
	if got := MetaContentAny(tags, "og:title"); got != "t" {
		t.Errorf("og:title = %q, want %q", got, "t")
	}
	if got := MetaContentAny(tags, "og:description"); got != "od" {
		t.Errorf("og:description = %q, want %q", got, "od")
	}
}

// ─────────────────────────────────────── 2. quadratic raw-text re-lowering ──

// FIXED. indexCloseTag lowercased the whole document on every call, and it is
// called once per opening <script>, <style>, <textarea> or <title>, so a page
// with k such elements did k full passes over n bytes.
//
// Measured before the fix, with `<SCRIPT>var a=1;</SCRIPT>` repeated:
//
//	 250 elements   6.2 KB   1.7 MB allocated   (276x the document)    4 ms
//	 500 elements  12.5 KB   7.0 MB allocated   (557x)                16 ms
//	1000 elements  25.0 KB  27.7 MB allocated  (1108x)                55 ms
//	2000 elements  50.0 KB 115.6 MB allocated  (2312x)               220 ms
//	4000 elements 100.0 KB 428.2 MB allocated  (4282x)               926 ms
//
// Both columns quadrupled per doubling; extrapolated to the 8 MiB one page may
// hold, about 1.8 hours for a single Tokenize. indexCloseTag now compares bytes
// in place and allocates nothing, so doubling the elements roughly doubles the
// work instead of quadrupling it.
func TestTokenizeDoesNotRelowerThePagePerRawTextElement(t *testing.T) {
	const small, large = 500, 1000
	a := allocatedBy(func() { Tokenize(strings.Repeat(`<SCRIPT>var a=1;</SCRIPT>`, small)) })
	b := allocatedBy(func() { Tokenize(strings.Repeat(`<SCRIPT>var a=1;</SCRIPT>`, large)) })

	t.Logf("%d elements allocated %d bytes; %d elements allocated %d bytes", small, a, large, b)
	// The tag slice still grows with the element count, so allocation is
	// expected to roughly double. What must not come back is the per-element
	// copy of the whole document, which quadrupled it.
	if a > 0 {
		if ratio := float64(b) / float64(a); ratio > 3 {
			t.Errorf("doubling the raw-text elements multiplied allocation by %.2fx; "+
				"linear is ~2. indexCloseTag may be copying the document again.", ratio)
		}
	}
	// And in absolute terms: the old code allocated ~557x the document at
	// n=500. A small multiple of the input is the shape to hold.
	doc := strings.Repeat(`<SCRIPT>var a=1;</SCRIPT>`, large)
	if b > uint64(len(doc))*20 {
		t.Errorf("tokenizing %d bytes allocated %d bytes (%.0fx the document)",
			len(doc), b, float64(b)/float64(len(doc)))
	}
}

// ─────────────────────────────────── 3. quadratic rescan of unterminated '<' ──

// FIXED. parseTag scanned forward for a '>' and, finding none, reported
// failure; Tokenize then advanced one byte and tried again from the next '<',
// so a document of unterminated tags was rescanned from every one of them.
//
// Measured before the fix, with `<a ` repeated:
//
//	 2 000  ->   6 KB   4 ms
//	 4 000  ->  12 KB  16 ms
//	 8 000  ->  24 KB  65 ms
//	16 000  ->  48 KB 280 ms
//	32 000  ->  96 KB 1.18 s
//
// Four-fold per doubling, and 48 KB was already a quarter of a second;
// extrapolated to one 8 MiB page, about 2.5 hours. An unterminated tag now
// ends tokenization, which is also what a browser does at EOF.
//
// The ceiling is deliberately loose rather than close to the measurement. A
// timing assertion tight against the real number is a flake generator on a
// shared runner; this one cannot catch a 2x regression but will catch the next
// order of magnitude, which is what turns a slow audit into a dead worker.
func TestTokenizeDoesNotRescanFromEveryUnterminatedTag(t *testing.T) {
	const small, large = 16000, 32000
	measure := func(n int) (time.Duration, int) {
		doc := strings.Repeat("<a ", n)
		start := time.Now()
		tags := Tokenize(doc)
		return time.Since(start), len(tags)
	}

	a, tagsA := measure(small)
	b, tagsB := measure(large)
	t.Logf("%d unterminated tags: %v (%d tags); %d: %v (%d tags)", small, a, tagsA, large, b, tagsB)

	if tagsA != 0 || tagsB != 0 {
		t.Errorf("unterminated tags produced %d and %d tags, want 0", tagsA, tagsB)
	}
	if b > 500*time.Millisecond {
		t.Errorf("tokenizing %d unterminated tags took %v; it was 1.18s when the "+
			"per-'<' rescan was there and should now be microseconds", large, b)
	}
}

// ─────────────────────────────────────────────────────────────── plumbing ──

func tagStream(tags []Tag) []string {
	out := make([]string, 0, len(tags))
	for _, tag := range tags {
		if tag.Closing {
			out = append(out, "/"+tag.Name)
		} else {
			out = append(out, tag.Name)
		}
	}
	return out
}

func allocatedBy(fn func()) uint64 {
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	fn()
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc
}
