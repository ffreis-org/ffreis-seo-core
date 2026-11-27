package seorules

import (
	"strings"
	"testing"

	"github.com/ffreis-org/ffreis-seo-core/pkg/outputcheck"
)

const base = "https://example.com"

// completeHead is a page that satisfies every per-page rule, so a test can
// state the one thing it removes rather than restating the contract.
func completeHead(extra string) string {
	return `<!doctype html><html lang="en"><head>` +
		`<title>Pricing</title>` +
		`<meta name="description" content="What it costs.">` +
		`<meta name="robots" content="index,follow">` +
		`<meta property="og:title" content="Pricing">` +
		`<meta property="og:description" content="What it costs.">` +
		`<meta property="og:image" content="https://example.com/og.png">` +
		`<link rel="canonical" href="https://example.com/en/pricing/">` +
		extra +
		`</head><body><main>hi</main></body></html>`
}

func target(route, lang, html string) outputcheck.Target {
	return outputcheck.Target{Route: route, Lang: lang, HTML: html}
}

func messages(t *testing.T, c outputcheck.Check, tg outputcheck.Target) []string {
	t.Helper()
	return c.Check(tg)
}

// hasSubstr reports whether any message contains want, so a test asserts the
// identified defect without pinning prose that is meant to be edited.
func hasSubstr(msgs []string, want string) bool {
	for _, m := range msgs {
		if strings.Contains(m, want) {
			return true
		}
	}
	return false
}

func TestSuiteRequiresUsableBaseURL(t *testing.T) {
	for _, bad := range []string{"", "   ", "example.com", "//example.com"} {
		if _, err := Suite(Options{BaseURL: bad}); err == nil {
			t.Errorf("Suite(%q) = nil error, want refusal: a canonical rule with no origin to compare against silently passes a staging canonical", bad)
		}
	}
	if _, err := Suite(Options{BaseURL: "https://example.com/"}); err != nil {
		t.Errorf("Suite with trailing slash: %v", err)
	}
}

func TestMetaCompleteAcceptsAFullHead(t *testing.T) {
	if msgs := messages(t, metaComplete{}, target("/pricing/", "en", completeHead(""))); len(msgs) != 0 {
		t.Errorf("complete head reported %d findings: %v", len(msgs), msgs)
	}
}

func TestMetaCompleteNamesEachMissingTag(t *testing.T) {
	cases := []struct {
		name   string
		remove string
		want   string
	}{
		{"title", `<title>Pricing</title>`, "<title>"},
		{"description", `<meta name="description" content="What it costs.">`, "description"},
		{"robots", `<meta name="robots" content="index,follow">`, "robots"},
		{"og:title", `<meta property="og:title" content="Pricing">`, "og:title"},
		{"og:description", `<meta property="og:description" content="What it costs.">`, "og:description"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			html := strings.Replace(completeHead(""), tc.remove, "", 1)
			if html == completeHead("") {
				t.Fatalf("fixture did not change — %q is not in the complete head", tc.remove)
			}
			msgs := messages(t, metaComplete{}, target("/pricing/", "en", html))
			if !hasSubstr(msgs, tc.want) {
				t.Errorf("removing %s gave %v, want a finding naming %q", tc.name, msgs, tc.want)
			}
			if len(msgs) != 1 {
				t.Errorf("removing %s gave %d findings, want exactly 1: %v", tc.name, len(msgs), msgs)
			}
		})
	}
}

// An empty robots tag is a decision; no robots tag is an omission. The rule
// must not collapse the two, or it tells a site that deliberately declared
// defaults to declare them again.
func TestMetaCompleteAcceptsDeclaredEmptyRobots(t *testing.T) {
	html := strings.Replace(completeHead(""),
		`<meta name="robots" content="index,follow">`, `<meta name="robots" content="">`, 1)
	if msgs := messages(t, metaComplete{}, target("/", "en", html)); hasSubstr(msgs, "robots") {
		t.Errorf("declared-but-empty robots reported as missing: %v", msgs)
	}
}

// og: tags are specified with `property` but universally honoured under
// `name`. A rule that accepted only the specified spelling would report a
// defect on a page that works in every real consumer.
func TestMetaCompleteAcceptsOGUnderNameAttribute(t *testing.T) {
	html := strings.NewReplacer(
		`<meta property="og:title"`, `<meta name="og:title"`,
		`<meta property="og:description"`, `<meta name="og:description"`,
		`<meta property="og:image"`, `<meta name="og:image"`,
	).Replace(completeHead(""))
	if msgs := messages(t, metaComplete{}, target("/", "en", html)); len(msgs) != 0 {
		t.Errorf("og: under name= reported %v", msgs)
	}
}

func TestMetaCompleteSeparatesRelativeOGImageFromMissingOne(t *testing.T) {
	html := strings.Replace(completeHead(""),
		`content="https://example.com/og.png"`, `content="/og.png"`, 1)
	msgs := messages(t, metaComplete{}, target("/", "en", html))
	if !hasSubstr(msgs, "not an absolute URL") {
		t.Errorf("relative og:image gave %v, want an absoluteness finding", msgs)
	}
	// A broken implementation of a decision already taken is a defect, so it
	// belongs here; the absence of the asset is a decision and belongs to
	// socialPreviewAsset. A relative tag must not also report as absent.
	if n := len(messages(t, socialPreviewAsset{}, target("/", "en", html))); n != 0 {
		t.Errorf("relative og:image also reported as absent — the two have different fixes")
	}
}

func TestSocialPreviewAssetIsSeparateFromMetaCompleteness(t *testing.T) {
	without := strings.Replace(completeHead(""),
		`<meta property="og:image" content="https://example.com/og.png">`, "", 1)

	// Absence must not reach meta_complete, which is scored as a defect.
	if msgs := messages(t, metaComplete{}, target("/", "en", without)); len(msgs) != 0 {
		t.Errorf("missing og:image leaked into meta_complete, where it would be scored as a defect: %v", msgs)
	}
	if msgs := messages(t, socialPreviewAsset{}, target("/", "en", without)); len(msgs) != 1 {
		t.Errorf("missing og:image gave %d findings from its own check, want 1", len(msgs))
	}
	if msgs := messages(t, socialPreviewAsset{}, target("/", "en", completeHead(""))); len(msgs) != 0 {
		t.Errorf("present og:image reported: %v", msgs)
	}
}

func TestCanonicalBelongs(t *testing.T) {
	cases := []struct {
		name string
		href string
		want string // "" means no finding
	}{
		{"absent", "", "no <link"},
		{"relative", "/pricing/", "not absolute"},
		{"other site", "https://competitor.test/pricing/", "points outside"},
		{"staging host", "https://staging.example.net/pricing/", "points outside"},
		{"on site", "https://example.com/en/pricing/", ""},
		{"origin itself", "https://example.com", ""},
		{"with query", "https://example.com?x=1", ""},
		// Without a boundary check this passes, and a lookalike domain would
		// read as belonging to the site.
		{"prefix lookalike", "https://example.com.evil.test/", "points outside"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			html := completeHead("")
			if tc.href == "" {
				html = strings.Replace(html, `<link rel="canonical" href="https://example.com/en/pricing/">`, "", 1)
			} else {
				html = strings.Replace(html, `href="https://example.com/en/pricing/"`, `href="`+tc.href+`"`, 1)
			}
			msgs := messages(t, canonicalBelongs{base: base}, target("/pricing/", "en", html))
			if tc.want == "" {
				if len(msgs) != 0 {
					t.Errorf("canonical %q reported %v, want none", tc.href, msgs)
				}
				return
			}
			if !hasSubstr(msgs, tc.want) {
				t.Errorf("canonical %q gave %v, want a finding naming %q", tc.href, msgs, tc.want)
			}
		})
	}
}

func ldScript(body string) string {
	return `<script type="application/ld+json">` + body + `</script>`
}

func TestJSONLDValid(t *testing.T) {
	cases := []struct {
		name string
		body string
		want string // "" means no finding
	}{
		{
			name: "well-formed object",
			body: `{"@context":"https://schema.org","@type":"Organization","name":"X"}`,
		},
		{
			// The Python this replaces called .get() on the parsed value, so
			// this shape raised AttributeError and failed the whole step with
			// a traceback rather than reporting anything.
			name: "array of objects",
			body: `[{"@context":"https://schema.org","@type":"Organization"},
			        {"@context":"https://schema.org","@type":"WebSite"}]`,
		},
		{
			name: "array with one untyped member",
			body: `[{"@context":"https://schema.org","@type":"Organization"},
			        {"@context":"https://schema.org"}]`,
			want: "entry 2",
		},
		{
			// An @graph wrapper carries no @type by design; requiring one here
			// would report every correctly-built multi-entity block.
			name: "graph wrapper",
			body: `{"@context":"https://schema.org","@graph":[{"@type":"Organization"},{"@type":"WebSite"}]}`,
		},
		{
			name: "graph member without a type",
			body: `{"@context":"https://schema.org","@graph":[{"@type":"Organization"},{"name":"X"}]}`,
			want: "@graph entry 2",
		},
		{
			name: "malformed JSON",
			body: `{"@context":"https://schema.org",}`,
			want: "not valid JSON",
		},
		{
			name: "no context",
			body: `{"@type":"Organization"}`,
			want: "no @context",
		},
		{
			name: "wrong vocabulary",
			body: `{"@context":"https://example.org/ns","@type":"Organization"}`,
			want: "rather than schema.org",
		},
		{
			name: "no type",
			body: `{"@context":"https://schema.org","name":"X"}`,
			want: "no @type",
		},
		{
			name: "empty block",
			body: `   `,
			want: "is empty",
		},
		{
			name: "scalar",
			body: `"nope"`,
			want: "not a JSON object or list",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			msgs := messages(t, jsonLDValid{}, target("/", "en", completeHead(ldScript(tc.body))))
			if tc.want == "" {
				if len(msgs) != 0 {
					t.Errorf("reported %v, want none", msgs)
				}
				return
			}
			if !hasSubstr(msgs, tc.want) {
				t.Errorf("got %v, want a finding naming %q", msgs, tc.want)
			}
		})
	}
}

// A page with no structured data at all is not a defect this check reports —
// whether a page *should* carry it is a recommendation, not a validity
// question, and conflating the two makes the check fire on every plain page.
func TestJSONLDSilentWhenAbsent(t *testing.T) {
	if msgs := messages(t, jsonLDValid{}, target("/", "en", completeHead(""))); len(msgs) != 0 {
		t.Errorf("page with no JSON-LD reported %v", msgs)
	}
}

// ───────────────────────────────────────────────────────────────── hreflang ──

func hreflangHead(pairs ...string) string {
	var b strings.Builder
	for i := 0; i+1 < len(pairs); i += 2 {
		b.WriteString(`<link rel="alternate" hreflang="` + pairs[i] + `" href="` + pairs[i+1] + `">`)
	}
	return completeHead(b.String())
}

// The corpora below are hand-built, so they must be built in the shape the
// loader actually produces: loader.split strips a language prefix from Route
// and puts it in Lang. A Target with Route "/pt/pricing/" and Lang "pt" is a
// page at /pt/pt/pricing/ and describes no real site -- that incoherence is
// what let a resolution bug sit green here for the whole life of the package.
// See loader_identity_test.go, which builds its corpus with the real loader.
func TestHreflangSilentOnSingleLanguageSite(t *testing.T) {
	got := hreflangReciprocal{origin: base}.CheckAll([]outputcheck.Target{
		target("/", "en", completeHead("")),
		target("/pricing/", "en", completeHead("")),
	})
	if len(got) != 0 {
		t.Errorf("site with no hreflang reported %v — that is advice to annotate translations that do not exist", got)
	}
}

func TestHreflangAcceptsAReciprocalPair(t *testing.T) {
	en := hreflangHead(
		"en", "https://example.com/en/pricing/",
		"pt", "https://example.com/pt/pricing/",
		"x-default", "https://example.com/en/pricing/")
	pt := hreflangHead(
		"en", "https://example.com/en/pricing/",
		"pt", "https://example.com/pt/pricing/",
		"x-default", "https://example.com/en/pricing/")
	got := hreflangReciprocal{origin: base}.CheckAll([]outputcheck.Target{
		target("/pricing/", "en", en),
		target("/pricing/", "pt", pt),
	})
	if len(got) != 0 {
		t.Errorf("reciprocal pair reported %v", got)
	}
}

func TestHreflangFindings(t *testing.T) {
	bothLangs := func(extra ...string) []string {
		return append([]string{
			"en", "https://example.com/en/pricing/",
			"pt", "https://example.com/pt/pricing/",
			"x-default", "https://example.com/en/pricing/",
		}, extra...)
	}

	t.Run("relative href", func(t *testing.T) {
		en := hreflangHead("en", "/en/pricing/", "pt", "https://example.com/pt/pricing/", "x-default", "https://example.com/en/pricing/")
		got := hreflangReciprocal{origin: base}.CheckAll([]outputcheck.Target{
			target("/pricing/", "en", en),
			target("/pricing/", "pt", hreflangHead(bothLangs()...)),
		})
		if !findingNaming(got, "not an absolute URL") {
			t.Errorf("got %v, want an absoluteness finding", got)
		}
	})

	t.Run("missing x-default", func(t *testing.T) {
		noDefault := hreflangHead("en", "https://example.com/en/pricing/", "pt", "https://example.com/pt/pricing/")
		got := hreflangReciprocal{origin: base}.CheckAll([]outputcheck.Target{
			target("/pricing/", "en", noDefault),
			target("/pricing/", "pt", noDefault),
		})
		if !findingNaming(got, "no x-default") {
			t.Errorf("got %v, want an x-default finding", got)
		}
	})

	t.Run("inconsistent language set", func(t *testing.T) {
		got := hreflangReciprocal{origin: base}.CheckAll([]outputcheck.Target{
			target("/pricing/", "en", hreflangHead(bothLangs()...)),
			target("/pricing/", "pt", hreflangHead(bothLangs("de", "https://example.com/de/pricing/")...)),
		})
		if !findingNaming(got, "advertises languages") {
			t.Errorf("got %v, want an inconsistent-set finding", got)
		}
	})

	t.Run("one-way link", func(t *testing.T) {
		got := hreflangReciprocal{origin: base}.CheckAll([]outputcheck.Target{
			target("/pricing/", "en", hreflangHead(bothLangs()...)),
			target("/pricing/", "pt", completeHead("")), // declares nothing back
		})
		if !findingNaming(got, "declares no hreflang of its own") {
			t.Errorf("got %v, want a one-way finding", got)
		}
	})

	t.Run("alternate names a page that was not audited", func(t *testing.T) {
		got := hreflangReciprocal{origin: base}.CheckAll([]outputcheck.Target{
			target("/pricing/", "en", hreflangHead(bothLangs()...)),
		})
		if !findingNaming(got, "was not found in the pages audited") {
			t.Errorf("got %v, want a broken-alternate finding", got)
		}
	})

	// An alternate hosted on a different domain is a legitimate arrangement
	// (a country site on its own ccTLD). Reporting it would be wrong.
	t.Run("off-site alternate is not a defect", func(t *testing.T) {
		pairs := []string{
			"en", "https://example.com/en/pricing/",
			"pt", "https://example.com.br/pricing/",
			"x-default", "https://example.com/en/pricing/",
		}
		got := hreflangReciprocal{origin: base}.CheckAll([]outputcheck.Target{
			target("/pricing/", "en", hreflangHead(pairs...)),
		})
		for _, f := range got {
			if strings.Contains(f.Message, "example.com.br") {
				t.Errorf("off-site alternate reported: %v", f.Message)
			}
		}
	})
}

// Route identity must survive the URL-style differences the previous
// file-guessing resolution tripped on.
func TestHreflangRouteNormalisation(t *testing.T) {
	en := hreflangHead(
		"en", "https://example.com/en/pricing/index.html",
		"pt", "https://example.com/pt/pricing",
		"x-default", "https://example.com/en/pricing/")
	pt := hreflangHead(
		"en", "https://example.com/en/pricing/index.html",
		"pt", "https://example.com/pt/pricing",
		"x-default", "https://example.com/en/pricing/")
	got := hreflangReciprocal{origin: base}.CheckAll([]outputcheck.Target{
		target("/pricing/", "en", en),
		target("/pricing/", "pt", pt),
	})
	if len(got) != 0 {
		t.Errorf("equivalent routes spelled differently reported %v", got)
	}
}

func TestSuiteRunsEveryCheck(t *testing.T) {
	suite, err := Suite(Options{BaseURL: base})
	if err != nil {
		t.Fatal(err)
	}
	bare := `<!doctype html><html><head></head><body></body></html>`
	got := suite.Run([]outputcheck.Target{target("/", "en", bare)})
	seen := map[string]bool{}
	for _, f := range got {
		seen[f.Check] = true
	}
	for _, want := range []string{CheckMetaComplete, CheckCanonicalBelongs} {
		if !seen[want] {
			t.Errorf("a page with an empty head produced no %s finding; got %v", want, seen)
		}
	}
}

func findingNaming(fs []outputcheck.Finding, want string) bool {
	for _, f := range fs {
		if strings.Contains(f.Message, want) {
			return true
		}
	}
	return false
}
