package seorules

import (
	"testing"

	"github.com/ffreis-org/ffreis-seo-core/pkg/outputcheck"
)

func robotsHead(canonical, robotsName, robotsContent string) string {
	meta := ""
	if robotsName != "" {
		meta = `<meta name="` + robotsName + `" content="` + robotsContent + `">`
	}
	return `<!doctype html><html lang="en"><head><title>T</title>` +
		`<meta name="description" content="A description.">` + meta +
		`<meta property="og:title" content="T">` +
		`<meta property="og:description" content="d">` +
		`<meta property="og:image" content="https://example.com/c.png">` +
		`<link rel="canonical" href="` + canonical + `">` +
		`</head><body><h1>T</h1></body></html>`
}

func messagesOf(fs []outputcheck.Finding) []string {
	out := make([]string, 0, len(fs))
	for _, f := range fs {
		out = append(out, f.Message)
	}
	return out
}

// ──────────────────────────────────────────────────────────── indexability ──

// The defect this check exists for: meta_complete required a robots tag but
// never read it, so a page shipping noindex satisfied the requirement and the
// audit came back clean. A noindex page is not ranked badly, it is absent.
func TestIndexableReportsNoindexOnTheFrontPage(t *testing.T) {
	targets := []outputcheck.Target{
		{Route: "/", Lang: "", HTML: robotsHead("https://example.com/", "robots", "noindex,nofollow")},
	}
	got := (indexable{origin: base}).CheckAll(targets)
	if !hasSubstr(messagesOf(got), "front page declares") {
		t.Fatalf("a noindex front page went unreported: %v", messagesOf(got))
	}
}

// A sitemap is a request to index. A page that is listed and also refuses is
// asking for two contradictory things, whichever one the owner meant.
func TestIndexableReportsNoindexOnAPageTheSitemapOffers(t *testing.T) {
	sitemap := []byte(`<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">` +
		`<url><loc>https://example.com/pricing/</loc></url></urlset>`)
	targets := []outputcheck.Target{
		{Route: "/pricing/", Lang: "", HTML: robotsHead("https://example.com/pricing/", "robots", "noindex")},
	}
	got := (indexable{origin: base, sitemap: sitemap}).CheckAll(targets)
	if !hasSubstr(messagesOf(got), "sitemap.xml lists it") {
		t.Fatalf("noindex on a sitemapped page went unreported: %v", messagesOf(got))
	}
}

// The case that decides whether this check is usable at all. A 404, a
// thank-you page or an internal search result is CORRECTLY noindexed. A gate
// that reports those is a gate that gets deleted.
func TestIndexableStaysSilentOnADeliberateExclusion(t *testing.T) {
	sitemap := []byte(`<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">` +
		`<url><loc>https://example.com/</loc></url></urlset>`)
	for _, route := range []string{"/404", "/thank-you/", "/search/"} {
		targets := []outputcheck.Target{
			{Route: "/", Lang: "", HTML: robotsHead("https://example.com/", "robots", "index,follow")},
			{Route: route, Lang: "", HTML: robotsHead("https://example.com"+route, "robots", "noindex")},
		}
		got := (indexable{origin: base, sitemap: sitemap}).CheckAll(targets)
		if len(got) != 0 {
			t.Errorf("%s: a deliberate exclusion was reported: %v", route, messagesOf(got))
		}
	}
}

func TestIndexableReadsCrawlerSpecificAndNoneDirectives(t *testing.T) {
	cases := []struct {
		name, metaName, content string
		want                    bool
	}{
		{"robots noindex", "robots", "noindex", true},
		{"robots none", "robots", "none", true},
		{"googlebot noindex", "googlebot", "noindex", true},
		{"bingbot noindex", "bingbot", "noindex", true},
		{"spacing and case", "robots", "  NoIndex , Follow ", true},
		{"index,follow is fine", "robots", "index,follow", false},
		{"nofollow alone is not noindex", "robots", "nofollow", false},
		{"noarchive is not noindex", "robots", "noarchive", false},
		{"nothing at all", "", "", false},
		// "noindexing" is not the directive; a substring match would fire.
		{"a word merely containing noindex", "robots", "noindexing", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			targets := []outputcheck.Target{
				{Route: "/", Lang: "", HTML: robotsHead("https://example.com/", c.metaName, c.content)},
			}
			got := (indexable{origin: base}).CheckAll(targets)
			if (len(got) > 0) != c.want {
				t.Errorf("content=%q: reported=%v want=%v (%v)", c.content, len(got) > 0, c.want, messagesOf(got))
			}
		})
	}
}

// A sitemap that does not parse is sitemap_valid's finding. This check must
// not also fail on it, or one defect is reported as two.
func TestIndexableIgnoresASitemapThatDoesNotParse(t *testing.T) {
	targets := []outputcheck.Target{
		{Route: "/pricing/", Lang: "", HTML: robotsHead("https://example.com/pricing/", "robots", "noindex")},
	}
	got := (indexable{origin: base, sitemap: []byte("<urlset><url><loc>x")}).CheckAll(targets)
	if len(got) != 0 {
		t.Errorf("reported against a corrupt sitemap: %v", messagesOf(got))
	}
}

// ─────────────────────────────────────────────────────── canonical identity ──

func TestCanonicalSelfAcceptsASelfReferentialCanonical(t *testing.T) {
	targets := []outputcheck.Target{
		{Route: "/", Lang: "", HTML: robotsHead("https://example.com/", "robots", "index")},
		{Route: "/pricing/", Lang: "", HTML: robotsHead("https://example.com/pricing/", "robots", "index")},
	}
	if got := (canonicalSelf{origin: base}).CheckAll(targets); len(got) != 0 {
		t.Errorf("self-referential canonicals reported: %v", messagesOf(got))
	}
}

// The gap: canonical_belongs_to_site only asked whether the URL was under the
// base, so a page canonicalising to the homepage passed while de-indexing
// itself.
func TestCanonicalSelfReportsAPageCanonicalisingToAnother(t *testing.T) {
	targets := []outputcheck.Target{
		{Route: "/", Lang: "", HTML: robotsHead("https://example.com/", "robots", "index")},
		{Route: "/pricing/", Lang: "", HTML: robotsHead("https://example.com/", "robots", "index")},
	}
	got := (canonicalSelf{origin: base}).CheckAll(targets)
	if !hasSubstr(messagesOf(got), "a different page in this build") {
		t.Fatalf("a page canonicalising to another went unreported: %v", messagesOf(got))
	}
	if len(got) != 1 {
		t.Errorf("want exactly the one offending page, got %v", messagesOf(got))
	}
}

// The reverse direction of the same bug, which an earlier draft of the
// partial-build discrimination excused: the root canonicalising to a
// subpage. Dropping "pricing" also yields the root, so without the
// language-shape test this was read as a partial build.
func TestCanonicalSelfReportsTheRootCanonicalisingToASubpage(t *testing.T) {
	targets := []outputcheck.Target{
		{Route: "/", Lang: "", HTML: robotsHead("https://example.com/pricing/", "robots", "index")},
		{Route: "/pricing/", Lang: "", HTML: robotsHead("https://example.com/pricing/", "robots", "index")},
	}
	if !hasSubstr(messagesOf((canonicalSelf{origin: base}).CheckAll(targets)), "a different page in this build") {
		t.Error("the root canonicalising to a subpage went unreported")
	}
}

// A one-language build's canonical correctly names the deployed /en/ URL that
// the artifact does not contain. Reporting it would fire on every page of
// several live sites.
func TestCanonicalSelfAcceptsADeployedLanguagePrefixTheBuildOmits(t *testing.T) {
	for _, prefix := range []string{"en", "pt", "pt-BR"} {
		targets := []outputcheck.Target{
			{Route: "/", Lang: "", HTML: robotsHead("https://example.com/"+prefix+"/", "robots", "index")},
			{Route: "/about/", Lang: "", HTML: robotsHead("https://example.com/"+prefix+"/about/", "robots", "index")},
		}
		if got := (canonicalSelf{origin: base}).CheckAll(targets); len(got) != 0 {
			t.Errorf("prefix %q: a correct deployed canonical was reported: %v", prefix, messagesOf(got))
		}
	}
}

func TestCanonicalSelfReportsACanonicalNamingNoPage(t *testing.T) {
	targets := []outputcheck.Target{
		{Route: "/", Lang: "", HTML: robotsHead("https://example.com/", "robots", "index")},
		{Route: "/pricing/", Lang: "", HTML: robotsHead("https://example.com/nope/", "robots", "index")},
	}
	if !hasSubstr(messagesOf((canonicalSelf{origin: base}).CheckAll(targets)), "names no page in this build") {
		t.Error("a canonical naming a nonexistent page went unreported")
	}
}

// Absent, relative and off-site canonicals all belong to
// canonical_belongs_to_site. Reporting them here too would double-count.
func TestCanonicalSelfLeavesTheOtherCanonicalDefectsAlone(t *testing.T) {
	for _, href := range []string{"", "/pricing/", "https://elsewhere.test/pricing/"} {
		targets := []outputcheck.Target{
			{Route: "/pricing/", Lang: "", HTML: robotsHead(href, "robots", "index")},
		}
		if got := (canonicalSelf{origin: base}).CheckAll(targets); len(got) != 0 {
			t.Errorf("canonical %q double-reported here: %v", href, messagesOf(got))
		}
	}
}

func TestLooksLikeLangPrefix(t *testing.T) {
	for _, s := range []string{"en", "pt", "pt-BR", "de", "jp", "zh-Hant"} {
		if !looksLikeLangPrefix(s) {
			t.Errorf("%q should look like a language prefix", s)
		}
	}
	for _, s := range []string{"", "a", "about", "pricing", "404", "EN", "en-", "-BR", "blog"} {
		if looksLikeLangPrefix(s) {
			t.Errorf("%q should NOT look like a language prefix", s)
		}
	}
}

// Both checks must be registered whatever the input, so the gate's drift
// guard cannot pass or fail by accident.
func TestSuiteAlwaysRegistersTheNewCorpusChecks(t *testing.T) {
	for _, doc := range [][]byte{nil, []byte(`<urlset/>`)} {
		suite, err := Suite(Options{BaseURL: base, Sitemap: doc})
		if err != nil {
			t.Fatal(err)
		}
		seen := map[string]bool{}
		for _, c := range suite.Corpus {
			seen[c.Name()] = true
		}
		for _, want := range []string{CheckIndexable, CheckCanonicalSelf} {
			if !seen[want] {
				t.Errorf("%s missing from the suite (sitemap supplied: %v)", want, doc != nil)
			}
		}
	}
}
