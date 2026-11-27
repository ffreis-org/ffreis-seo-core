package seorules

import (
	"strings"
	"testing"

	"github.com/ffreis-org/ffreis-seo-core/pkg/outputcheck"
)

func urlset(locs ...string) []byte {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>`)
	b.WriteString(`<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">`)
	for _, loc := range locs {
		b.WriteString("<url><loc>" + loc + "</loc></url>")
	}
	b.WriteString(`</urlset>`)
	return []byte(b.String())
}

func sitemapMessages(t *testing.T, doc []byte) []string {
	t.Helper()
	var out []string
	for _, f := range (sitemapValid{base: base, xml: doc}).CheckAll(nil) {
		if f.Check != CheckSitemapValid {
			t.Errorf("finding carries check %q", f.Check)
		}
		out = append(out, f.Message)
	}
	return out
}

// Parity with 05-sitemap.py, case for case.
func TestSitemapParityWithThePythonItReplaces(t *testing.T) {
	cases := []struct {
		name string
		doc  []byte
		want string // substring, "" means no finding
	}{
		{"absent is skipped, not reported", nil, ""},
		{"empty file is skipped", []byte{}, ""},
		{"a well-formed sitemap on this site passes",
			urlset("https://example.com/", "https://example.com/pricing/"), ""},
		{"malformed XML fails",
			[]byte(`<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9"><url><loc>x`),
			"not well-formed XML"},
		{"no loc elements fails",
			[]byte(`<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9"></urlset>`),
			"declares no <loc>"},
		{"a relative loc fails", urlset("/pricing/"), "not an absolute URL"},
		{"a loc on another host fails",
			urlset("https://example.com/", "https://elsewhere.test/pricing/"),
			"is not under"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			msgs := sitemapMessages(t, c.doc)
			if c.want == "" {
				if len(msgs) != 0 {
					t.Fatalf("want no findings, got %v", msgs)
				}
				return
			}
			if !hasSubstr(msgs, c.want) {
				t.Fatalf("want a finding naming %q, got %v", c.want, msgs)
			}
		})
	}
}

// A sitemapindex nests <loc> differently; the Python's ".//sm:loc" matched it,
// so this must too.
func TestSitemapAcceptsASitemapIndex(t *testing.T) {
	doc := []byte(`<sitemapindex xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">` +
		`<sitemap><loc>https://example.com/sitemap-pages.xml</loc></sitemap>` +
		`</sitemapindex>`)
	if msgs := sitemapMessages(t, doc); len(msgs) != 0 {
		t.Errorf("a valid sitemap index reported %v", msgs)
	}
}

// The one deliberate divergence: the Python reported a namespace-less sitemap
// as having no URLs, which blames the wrong thing.
func TestSitemapNamesAMissingNamespaceAsTheDefect(t *testing.T) {
	doc := []byte(`<urlset><url><loc>https://example.com/</loc></url></urlset>`)
	msgs := sitemapMessages(t, doc)
	if !hasSubstr(msgs, "does not declare the sitemap namespace") {
		t.Errorf("want the namespace named, got %v", msgs)
	}
	if hasSubstr(msgs, "declares no <loc>") {
		t.Errorf("reported an empty sitemap when the fault is the namespace: %v", msgs)
	}
}

// sameSite's boundary check must apply here too, or a lookalike host counts as
// belonging to the site.
func TestSitemapRejectsALookalikeHost(t *testing.T) {
	if msgs := sitemapMessages(t, urlset("https://example.com.evil.test/")); !hasSubstr(msgs, "is not under") {
		t.Errorf("a lookalike host was accepted: %v", msgs)
	}
}

// Applicability is reported, never inferred: a site with no sitemap must not
// be credited with passing the check.
func TestAssessedReportsTheSitemapOnlyWhenThereIsOne(t *testing.T) {
	targets := []outputcheck.Target{{Route: "/", Lang: "en", HTML: completeHead("")}}
	if got := Assessed(targets, Options{BaseURL: base}); contains(got, CheckSitemapValid) {
		t.Errorf("no sitemap, yet reported as assessed: %v", got)
	}
	got := Assessed(targets, Options{BaseURL: base, Sitemap: urlset("https://example.com/")})
	if !contains(got, CheckSitemapValid) {
		t.Errorf("a sitemap was supplied but not reported as assessed: %v", got)
	}
}

func contains(haystack []string, needle string) bool {
	for _, s := range haystack {
		if s == needle {
			return true
		}
	}
	return false
}

// The check must be in the Suite whether or not an input carried a sitemap, or
// gate.ValidateAgainstChecks would pass and fail by accident.
func TestSuiteAlwaysRegistersTheSitemapCheck(t *testing.T) {
	for _, doc := range [][]byte{nil, urlset("https://example.com/")} {
		suite, err := Suite(Options{BaseURL: base, Sitemap: doc})
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, c := range suite.Corpus {
			if c.Name() == CheckSitemapValid {
				found = true
			}
		}
		if !found {
			t.Errorf("sitemap check missing from the suite (sitemap supplied: %v)", doc != nil)
		}
	}
}
