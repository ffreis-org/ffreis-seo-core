package seorules

import (
	"encoding/xml"
	"fmt"
	"io"
	"strings"

	"github.com/ffreis-org/ffreis-seo-core/pkg/outputcheck"
)

// sitemapNS is the namespace a sitemap must declare to be parsed as one.
const sitemapNS = "http://www.sitemaps.org/schemas/sitemap/0.9"

// sitemapValid is the Go counterpart of the fifth Python checker in
// website-quality-seo.yml, which had no equivalent here. Swapping that
// workflow's heredocs for `seo check` without this would have quietly dropped
// a check that was failing builds, which is worse than never having had it:
// the gate would have gone green on sites it used to stop.
//
// Parity with the Python, deliberately: an absent sitemap is skipped rather
// than reported, malformed XML fails, a sitemap with no <loc> fails, and every
// <loc> must be absolute and on this site. Both document shapes are accepted,
// a urlset and a sitemapindex, because the Python's ".//sm:loc" matched either.
//
// One divergence, and it only adds information. The Python required the
// sitemaps namespace to find any <loc> at all, so a sitemap that omitted it
// was reported as having no URLs -- true of the parse, but it reads as "your
// sitemap is empty" when the real fault is one missing attribute. The
// namespace is now named as the defect it is.
type sitemapValid struct {
	base string
	xml  []byte
}

func (sitemapValid) Name() string { return CheckSitemapValid }

// CheckAll ignores the page set: a sitemap is a site-level file, and its bytes
// arrive with the rule rather than from a target.
//
// It deliberately does NOT report a <loc> that names no page in the audited
// build, though the data to do so is right here. That was written, measured
// and withdrawn: a sitemap covers the whole deployed site, while one dist
// covers one build of it, and this fleet builds multi-language sites one
// language at a time. On the eight real corpora it produced 9 findings on
// ffreis-flat and 14 on flemming-flat, none of them defects — the sitemap
// legitimately lists URLs that this artifact does not contain. There is no
// signal in the input that separates "the sitemap lists a 404" from "this
// build is a subset of the site", and the language-prefix discrimination used
// elsewhere does not cover it. A sitemap full of 404s is a real defect and
// worth catching one day, but it needs something this input does not carry —
// a crawl, or the deployed site to compare against.
func (s sitemapValid) CheckAll([]outputcheck.Target) []outputcheck.Finding {
	if len(s.xml) == 0 {
		return nil // no sitemap shipped; reported as unassessed, not as a defect
	}

	finding := func(msg string) outputcheck.Finding {
		return outputcheck.Finding{
			Rule:    "audit: the sitemap lists this site's URLs",
			Route:   "/" + sitemapFileName,
			Check:   CheckSitemapValid,
			Message: msg,
		}
	}

	locs, namespaces, err := sitemapLocs(s.xml)
	if err != nil {
		return []outputcheck.Finding{finding(fmt.Sprintf(
			"sitemap.xml is not well-formed XML (%s) — a sitemap that does not parse is ignored in full, so every URL in it is as good as unlisted", err))}
	}

	if len(locs) == 0 {
		return []outputcheck.Finding{finding(
			"sitemap.xml declares no <loc> — an empty sitemap tells a crawler this site has no pages worth listing")}
	}
	if !namespaces[sitemapNS] {
		return []outputcheck.Finding{finding(fmt.Sprintf(
			"sitemap.xml has <loc> elements but does not declare the sitemap namespace %s — consumers parse it by namespace, so the URLs in it are not read", sitemapNS))}
	}

	var findings []outputcheck.Finding
	for _, loc := range locs {
		switch {
		case !isAbsoluteHTTP(loc):
			findings = append(findings, finding(fmt.Sprintf(
				"sitemap <loc> %q is not an absolute URL — a sitemap entry is only resolvable as a fully qualified URL, so this one is skipped", loc)))
		case !sameSite(loc, s.base):
			findings = append(findings, finding(fmt.Sprintf(
				"sitemap <loc> %q is not under %s — a sitemap may only list URLs on the site that serves it, and entries outside it are discarded", loc, s.base)))
		}
	}
	return findings
}

// sitemapLocs returns every <loc> value in document order, and the set of
// namespaces those elements were in, so a missing namespace is reportable
// rather than indistinguishable from an empty sitemap.
//
// The scan is token-based rather than a struct decode because the two document
// shapes nest <loc> differently (urlset/url/loc and sitemapindex/sitemap/loc)
// and neither nesting changes what the element means.
func sitemapLocs(doc []byte) (locs []string, namespaces map[string]bool, err error) {
	namespaces = map[string]bool{}
	dec := xml.NewDecoder(strings.NewReader(string(doc)))
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			return locs, namespaces, nil
		}
		if err != nil {
			return nil, nil, err
		}
		start, ok := tok.(xml.StartElement)
		if !ok || start.Name.Local != "loc" {
			continue
		}
		namespaces[start.Name.Space] = true
		var text string
		if err := dec.DecodeElement(&text, &start); err != nil {
			return nil, nil, err
		}
		locs = append(locs, strings.TrimSpace(text))
	}
}
