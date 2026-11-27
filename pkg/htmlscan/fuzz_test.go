package htmlscan

import (
	"strings"
	"testing"
)

// Fuzzing the only HTML parse in the module.
//
// Every page in both rule corpora reaches the rules through [Tokenize], and
// Tokenize is hand-rolled on purpose (see the header of htmlscan.go). The file
// header's premise — "the input is this compiler's own output … already gated
// by html-validate" — is no longer true: the audit product hands it a
// stranger's markup, so the properties the rules rely on have to hold for
// arbitrary bytes rather than for generated templates.
//
// What is asserted, for any input:
//
//   - no panic and no out-of-range index, in Tokenize or in any head accessor;
//   - termination: every tag offset strictly increases, which is the loop
//     variant the main scan depends on;
//   - every tag points at a real '<' in the input, carries a lowercase
//     non-empty name and a non-nil Attr map;
//   - the reported Line is exactly one plus the newlines before the tag, since
//     a finding's line number is the only thing that sends a reader to the
//     right place in the file;
//   - the head accessors return substrings of the input, never an index into
//     something that was not there;
//   - Tokenize is deterministic.
//
// The committed corpus in testdata/fuzz/FuzzTokenizeAndHeadAccessors carries
// the real-world shapes: unclosed tags, deep nesting, enormous attribute
// values, NUL bytes, invalid UTF-8 and lone surrogates, comments and doctypes
// and processing instructions that never close, CDATA, <script> containing
// markup and an unterminated <script>, a duplicated <head>, close-tag
// lookalikes, and the three JSON-LD shapes the README calls out — single
// object, array and @graph — because the array and @graph forms crashed the
// Python this replaced.

// maxFuzzDoc bounds one input.
//
// It is low on purpose. Tokenize is quadratic in two measured ways (see
// TestTokenizeAllocatesQuadraticallyInRawTextElements and
// BenchmarkTokenizeUnterminatedTagRun), so an unbounded input would spend the
// whole fuzz budget inside one mutation of a known-slow shape instead of
// finding a new one. The quadratic behaviour is pinned by those tests rather
// than left for the fuzzer to rediscover.
const maxFuzzDoc = 32 << 10

func FuzzTokenizeAndHeadAccessors(f *testing.F) {
	// The corpus on disk carries the interesting documents. These are the ones
	// a reader should see first.
	f.Add("")
	f.Add("<html><head><title>t</title></head><body></body></html>")

	f.Fuzz(func(t *testing.T, doc string) {
		if len(doc) > maxFuzzDoc {
			t.Skip("larger than maxFuzzDoc")
		}
		if knownLoweredOffsetDefect(doc) {
			t.Skip("quarantined: lowered-offset defect, see defects_test.go")
		}

		tags := Tokenize(doc)
		assertTagStream(t, doc, tags)

		if again := Tokenize(doc); !sameTags(tags, again) {
			t.Fatalf("Tokenize is not deterministic for %q", doc)
		}

		// The head accessors, each of which indexes back into doc by offset.
		assertSubstring(t, doc, "TitleText", TitleText(doc, tags), true)
		for _, key := range []string{"name", "property", "rel", "type", "", "charset"} {
			for _, want := range []string{"description", "robots", "og:title", "og:image", ""} {
				assertSubstring(t, doc, "MetaContent", MetaContent(tags, key, want), false)
			}
		}
		for _, want := range []string{"og:title", "og:description", "og:image", "twitter:card", ""} {
			assertSubstring(t, doc, "MetaContentAny", MetaContentAny(tags, want), false)
		}
		for _, rel := range []string{"canonical", "alternate", "stylesheet", ""} {
			assertSubstring(t, doc, "LinkHref", LinkHref(tags, rel), false)
			for _, tag := range LinksWithRel(tags, rel) {
				if tag.Name != "link" || tag.Closing {
					t.Errorf("LinksWithRel(%q) returned %+v, which is not an opening <link>", rel, tag)
				}
				_ = TokenRefs(tag.AttrValue("hreflang"))
			}
		}
		for _, typ := range []string{"application/ld+json", "text/javascript", ""} {
			for _, body := range ScriptBodies(doc, tags, typ) {
				assertSubstring(t, doc, "ScriptBodies", body, true)
			}
		}

		// Every index, including the last, so an off-by-one in the tags[i+1:]
		// scan would be a panic rather than a silent miss.
		for i := range tags {
			if body, ok := RawTextBetween(doc, tags, i); ok {
				assertSubstring(t, doc, "RawTextBetween", body, true)
			}
		}

		for id := range ElementIDs(tags) {
			assertSubstring(t, doc, "ElementIDs", id, false)
		}
		for ref := range LabelTargets(tags) {
			assertSubstring(t, doc, "LabelTargets", ref, false)
		}
	})
}

// knownLoweredOffsetDefect quarantines the one input class this target already
// found a crash in, so the remaining budget goes on finding a second one.
//
// indexCloseTag indexes the original document with an offset computed in
// strings.ToLower(document); whenever those two differ in length the tag stream
// is wrong, and often enough the index is out of range and Tokenize panics. The
// class is exactly "lowercasing changes the byte length", which is this
// predicate, and it is owned by
// TestTokenizeMisreadsADocumentWhoseLowercaseIsADifferentLength.
//
// REMOVE THIS, and the skip above, in the commit that fixes the defect. Leaving
// it in place afterwards would hide the regression it was written to describe.
func knownLoweredOffsetDefect(doc string) bool {
	return len(strings.ToLower(doc)) != len(doc)
}

func assertTagStream(t *testing.T, doc string, tags []Tag) {
	t.Helper()
	prev := -1
	for i, tag := range tags {
		switch {
		case tag.Offset < 0 || tag.Offset >= len(doc):
			t.Fatalf("tag %d offset %d is outside a %d-byte document", i, tag.Offset, len(doc))
		case doc[tag.Offset] != '<':
			t.Fatalf("tag %d offset %d points at %q, not '<'", i, tag.Offset, doc[tag.Offset])
		case tag.Offset <= prev:
			// The scan advances past each tag it emits; an offset that did not
			// move is the shape an unbounded loop would take.
			t.Fatalf("tag %d offset %d did not advance past %d", i, tag.Offset, prev)
		case tag.Name == "":
			t.Fatalf("tag %d has an empty name", i)
		case tag.Name != strings.ToLower(tag.Name):
			t.Fatalf("tag %d name %q is not lowercased", i, tag.Name)
		case tag.Attr == nil:
			// Rules test presence with the two-result lookup, which a nil map
			// serves correctly — but HasAttr on a nil map and a missing map are
			// indistinguishable bugs, so the contract is that it is never nil.
			t.Fatalf("tag %d (%q) has a nil Attr map", i, tag.Name)
		}
		if want := 1 + strings.Count(doc[:tag.Offset], "\n"); tag.Line != want {
			t.Fatalf("tag %d (%q) at offset %d reports line %d, want %d",
				i, tag.Name, tag.Offset, tag.Line, want)
		}
		prev = tag.Offset
	}
}

// assertSubstring checks that an accessor returned something that came out of
// the document rather than out of an index it had no right to.
//
// exact says whether the value is returned verbatim; the trimmed accessors
// (every AttrValue-based one, and TitleText) are checked after trimming.
func assertSubstring(t *testing.T, doc, who, got string, trimmed bool) {
	t.Helper()
	if got == "" {
		return
	}
	if strings.Contains(doc, got) {
		return
	}
	if trimmed && strings.Contains(strings.TrimSpace(doc), strings.TrimSpace(got)) {
		return
	}
	t.Fatalf("%s returned %q, which is not in the document", who, got)
}

func sameTags(a, b []Tag) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Name != b[i].Name || a[i].Closing != b[i].Closing ||
			a[i].Line != b[i].Line || a[i].Offset != b[i].Offset ||
			len(a[i].Attr) != len(b[i].Attr) {
			return false
		}
		for k, v := range a[i].Attr {
			if b[i].Attr[k] != v {
				return false
			}
		}
	}
	return true
}
