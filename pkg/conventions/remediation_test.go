package conventions

import (
	"strings"
	"testing"
)

// This file pins remediation text — the sentence a finding tells a human to
// act on — where getting it wrong is a defect in its own right.
//
// It exists because of a real regression that every other check missed. This
// package was lifted out of ffreis-website-compiler, and the compiler then
// reverted the sitemap advice in PR #159 while the lifted copy kept the old
// wording. Nothing failed: no test anywhere asserted on that string, so a
// fully green suite still shipped advice that, if followed, would publish
// account, cart, checkout and login URLs in a sitemap. A rule's prose is part
// of its behaviour, and prose with a known-wrong version needs a test like any
// other branch.
//
// It is this library's own file rather than an edit to rules_cleanurls_test.go
// so that the compiler's unchanged test files stay byte-comparable against
// this package — see hack/verify-compiler-parity.sh.

// sitemapWithFlatURL is the minimum input that reaches the sitemap branch of
// no-html-extension-urls.
const sitemapWithFlatURL = `<urlset><url><loc>https://x.test/login.html</loc></url></urlset>`

func TestNoHTMLExtensionURLsAdvisesEditingACommittedSitemap(t *testing.T) {
	// Generation has no robots:noindex awareness, so "let the build emit one"
	// trades a wasted redirect for an indexing leak. forma's sitemap is
	// committed on purpose and its Makefile records why. Compiler PR #159.
	got := ruleNoHTMLExtensionURLs.Scan("sitemap.xml", sitemapWithFlatURL)
	if len(got) != 1 {
		t.Fatalf("got %d finding(s), want 1: %+v", len(got), got)
	}
	detail := got[0].Detail

	for _, want := range []string{
		"Drop the extension",
		"edit it in place",
		"do NOT delete it",
		"robots:noindex",
		"account, cart, checkout and login URLs",
	} {
		if !strings.Contains(detail, want) {
			t.Errorf("remediation text must say %q; got:\n%s", want, detail)
		}
	}
}

func TestNoHTMLExtensionURLsNeverAdvisesDeletingASitemap(t *testing.T) {
	// The pre-#159 wording verbatim. Asserting the absence of the bad advice
	// and not only the presence of the good advice is deliberate: the two can
	// coexist in one paragraph, and the reverted sentence is the one that
	// causes the harm.
	got := ruleNoHTMLExtensionURLs.Scan("sitemap.xml", sitemapWithFlatURL)
	if len(got) != 1 {
		t.Fatalf("got %d finding(s), want 1: %+v", len(got), got)
	}
	for _, forbidden := range []string{
		"delete it and let the build",
		"let the build emit one",
	} {
		if strings.Contains(got[0].Detail, forbidden) {
			t.Errorf("remediation text must not say %q (reverted in compiler PR #159); got:\n%s",
				forbidden, got[0].Detail)
		}
	}
}
