package htmlscan

import "testing"

func TestTitleText(t *testing.T) {
	cases := []struct {
		name string
		html string
		want string
	}{
		{"plain", `<head><title>Pricing</title></head>`, "Pricing"},
		{"trimmed", `<head><title>  Pricing  </title></head>`, "Pricing"},
		{"with attributes", `<head><title data-x="1">Pricing</title></head>`, "Pricing"},
		{"absent", `<head></head>`, ""},
		{"empty element", `<head><title></title></head>`, ""},
		{"whitespace only", `<head><title>   </title></head>`, ""},
		// A template fragment may emit an empty title before the real one; the
		// page should be judged on the one that has content.
		{"first empty, second real", `<head><title></title><title>Real</title></head>`, "Real"},
		// An unterminated title is a markup defect, not an untitled page, but
		// there is no text to return either.
		{"unterminated", `<head><title>Pricing`, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := TitleText(tc.html, Tokenize(tc.html)); got != tc.want {
				t.Errorf("TitleText = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestMetaContent(t *testing.T) {
	html := `<head>` +
		`<meta name="description" content="A description.">` +
		`<meta property="og:title" content="OG Title">` +
		`<meta name="robots" content="">` +
		`<meta name="DESCRIPTION" content="second">` +
		`</head>`
	tags := Tokenize(html)

	if got := MetaContent(tags, "name", "description"); got != "A description." {
		t.Errorf("description = %q", got)
	}
	// Matching is case-insensitive on the key, and the first match wins so a
	// duplicated tag does not change the answer.
	if got := MetaContent(tags, "name", "DeScRiPtIoN"); got != "A description." {
		t.Errorf("case-insensitive lookup = %q", got)
	}
	if got := MetaContent(tags, "property", "og:title"); got != "OG Title" {
		t.Errorf("og:title under property = %q", got)
	}
	// og:title is declared under `property`, so asking under `name` must not
	// find it — the two spellings are different claims.
	if got := MetaContent(tags, "name", "og:title"); got != "" {
		t.Errorf("og:title under name = %q, want empty", got)
	}
	if got := MetaContent(tags, "name", "absent"); got != "" {
		t.Errorf("absent = %q, want empty", got)
	}
	if got := MetaContent(tags, "name", "robots"); got != "" {
		t.Errorf("declared-empty robots content = %q, want empty", got)
	}
}

func TestMetaContentAnyPrefersPropertyThenFallsBack(t *testing.T) {
	both := `<head><meta property="og:image" content="prop"><meta name="og:image" content="name"></head>`
	if got := MetaContentAny(Tokenize(both), "og:image"); got != "prop" {
		t.Errorf("with both spellings = %q, want the specified `property` one", got)
	}
	nameOnly := `<head><meta name="og:image" content="name"></head>`
	if got := MetaContentAny(Tokenize(nameOnly), "og:image"); got != "name" {
		t.Errorf("name-only = %q, want the fallback honoured", got)
	}
	if got := MetaContentAny(Tokenize(`<head></head>`), "og:image"); got != "" {
		t.Errorf("absent = %q", got)
	}
}

func TestLinkHrefAndLinksWithRel(t *testing.T) {
	html := `<head>` +
		`<link rel="canonical" href="https://example.com/">` +
		`<link rel="alternate" hreflang="en" href="https://example.com/">` +
		`<link rel="alternate" hreflang="pt" href="https://example.com/pt/">` +
		`<link rel="stylesheet" href="/s.css">` +
		`</head>`
	tags := Tokenize(html)

	if got := LinkHref(tags, "canonical"); got != "https://example.com/" {
		t.Errorf("canonical = %q", got)
	}
	if got := LinkHref(tags, "CANONICAL"); got != "https://example.com/" {
		t.Errorf("rel match should be case-insensitive, got %q", got)
	}
	if got := LinkHref(tags, "icon"); got != "" {
		t.Errorf("absent rel = %q", got)
	}

	alts := LinksWithRel(tags, "alternate")
	if len(alts) != 2 {
		t.Fatalf("alternates = %d, want 2", len(alts))
	}
	// Tags rather than hrefs, because the caller needs hreflang paired with href.
	if alts[0].AttrValue("hreflang") != "en" || alts[1].AttrValue("hreflang") != "pt" {
		t.Errorf("alternates lost document order or the hreflang pairing: %+v", alts)
	}
	if LinksWithRel(tags, "none") != nil {
		t.Error("absent rel should return nil")
	}
}

func TestScriptBodies(t *testing.T) {
	html := `<head>` +
		`<script type="application/ld+json">{"a":1}</script>` +
		`<script>var x = 1 < 2;</script>` +
		`<script type="application/ld+json">
		   {"b":2}
		 </script>` +
		`</head>`
	got := ScriptBodies(html, Tokenize(html), "application/ld+json")
	if len(got) != 2 {
		t.Fatalf("bodies = %d, want 2: %q", len(got), got)
	}
	if got[0] != `{"a":1}` {
		t.Errorf("first body = %q", got[0])
	}
	// The `1 < 2` in the untyped script must not have derailed tokenizing.
	if want := `{"b":2}`; !contains(got[1], want) {
		t.Errorf("second body = %q, want it to contain %q", got[1], want)
	}
	if n := len(ScriptBodies(html, Tokenize(html), "text/javascript")); n != 0 {
		t.Errorf("unmatched type returned %d bodies", n)
	}
}

func TestScriptBodiesSkipsUnterminated(t *testing.T) {
	html := `<head><script type="application/ld+json">{"a":1}`
	if got := ScriptBodies(html, Tokenize(html), "application/ld+json"); len(got) != 0 {
		t.Errorf("unterminated script yielded %q — a markup defect is not a JSON-LD finding", got)
	}
}

func TestRawTextBetweenReportsUnclosedElement(t *testing.T) {
	html := `<head><title>Pricing`
	tags := Tokenize(html)
	var i int
	for j, tg := range tags {
		if tg.Name == "title" && !tg.Closing {
			i = j
		}
	}
	if _, ok := RawTextBetween(html, tags, i); ok {
		t.Error("unclosed element reported text — the caller must be able to tell `cannot tell` from `empty`")
	}
}

func contains(s, sub string) bool {
	return len(s) >= len(sub) && (func() bool {
		for i := 0; i+len(sub) <= len(s); i++ {
			if s[i:i+len(sub)] == sub {
				return true
			}
		}
		return false
	})()
}
