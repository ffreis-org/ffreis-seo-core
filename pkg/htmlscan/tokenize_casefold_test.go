package htmlscan

import (
	"strings"
	"testing"
	"time"
	"unicode"
)

// strings.ToLower is not length-preserving, which is the premise of the two
// bugs below. If this ever stops holding the guards can be simplified; until
// then it is why indexCloseTag may not search a lowercased copy.
func TestToLowerIsNotLengthPreserving(t *testing.T) {
	grows, shrinks := "Ⱥ", "K" // Ⱥ -> ⱥ (2->3), K -> k (3->1)
	if got := len(strings.ToLower(grows)); got <= len(grows) {
		t.Errorf("U+023A: want lowercase longer than %d, got %d", len(grows), got)
	}
	if got := len(strings.ToLower(shrinks)); got >= len(shrinks) {
		t.Errorf("U+212A: want lowercase shorter than %d, got %d", len(shrinks), got)
	}
	// Tag names are ASCII, where the fold *is* length-preserving -- that is
	// what makes equalASCIIFold sound.
	for r := rune('A'); r <= 'Z'; r++ {
		if len(string(unicode.ToLower(r))) != 1 {
			t.Fatalf("ASCII fold changed length for %q", r)
		}
	}
}

// A single length-growing rune in a <title> used to push the computed resume
// point past the end of the document and panic the caller mid-audit. The
// product's front door is fed by strangers' uploads, so this was reachable.
func TestTokenizeSurvivesLengthGrowingRawText(t *testing.T) {
	for _, n := range []int{1, 8, 9, 20, 200} {
		s := "<title>" + strings.Repeat("Ⱥ", n) + "</title>"
		tags := Tokenize(s)
		if len(tags) != 2 || tags[0].Name != "title" || !tags[1].Closing {
			t.Fatalf("n=%d: want <title></title>, got %+v", n, tags)
		}
	}
}

// The worse half of the same bug: no panic, just a wrong answer. Sliding the
// resume point past </title> swallows the rest of the head, so a page that
// declares every tag is reported as declaring none of them.
func TestTokenizeKeepsHeadTagsAfterNonASCIIRawText(t *testing.T) {
	for _, title := range []string{"KKK", "ȺȺȺ", "İstanbul", "Ünïcødé"} {
		s := `<html><head><title>` + title + `</title>` +
			`<meta name="description" content="d">` +
			`<meta property="og:title" content="t">` +
			`<link rel="canonical" href="https://example.com/">` +
			`</head><body><h1>x</h1></body></html>`
		seen := map[string]int{}
		for _, tg := range Tokenize(s) {
			if !tg.Closing {
				seen[tg.Name]++
			}
		}
		if seen["meta"] != 2 || seen["link"] != 1 || seen["h1"] != 1 {
			t.Errorf("title %q: lost head tags, saw meta=%d link=%d h1=%d",
				title, seen["meta"], seen["link"], seen["h1"])
		}
	}
}

func TestIndexCloseTagMatchesCaseInsensitivelyOnATagBoundary(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want int
	}{
		{"exact", "<style>a{}</style>", 10},
		{"uppercase end tag", "<style>a{}</STYLE>", 10},
		{"mixed case end tag", "<style>a{}</StYlE>", 10},
		{"longer name is not a match", "<style>a{}</styles></style>", 19},
		{"boundary via slash", "<style>a{}</style/>", 10},
		{"boundary via space", "<style>a{}</style >", 10},
		{"absent", "<style>a{}", -1},
		{"bare < in raw text", "<style>a<b{}</style>", 12},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			// 7 == len("<style>"), where Tokenize resumes.
			if got := indexCloseTag(c.in, 7, "style"); got != c.want {
				t.Errorf("indexCloseTag(%q) = %d, want %d", c.in, got, c.want)
			}
		})
	}
}

// An unterminated tag is where the second quadratic lived: every remaining '<'
// re-scanned the rest of the document. A browser drops the partial tag and
// stops at EOF rather than resuming one byte later, so so do we.
func TestTokenizeStopsAtAnUnterminatedTag(t *testing.T) {
	tags := Tokenize(`<p>ok</p><a href="`)
	if len(tags) != 2 || tags[0].Name != "p" || !tags[1].Closing {
		t.Fatalf("want the complete tags before the unterminated one, got %+v", tags)
	}
}

func TestTokenizeStillSkipsAStray(t *testing.T) {
	tags := Tokenize(`<p>a < b</p>`)
	if len(tags) != 2 {
		t.Fatalf("a stray '<' is text and must not stop the scan, got %+v", tags)
	}
}

// Both quadratics were reachable inside loader.DefaultLimits' 8MiB. Doubling
// the input must not quadruple the time. The bound is deliberately loose --
// this is a shape check on a shared runner, not a latency SLO.
func TestTokenizeScalesLinearlyOnPathologicalInput(t *testing.T) {
	if testing.Short() {
		t.Skip("timing-sensitive")
	}
	shapes := map[string]func(n int) string{
		"many raw-text elements": func(n int) string { return strings.Repeat("<script>a</script>", n) },
		"unterminated quotes":    func(n int) string { return strings.Repeat(`<a "`, n) },
	}
	for name, build := range shapes {
		t.Run(name, func(t *testing.T) {
			small := time.Duration(0)
			for _, n := range []int{20000, 40000} {
				in := build(n)
				start := time.Now()
				Tokenize(in)
				elapsed := time.Since(start)
				t.Logf("n=%d bytes=%d elapsed=%s", n, len(in), elapsed)
				if small == 0 {
					small = elapsed
					continue
				}
				if small > 0 && elapsed > 8*small+50*time.Millisecond {
					t.Errorf("doubling n took %s vs %s: superlinear", elapsed, small)
				}
			}
		})
	}
}

func BenchmarkTokenizeManyRawTextElements(b *testing.B) {
	in := strings.Repeat("<script>a</script>", 50000)
	b.SetBytes(int64(len(in)))
	for b.Loop() {
		Tokenize(in)
	}
}

func BenchmarkTokenizeUnterminatedQuotes(b *testing.B) {
	in := strings.Repeat(`<a "`, 50000)
	b.SetBytes(int64(len(in)))
	for b.Loop() {
		Tokenize(in)
	}
}
