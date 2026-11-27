package htmlscan

import (
	"fmt"
	"runtime"
	"strings"
	"testing"
	"time"
)

// Defects found by FuzzTokenizeAndHeadAccessors, pinned rather than fixed.
//
// None of these is fixed on this branch, deliberately. pkg/seo and cmd/seo are
// being restructured in parallel and the whole value of that work is that it
// verifies as a no-op against this suite; a tokenizer change landing beside it
// would forfeit that. Each test below asserts the behaviour as it is *today*,
// so the fix — whenever it lands — fails here and has to update the record.
//
// Severity order, worst first:
//
//  1. TestTokenizeMisreadsADocumentWhoseLowercaseIsADifferentLength
//     — wrong findings and a panic, on input a stranger supplies.
//  2. TestTokenizeAllocatesQuadraticallyInRawTextElements
//     — O(n²) time and memory in the number of <script>/<style> elements.
//  3. TestTokenizeRescansFromEveryUnterminatedTag
//     — O(n²) time in the number of unterminated '<'.
//
// (2) and (3) are both reachable inside one 8 MiB page, which is what
// loader.DefaultLimits allows per file.

// ───────────────────────────────────────────────── 1. lowered-offset drift ──

// indexCloseTag computes an offset in strings.ToLower(s) and then uses it to
// index s. Those two strings have the same length only while s is pure ASCII:
//
//   - an invalid UTF-8 byte is re-encoded as the three-byte U+FFFD, so the
//     lowered copy is *longer* (latin-1 and cp1252 bytes in an uploaded page
//     do this — "café" written as 0x63 0x61 0x66 0xE9 is invalid UTF-8);
//   - a few real code points lowercase to fewer bytes, so it is *shorter*
//     (U+212A KELVIN SIGN → "k", U+0130 İ, U+1E9E ẞ).
//
// Valid UTF-8 that merely contains accents is safe: 'é' lowercases to itself at
// the same length. The failure needs either invalid UTF-8 or one of that
// handful of code points — both of which an uploaded zip from a stranger
// routinely contains.
//
// Two consequences, and the quiet one is worse than the loud one.
func TestTokenizeMisreadsADocumentWhoseLowercaseIsADifferentLength(t *testing.T) {
	cases := []struct {
		name string
		doc  string
		// wantTags is the tag stream as it is produced today. The correct
		// stream is named in the comment beside each case.
		wantTags []string
		wantLoud bool // panics instead of returning
	}{
		{
			// Correct: [p /p title /title]. The </title> is dropped, because
			// the lowered copy is two bytes longer and the jump over the raw
			// text lands past the end tag.
			name:     "one invalid UTF-8 byte before a title",
			doc:      "<p>\xff</p><title>t</title>",
			wantTags: []string{"p", "/p", "title"},
		},
		{
			// Correct: [p /p title /title]. A latin-1 page — the single most
			// likely encoding in a zip of an older site.
			name:     "latin-1 accents before a title",
			doc:      "<p>caf\xe9 cr\xe8me</p><title>t</title>",
			wantTags: []string{"p", "/p", "title"},
		},
		{
			// Correct: [p /p title /title]. The lowered copy is *shorter* here,
			// so the jump lands short of the end tag rather than past it.
			name:     "Kelvin sign before a title",
			doc:      "<p>KKKK</p><title>t</title>",
			wantTags: []string{"p", "/p", "title"},
		},
		{
			name:     "enough Kelvin signs to index backwards",
			doc:      "<p>" + strings.Repeat("K", 20) + "</p><title>t</title>",
			wantLoud: true,
		},
		{
			name:     "invalid UTF-8 inside the raw text itself",
			doc:      "<title>\xff\xff\xff\xff\xff\xff\xff\xff</title>",
			wantLoud: true,
		},
		{
			// The input FuzzTokenizeAndHeadAccessors crashed on, from the
			// committed seed testdata/fuzz/.../invalid-utf8.
			name:     "the seed that found this",
			doc:      "<p title=\"\xff\xfe\x80\">\xc3</p><title>\xf0\x9f</title>",
			wantLoud: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if drift := len(strings.ToLower(tc.doc)) - len(tc.doc); drift == 0 {
				t.Fatalf("precondition gone: ToLower no longer changes the length of %q", tc.doc)
			}
			if tc.wantLoud {
				assertPanics(t, "Tokenize", func() { Tokenize(tc.doc) })
				return
			}
			got := tagStream(Tokenize(tc.doc))
			if strings.Join(got, " ") != strings.Join(tc.wantTags, " ") {
				t.Fatalf("tag stream is %v, and this test records it as %v.\n"+
					"If it is now the correct stream, the lowered-offset defect is fixed: "+
					"delete this case and the quarantine in fuzz_test.go.", got, tc.wantTags)
			}
		})
	}
}

// The quiet consequence, stated in the terms the product sells.
//
// A page with a complete head, whose <title> contains one byte of latin-1, is
// reported as having no title, no description, no robots directive and no Open
// Graph tags — because every tag after the mis-measured <title> is dropped from
// the stream. That is a paid report naming five defects a page does not have,
// and nothing downstream can tell it from a page that really is bare.
func TestHeadAccessorsLoseAWholeHeadAfterOneLatin1Byte(t *testing.T) {
	head := func(title string) string {
		return `<!DOCTYPE html><html><head><title>` + title + `</title>` +
			`<meta name="description" content="d"><meta name="robots" content="index">` +
			`<meta property="og:title" content="t">` +
			`<link rel="canonical" href="https://example.com/"></head><body><p>hi</p></body></html>`
	}

	ascii := head("Our cafe menu")
	tags := Tokenize(ascii)
	if TitleText(ascii, tags) != "Our cafe menu" ||
		MetaContent(tags, "name", "description") != "d" ||
		LinkHref(tags, "canonical") != "https://example.com/" {
		t.Fatal("the ASCII control page does not read correctly; the rest of this test means nothing")
	}

	latin1 := head("Our caf\xe9 menu")
	tags = Tokenize(latin1)
	for _, probe := range []struct {
		what string
		got  string
	}{
		{"TitleText", TitleText(latin1, tags)},
		{`MetaContent(name,"description")`, MetaContent(tags, "name", "description")},
		{`MetaContent(name,"robots")`, MetaContent(tags, "name", "robots")},
		{`MetaContentAny("og:title")`, MetaContentAny(tags, "og:title")},
		{`LinkHref("canonical")`, LinkHref(tags, "canonical")},
	} {
		if probe.got != "" {
			t.Errorf("%s returned %q — the lowered-offset defect appears to be fixed. "+
				"Update this test and drop the quarantine in fuzz_test.go.", probe.what, probe.got)
		}
	}
	if t.Failed() {
		return
	}
	t.Logf("recorded: one latin-1 byte in the <title> hides the entire head " +
		"(title, description, robots, og:title, canonical all read as absent)")
}

// ─────────────────────────────────────── 2. quadratic raw-text re-lowering ──

// indexCloseTag lowercases the *whole document* on every call, and it is called
// once per opening <script>, <style>, <textarea> or <title>. A page with k such
// elements therefore does k full passes over n bytes.
//
// Allocation is the half of that which can be asserted without timing anything:
// strings.ToLower returns its argument unchanged when the string is pure
// lowercase ASCII, so the allocation only shows when a tag name is uppercase —
// but the O(n·k) *scan* happens either way. Measured on this host, with
// `<SCRIPT>var a=1;</SCRIPT>` repeated:
//
//	 250 elements   6.2 KB   1.7 MB allocated   (276× the document)    4 ms
//	 500 elements  12.5 KB   7.0 MB allocated   (557×)                16 ms
//	1000 elements  25.0 KB  27.7 MB allocated  (1108×)                55 ms
//	2000 elements  50.0 KB 115.6 MB allocated  (2312×)               220 ms
//	4000 elements 100.0 KB 428.2 MB allocated  (4282×)               926 ms
//
// Both columns quadruple per doubling. Extrapolating the time to the 8 MiB that
// loader.DefaultLimits.MaxFileBytes permits in one page: about 1.8 hours for
// one Tokenize, and the audit tokenizes each page roughly six times.
func TestTokenizeAllocatesQuadraticallyInRawTextElements(t *testing.T) {
	const small, large = 500, 1000
	a := allocatedBy(func() { Tokenize(strings.Repeat(`<SCRIPT>var a=1;</SCRIPT>`, small)) })
	b := allocatedBy(func() { Tokenize(strings.Repeat(`<SCRIPT>var a=1;</SCRIPT>`, large)) })

	ratio := float64(b) / float64(a)
	t.Logf("%d elements allocated %d bytes; %d elements allocated %d bytes (%.2f×)",
		small, a, large, b, ratio)
	if ratio < 3 {
		t.Fatalf("doubling the number of raw-text elements multiplied allocation by %.2f, "+
			"not the ~4 this test records. If indexCloseTag no longer lowercases the whole "+
			"document per element, the defect is fixed: delete this test.", ratio)
	}
}

// ─────────────────────────────────── 3. quadratic rescan of unterminated '<' ──

// parseTag scans forward to a '>' and, finding none, reports failure; Tokenize
// then advances a single byte and tries again from the next '<'. A document of
// unterminated tags is therefore rescanned from every one of them.
//
// Measured on this host with `<a ` repeated:
//
//	 2 000  →   6 KB   4 ms
//	 4 000  →  12 KB  16 ms
//	 8 000  →  24 KB  65 ms
//	16 000  →  48 KB 280 ms
//	32 000  →  96 KB 1.18 s
//
// Four-fold per doubling again, and 48 KB is already a quarter of a second.
// Extrapolated to one 8 MiB page: about 2.5 hours.
//
// The ceiling asserted here is deliberately 30× the measurement rather than
// tight. A timing assertion on a shared CI runner that is close to the real
// number is a flake generator; one this loose cannot catch a 2× regression but
// will catch the next order of magnitude, which is the thing that turns a slow
// audit into a dead worker.
func TestTokenizeRescansFromEveryUnterminatedTag(t *testing.T) {
	const n = 16000
	doc := strings.Repeat("<a ", n)

	start := time.Now()
	tags := Tokenize(doc)
	elapsed := time.Since(start)

	if len(tags) != 0 {
		t.Errorf("%d unterminated tags produced %d tags, want 0", n, len(tags))
	}
	t.Logf("%d unterminated tags (%d bytes) tokenized in %v; measured 280ms on the "+
		"development host, so this is quadratic in the document length", n, len(doc), elapsed)
	if elapsed > 10*time.Second {
		t.Fatalf("tokenizing %d bytes of unterminated tags took %v (ceiling 10s, measured 280ms). "+
			"Either the per-'<' rescan got worse, or this runner is far slower than the one the "+
			"ceiling was set on — check BenchmarkTokenizeUnterminatedTagRun before loosening it.",
			len(doc), elapsed)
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

func assertPanics(t *testing.T, what string, fn func()) {
	t.Helper()
	defer func() {
		r := recover()
		if r == nil {
			t.Errorf("%s no longer panics on this input — the lowered-offset defect looks fixed. "+
				"Update this test and drop the quarantine in fuzz_test.go.", what)
			return
		}
		if _, ok := r.(runtime.Error); !ok {
			t.Errorf("%s panicked with %v (%T), want a runtime slice-bounds error", what, r, r)
			return
		}
		if msg := fmt.Sprint(r); !strings.Contains(msg, "slice bounds out of range") {
			t.Errorf("%s panicked with %q, want a slice-bounds error", what, msg)
		}
	}()
	fn()
}

func allocatedBy(fn func()) uint64 {
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	fn()
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc
}
