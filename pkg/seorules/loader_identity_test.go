package seorules

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/ffreis-org/ffreis-seo-core/pkg/loader"
	"github.com/ffreis-org/ffreis-seo-core/pkg/outputcheck"
)

// The hreflang corpus check indexes the pages it audited and then looks an
// href up in that index. Both sides must agree on what identifies a page.
// They did not: loader.split moves the language prefix out of Route and into
// Lang, so a loaded /pt/pricing/ page has Route "/pricing/", while an href of
// "https://example.com/pt/pricing/" resolves to "pt/pricing". The lookup
// could never hit, so every alternate on every language-prefixed site was
// reported as broken.
//
// These tests build their corpus with the real loader for that reason. The
// hand-built Targets elsewhere in this file pass Route "/pt/pricing/", a
// shape the loader does not produce, which is exactly why they stayed green.
func writeSite(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for rel, body := range files {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func loadSite(t *testing.T, files map[string]string, langs ...string) []outputcheck.Target {
	t.Helper()
	site, err := loader.FromDir(writeSite(t, files), loader.Options{Langs: langs})
	if err != nil {
		t.Fatalf("FromDir: %v", err)
	}
	if len(site.Targets) != len(files) {
		t.Fatalf("loaded %d targets from %d files", len(site.Targets), len(files))
	}
	return site.Targets
}

// bilingualPair is a correctly annotated two-language site: each page lists
// both languages plus x-default, and each points back at the other.
func bilingualPair(enHref, ptHref string) map[string]string {
	head := hreflangHead(
		"en", enHref,
		"pt", ptHref,
		"x-default", enHref)
	return map[string]string{
		"en/pricing/index.html": head,
		"pt/pricing/index.html": head,
	}
}

func TestHreflangAcceptsACorrectlyAnnotatedLoadedSite(t *testing.T) {
	targets := loadSite(t,
		bilingualPair("https://example.com/en/pricing/", "https://example.com/pt/pricing/"),
		"en", "pt")
	for _, tg := range targets {
		t.Logf("loader produced Route=%q Lang=%q", tg.Route, tg.Lang)
	}
	got := hreflangReciprocal{origin: base}.CheckAll(targets)
	if len(got) != 0 {
		for _, f := range got {
			t.Errorf("correctly annotated bilingual site reported: %s", f.Message)
		}
	}
}

// The same site written in the other URL style the fleet emits. An href of
// "/pt/pricing.html" must resolve to the same page as the file pt/pricing.html.
func TestHreflangResolvesTheFlatHTMLURLStyle(t *testing.T) {
	head := hreflangHead(
		"en", "https://example.com/en/pricing.html",
		"pt", "https://example.com/pt/pricing.html",
		"x-default", "https://example.com/en/pricing.html")
	targets := loadSite(t, map[string]string{
		"en/pricing.html": head,
		"pt/pricing.html": head,
	}, "en", "pt")
	got := hreflangReciprocal{origin: base}.CheckAll(targets)
	if len(got) != 0 {
		for _, f := range got {
			t.Errorf("flat .html style reported: %s", f.Message)
		}
	}
}

// A genuinely broken alternate must still be reported, or the fix above would
// have been achieved by never looking anything up.
func TestHreflangStillReportsAnAlternateThatIsNotThere(t *testing.T) {
	head := hreflangHead(
		"en", "https://example.com/en/pricing/",
		"pt", "https://example.com/pt/precos/", // no such page
		"x-default", "https://example.com/en/pricing/")
	targets := loadSite(t, map[string]string{
		"en/pricing/index.html": head,
		"pt/pricing/index.html": head,
	}, "en", "pt")
	got := hreflangReciprocal{origin: base}.CheckAll(targets)
	if !findingNaming(got, "was not found in the pages audited") {
		t.Errorf("a missing alternate went unreported: %v", got)
	}
}

// An alternate on another host is a legitimate choice, not a defect.
func TestHreflangTreatsAnotherHostAsOffSite(t *testing.T) {
	head := hreflangHead(
		"en", "https://example.com/en/pricing/",
		"pt", "https://example.com/pt/pricing/",
		"de", "https://example.de/preise/",
		"x-default", "https://example.com/en/pricing/")
	targets := loadSite(t, bilingualPairWith(head), "en", "pt")
	got := hreflangReciprocal{origin: base}.CheckAll(targets)
	for _, f := range got {
		if findingNaming([]outputcheck.Finding{f}, "example.de") {
			t.Errorf("off-site alternate reported: %s", f.Message)
		}
	}
}

func bilingualPairWith(head string) map[string]string {
	return map[string]string{
		"en/pricing/index.html": head,
		"pt/pricing/index.html": head,
	}
}

// A per-language deployment audits one subtree and wants the canonical check
// strict about it, which means BaseURL carries a path. Resolving hreflang
// against that same prefixed value silently classified every cross-language
// alternate as off-site, deleting reciprocity rather than reporting it. The
// origin is therefore derived from BaseURL, not reused from it.
func TestSuiteSeparatesTheOriginFromTheCanonicalBase(t *testing.T) {
	suite, err := Suite(Options{BaseURL: "https://example.com/pt/"})
	if err != nil {
		t.Fatalf("Suite: %v", err)
	}
	var corpus hreflangReciprocal
	for _, c := range suite.Corpus {
		if h, ok := c.(hreflangReciprocal); ok {
			corpus = h
		}
	}
	if corpus.origin != "https://example.com" {
		t.Errorf("hreflang origin = %q, want the bare origin", corpus.origin)
	}

	var canon canonicalBelongs
	for _, r := range suite.Rules {
		for _, c := range r.Checks {
			if cb, ok := c.(canonicalBelongs); ok {
				canon = cb
			}
		}
	}
	if canon.base != "https://example.com/pt" {
		t.Errorf("canonical base = %q, want the full prefixed base", canon.base)
	}

	// And the canonical check must use it: a /pt page canonicalising into /en
	// is pointing at a different page, which is the leakage the path is for.
	msgs := canon.Check(target("/pricing/", "pt", completeHead(
		`<link rel="canonical" href="https://example.com/en/pricing/">`)))
	if len(msgs) == 0 {
		t.Errorf("canonical pointing outside the audited subtree was accepted")
	}
}

// The fleet builds a multi-language site one language at a time, so a dist can
// hold one language's pages at its root while every page's hreflang set points
// at /en/ and /pt/. Those alternates exist in production and are simply absent
// from the artifact. Reporting them fired on every page of every such site.
func TestHreflangDoesNotReportAlternatesTheInputOmits(t *testing.T) {
	head := hreflangHead(
		"en", "https://example.com/en/about.html",
		"pt-BR", "https://example.com/pt/about.html",
		"x-default", "https://example.com/en/about.html")
	// A one-language build: flat pages at the root, no language subtrees.
	targets := loadSite(t, map[string]string{"about.html": head})
	got := hreflangReciprocal{origin: base}.CheckAll(targets)
	for _, f := range got {
		t.Errorf("one-language build of a translated site reported: %s", f.Message)
	}
}

// The discrimination must not be bought by never reporting anything: an
// alternate naming a page that is absent for no good reason is still a defect.
func TestHreflangStillReportsAMissingPageInACoveredSubtree(t *testing.T) {
	head := hreflangHead(
		"en", "https://example.com/en/about/",
		"pt", "https://example.com/pt/sobre/", // pt/ is in the input; this page is not
		"x-default", "https://example.com/en/about/")
	targets := loadSite(t, map[string]string{
		"en/about/index.html": head,
		"pt/about/index.html": head,
	}, "en", "pt")
	if !findingNaming(hreflangReciprocal{origin: base}.CheckAll(targets), "was not found in the pages audited") {
		t.Error("a genuinely absent alternate went unreported")
	}
}

// A page's hreflang tag and the directory it is built into are different
// things, and are routinely spelled differently: a Brazilian Portuguese tree
// served from /pt/ advertises hreflang="pt-BR". Comparing the advertised tag
// against the directory name reported two correctly reciprocal production
// sites as one-way.
func TestHreflangAcceptsARegionQualifiedTagOverAPlainDirectory(t *testing.T) {
	head := hreflangHead(
		"en", "https://example.com/en/",
		"pt-BR", "https://example.com/pt/",
		"x-default", "https://example.com/en/")
	targets := loadSite(t, map[string]string{
		"en/index.html": head,
		"pt/index.html": head,
	}, "en", "pt")
	for _, f := range (hreflangReciprocal{origin: base}).CheckAll(targets) {
		t.Errorf("pt/ advertising pt-BR reported as one-way: %s", f.Message)
	}
}

// Reciprocity by resolved path must still catch a genuinely one-way pair.
func TestHreflangReportsAPairThatDoesNotLinkBack(t *testing.T) {
	en := hreflangHead(
		"en", "https://example.com/en/",
		"pt", "https://example.com/pt/",
		"x-default", "https://example.com/en/")
	// pt lists only itself, so it never names the English page.
	pt := hreflangHead(
		"pt", "https://example.com/pt/",
		"x-default", "https://example.com/pt/")
	targets := loadSite(t, map[string]string{
		"en/index.html": en,
		"pt/index.html": pt,
	}, "en", "pt")
	got := hreflangReciprocal{origin: base}.CheckAll(targets)
	if !findingNaming(got, "does not list this one as an alternate") {
		t.Errorf("a one-way pair went unreported: %v", got)
	}
}
