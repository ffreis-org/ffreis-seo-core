// Package seorules is the audit rule set: the checks a report is built from.
//
// # Why this is not in conventions
//
// [github.com/ffreis-org/ffreis-seo-core/pkg/conventions] already owns a rule
// corpus, and a second one needs a reason. Two of them:
//
//   - A conventions Rule scans one file and returns findings for it. Three of
//     the checks here cannot be written that way at all. Whether a page's
//     hreflang set points back at it is a question about every other page;
//     whether its canonical belongs to this site is a question about a base URL
//     the file never mentions. The engine in
//     [github.com/ffreis-org/ffreis-seo-core/pkg/outputcheck] has both seams —
//     CorpusCheck and a configured check — and conventions has neither.
//   - conventions is a CI gate with an exceptions-and-baseline mechanism, and
//     its rules are opted into per site through conventions.yaml. The audit
//     path has no site to opt in: it is handed a stranger's pages and must run
//     everything, and then say which of what it found is a defect and which is
//     a decision. That second distinction has no equivalent in a gate, where a
//     rule is either enabled or it is not.
//
// The duplication that actually costs something — two tokenizers, two ways to
// read a meta tag — is gone: both corpora read pages through
// [github.com/ffreis-org/ffreis-seo-core/pkg/htmlscan]. What remains is two
// sets of assertions over one parse, which is a difference in what is being
// claimed rather than a copy.
//
// TODO(consolidation): once ffreis-website-compiler consumes this module, the
// overlapping conventions rules (seo-meta-present, social-preview-image) should
// be re-expressed as thin adapters over the checks here, so the gate and the
// report cannot drift in what they consider a complete page. Doing it before
// the compiler is on the module would mean changing a type it depends on while
// it still carries its own copy, which is the one ordering that cannot be
// verified as a no-op.
package seorules

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/ffreis-org/ffreis-seo-core/pkg/htmlscan"
	"github.com/ffreis-org/ffreis-seo-core/pkg/outputcheck"
)

// Options configures the rules that cannot be answered from a page alone.
type Options struct {
	// BaseURL is the prefix every audited page's canonical must sit under,
	// e.g. "https://example.com". Trailing slashes are ignored.
	//
	// It may carry a path. A deployment that serves one language subtree
	// ("https://example.com/pt") can say so, and the canonical rule then
	// reports a /pt page that canonicalises into /en -- a different page
	// claiming to be this one.
	//
	// The origin is derived from it rather than taken as a second field. The
	// two are needed for different questions: a canonical must sit under the
	// full base, while "is this hreflang alternate on the site at all" is a
	// question about the host. Answering the second with a prefixed base
	// classified every cross-language alternate as off-site, which silently
	// deleted reciprocity checking instead of reporting anything.
	//
	// It is required. A canonical rule with no base URL can only check that the
	// value looks like a URL, which passes a page whose canonical points at a
	// staging host — the single most consequential canonical defect there is,
	// and one that silently removes a site from the index it meant to be in.
	// Rather than degrade to a weaker check under the same rule name, Suite
	// refuses to build.
	BaseURL string

	// Robots is the raw bytes of the site's robots.txt, nil when the input
	// shipped none. Carried here for the same reason as Sitemap.
	Robots []byte

	// Sitemap is the raw bytes of the site's sitemap.xml, nil when the input
	// shipped none. It arrives here rather than being read by the rule
	// because a zip upload is never extracted, so there is nothing to read
	// it from; see [loader.Site].
	Sitemap []byte
}

// Check names, stable across versions because a report cites them and an
// advisor keys its guidance off them.
const (
	CheckMetaComplete       = "meta_complete"
	CheckCanonicalBelongs   = "canonical_belongs_to_site"
	CheckJSONLDValid        = "jsonld_valid"
	CheckHreflangReciprocal = "hreflang_reciprocal"
	CheckSocialPreviewAsset = "social_preview_asset"
	CheckSitemapValid       = "sitemap_valid"
	CheckIndexable          = "page_is_indexable"
	CheckCanonicalSelf      = "canonical_points_at_this_page"
	CheckRobotsAllows       = "robots_allows_crawling"
)

// sitemapFileName mirrors loader.SitemapName. It is duplicated rather than
// imported because pkg/seorules does not depend on pkg/loader, and a rule
// naming the file it validates in a message is not a reason to add that edge.
const sitemapFileName = "sitemap.xml"

// Suite returns every audit rule, bound to opts.
func Suite(opts Options) (outputcheck.Suite, error) {
	base := strings.TrimRight(strings.TrimSpace(opts.BaseURL), "/")
	if base == "" {
		return outputcheck.Suite{}, fmt.Errorf("seorules: BaseURL is required")
	}
	if !strings.HasPrefix(base, "http://") && !strings.HasPrefix(base, "https://") {
		return outputcheck.Suite{}, fmt.Errorf("seorules: BaseURL %q must include a scheme", opts.BaseURL)
	}
	origin := originOf(base)
	return outputcheck.Suite{
		Rules: []outputcheck.Rule{
			{
				Name:   "audit: every page is describable in a search result",
				Checks: []outputcheck.Check{metaComplete{}},
			},
			{
				Name:   "audit: every page claims a canonical URL on this site",
				Checks: []outputcheck.Check{canonicalBelongs{base: base}},
			},
			{
				Name:   "audit: structured data parses and declares its vocabulary",
				Checks: []outputcheck.Check{jsonLDValid{}},
			},
			{
				Name:   "audit: shared links render as a card",
				Checks: []outputcheck.Check{socialPreviewAsset{}},
			},
		},
		Corpus: []outputcheck.CorpusCheck{
			hreflangReciprocal{origin: origin},
			// Always registered, even with no sitemap to check, so that the
			// set of checks the engine can emit does not depend on the input.
			// gate.ValidateAgainstChecks compares the live check names against
			// the classification table, and a check that appears only for
			// some inputs would make that guard pass or fail by accident.
			sitemapValid{base: base, xml: opts.Sitemap},
			// Both need the whole corpus, not one page: indexable asks
			// whether sitemap.xml contradicts the page, and canonicalSelf
			// asks whether the URL a page claims is a different audited page.
			indexable{origin: origin, sitemap: opts.Sitemap},
			canonicalSelf{origin: origin},
			robotsAllows{origin: origin, robots: opts.Robots, sitemap: opts.Sitemap},
		},
	}, nil
}

// originOf reduces a base URL to its scheme and host. Suite has already
// checked the scheme, so the prefix is known to be present.
func originOf(base string) string {
	for _, scheme := range []string{"https://", "http://"} {
		if !strings.HasPrefix(base, scheme) {
			continue
		}
		if i := strings.IndexByte(base[len(scheme):], '/'); i >= 0 {
			return base[:len(scheme)+i]
		}
		return base
	}
	return base
}

// ───────────────────────────────────────────────────────── meta completeness ──

type metaComplete struct{}

func (metaComplete) Name() string { return CheckMetaComplete }

// requiredMeta is the per-page head contract.
//
// Each entry carries the consequence of its absence rather than a restatement
// of the rule, because this text reaches a site owner who has not read the rule
// list and for whom "missing og:description" is not yet a reason to act.
var requiredMeta = []struct {
	what   string
	absent func(page) bool
	why    string
}{
	{
		what:   "<title>",
		absent: func(p page) bool { return p.title == "" },
		why:    "the page has no name in search results, the browser tab, or any bookmark",
	},
	{
		what:   `<meta name="description">`,
		absent: func(p page) bool { return p.meta("description") == "" },
		why:    "the search snippet is assembled from whatever text the crawler finds first",
	},
	{
		what:   `<meta name="robots">`,
		absent: func(p page) bool { return !p.hasMeta("robots") },
		why:    "indexing is left to the crawler's defaults, so a page cannot state that it should be followed but not indexed",
	},
	{
		what:   "og:title",
		absent: func(p page) bool { return p.metaAny("og:title") == "" },
		why:    "a shared link falls back to the <title>, which is written for a search result rather than a social card",
	},
	{
		what:   "og:description",
		absent: func(p page) bool { return p.metaAny("og:description") == "" },
		why:    "a shared link renders with no summary under its headline",
	},
}

func (metaComplete) Check(t outputcheck.Target) []string {
	p := parse(t.HTML)
	var out []string
	for _, req := range requiredMeta {
		if req.absent(p) {
			out = append(out, fmt.Sprintf("no %s — %s", req.what, req.why))
		}
	}
	// An og:image that is present but relative is reported separately from one
	// that is absent: the fix is different (make the URL absolute, not supply an
	// asset) and so is the cause, which is almost always a template emitting a
	// site-root path into a tag that every consumer resolves against its own
	// origin.
	if img := p.metaAny("og:image"); img != "" && !isAbsoluteHTTP(img) {
		out = append(out, fmt.Sprintf(
			"og:image %q is not an absolute URL — social consumers fetch it from their own origin, where a site-root path resolves to nothing", img))
	}
	return out
}

// ─────────────────────────────────────────────────────────── social preview ──

// socialPreviewAsset is separate from [metaComplete] because supplying a
// branded preview image is a decision rather than a defect.
//
// It needs a 1200x630 asset that only the site's owner can produce, and an
// owner whose visitors do not arrive through shared links may reasonably
// decline to make one. Scoring a site down for that choice is how a report
// earns the reaction that it does not understand the business — so this check
// is mapped to a discretionary criterion and never moves the score.
//
// An og:image that is *present but relative* stays in [metaComplete], and the
// split is the whole point: that is a broken implementation of a decision
// already taken, not the decision itself.
type socialPreviewAsset struct{}

func (socialPreviewAsset) Name() string { return CheckSocialPreviewAsset }

func (socialPreviewAsset) Check(t outputcheck.Target) []string {
	if parse(t.HTML).metaAny("og:image") != "" {
		return nil
	}
	return []string{
		"no og:image — a link to this page shared anywhere renders as bare text rather than a card, which is usually the largest single difference in how noticeable a shared link is",
	}
}

// ──────────────────────────────────────────────────────────────── canonical ──

type canonicalBelongs struct{ base string }

func (canonicalBelongs) Name() string { return CheckCanonicalBelongs }

func (c canonicalBelongs) Check(t outputcheck.Target) []string {
	href := parse(t.HTML).canonical
	switch {
	case href == "":
		return []string{
			`no <link rel="canonical"> — duplicate URLs (a trailing slash, a query parameter, a language prefix) compete with each other in the index instead of consolidating`,
		}
	case !isAbsoluteHTTP(href):
		return []string{fmt.Sprintf(
			"canonical %q is not absolute — a relative canonical resolves against whichever host served the page, which makes a staging copy claim itself as the original", href)}
	case !sameSite(href, c.base):
		return []string{fmt.Sprintf(
			"canonical %q points outside %s — the page is telling search engines to index someone else's URL instead of this one", href, c.base)}
	}
	return nil
}

// ────────────────────────────────────────────────────────── structured data ──

type jsonLDValid struct{}

func (jsonLDValid) Name() string { return CheckJSONLDValid }

func (jsonLDValid) Check(t outputcheck.Target) []string {
	tags := htmlscan.Tokenize(t.HTML)
	bodies := htmlscan.ScriptBodies(t.HTML, tags, "application/ld+json")
	var out []string
	for i, body := range bodies {
		label := "JSON-LD block"
		if len(bodies) > 1 {
			label = fmt.Sprintf("JSON-LD block %d", i+1)
		}
		if strings.TrimSpace(body) == "" {
			out = append(out, label+" is empty — an empty ld+json script is ignored entirely, so whatever it was meant to declare is not being declared")
			continue
		}
		var doc any
		if err := json.Unmarshal([]byte(body), &doc); err != nil {
			out = append(out, fmt.Sprintf("%s is not valid JSON (%v) — search engines discard the whole block, so every rich result it was for is lost silently", label, err))
			continue
		}
		out = append(out, jsonLDNodeFindings(label, doc)...)
	}
	return out
}

// jsonLDNodeFindings walks the shapes a valid ld+json document may legally
// take.
//
// The Python this replaces called `.get("@context")` on the parsed value
// directly, which is only correct for the single-object form. Given the array
// form — which is how a page declares an Organization and a WebSite together,
// and is common — it raised AttributeError and failed the workflow step with a
// traceback instead of a finding, so a site with richer structured data than
// its neighbours got a worse error. An @graph wrapper had the same problem.
func jsonLDNodeFindings(label string, doc any) []string {
	switch v := doc.(type) {
	case []any:
		var out []string
		for i, item := range v {
			out = append(out, jsonLDNodeFindings(fmt.Sprintf("%s entry %d", label, i+1), item)...)
		}
		return out
	case map[string]any:
		var out []string
		if ctx, ok := v["@context"]; !ok {
			out = append(out, label+` has no @context — without it the vocabulary is undeclared and the block is not read as schema.org at all`)
		} else if !strings.Contains(strings.ToLower(fmt.Sprint(ctx)), "schema.org") {
			out = append(out, fmt.Sprintf("%s declares @context %v rather than schema.org — consumers that only understand schema.org skip it", label, ctx))
		}
		// @graph carries the typed nodes; the wrapper itself has no @type by
		// design, so requiring one here would report every correctly-built
		// multi-entity block.
		if graph, ok := v["@graph"]; ok {
			if items, ok := graph.([]any); ok {
				for i, item := range items {
					out = append(out, jsonLDTypeOnly(fmt.Sprintf("%s @graph entry %d", label, i+1), item)...)
				}
				return out
			}
			out = append(out, label+" has an @graph that is not a list — the entities inside it are not read")
			return out
		}
		if _, ok := v["@type"]; !ok {
			out = append(out, label+" has no @type — an untyped node matches no rich result, so the block adds nothing a crawler can use")
		}
		return out
	default:
		return []string{label + " is not a JSON object or list — structured data must be one or the other to be read"}
	}
}

// jsonLDTypeOnly checks an @graph member, which inherits the wrapper's
// @context and so is judged on its @type alone.
func jsonLDTypeOnly(label string, node any) []string {
	obj, ok := node.(map[string]any)
	if !ok {
		return []string{label + " is not a JSON object — it is skipped"}
	}
	if _, ok := obj["@type"]; !ok {
		return []string{label + " has no @type — an untyped node matches no rich result"}
	}
	return nil
}

// ───────────────────────────────────────────────────────────────── hreflang ──

type hreflangReciprocal struct{ origin string }

func (hreflangReciprocal) Name() string { return CheckHreflangReciprocal }

// CheckAll validates the hreflang graph across the whole corpus.
//
// Resolution differs from the Python this replaces in one deliberate way. That
// version mapped an href back to a *file* by stripping the base URL and trying
// three candidate paths (`x/index.html`, `x`, `x.html`), so whether a
// reciprocal link counted depended on the site's URL style, and a clean-URL
// site silently had much of its graph skipped. Here an href resolves to a
// Target's route, which is the same identity the rest of the engine uses, so a
// link either names a page that was audited or names something off-site —
// and those two cases are now distinguishable.
func (h hreflangReciprocal) CheckAll(targets []outputcheck.Target) []outputcheck.Finding {
	type entry struct {
		target outputcheck.Target
		langs  map[string]string // hreflang → href
	}

	var carrying []entry
	byRoute := map[string]outputcheck.Target{}
	for _, t := range targets {
		byRoute[pagePath(t)] = t
		langs := map[string]string{}
		for _, tag := range htmlscan.LinksWithRel(htmlscan.Tokenize(t.HTML), "alternate") {
			if lang := tag.AttrValue("hreflang"); lang != "" {
				langs[lang] = tag.AttrValue("href")
			}
		}
		if len(langs) > 0 {
			carrying = append(carrying, entry{target: t, langs: langs})
		}
	}

	// A single-language site legitimately has no hreflang. Reporting its
	// absence would be advice to add annotations for translations that do not
	// exist, which is how a report loses the reader.
	if len(carrying) == 0 {
		return nil
	}

	finding := func(t outputcheck.Target, msg string) outputcheck.Finding {
		return outputcheck.Finding{
			Rule:    "audit: translations point at each other",
			Route:   t.Route,
			Lang:    t.Lang,
			Check:   CheckHreflangReciprocal,
			Message: msg,
		}
	}

	var findings []outputcheck.Finding

	for _, e := range carrying {
		for _, lang := range sortedKeys(e.langs) {
			if href := e.langs[lang]; !isAbsoluteHTTP(href) {
				findings = append(findings, finding(e.target, fmt.Sprintf(
					"hreflang[%s] is %q, which is not an absolute URL — hreflang is only honoured as a fully qualified URL, so this alternate is ignored", lang, href)))
			}
		}
		if _, ok := e.langs["x-default"]; !ok {
			findings = append(findings, finding(e.target,
				"the hreflang set has no x-default — visitors whose language matches none of the listed ones get whichever version the crawler picked, rather than the one chosen for them"))
		}
	}

	// Every annotated page must advertise the same language set. A page that
	// omits one is not a smaller set; it is a page that drops out of that
	// language's results while its siblings stay in.
	reference := sortedKeys(carrying[0].langs)
	for _, e := range carrying[1:] {
		got := sortedKeys(e.langs)
		if equalStrings(got, reference) {
			continue
		}
		// The difference, not both sets in full. Embedding both made the
		// output grow as the square of the corpus: one page advertising n
		// languages beside n pages advertising one each produced n messages
		// of O(n) text each, measured at ~3.7x per doubling and extrapolating
		// to hundreds of megabytes at DefaultLimits' 5000-page cap — all held
		// live, because findings are collected rather than streamed. On an
		// intake fed by strangers' uploads that is a memory-exhaustion path,
		// and the difference is what a reader needed anyway.
		findings = append(findings, finding(e.target, fmt.Sprintf(
			"advertises %d language(s) but %s advertises %d%s — an inconsistent set means some pages are missing from some languages' results",
			len(got), routeLabel(carrying[0].target), len(reference), describeSetDifference(got, reference))))
	}

	// Reciprocity: if A says B is its French alternate, B must say so too.
	// Unilateral annotations are discarded by every major consumer, which makes
	// this the failure that looks most like working translation support.
	annotated := map[string]map[string]string{}
	for _, e := range carrying {
		annotated[pagePath(e.target)] = e.langs
	}
	for _, e := range carrying {
		for _, lang := range sortedKeys(e.langs) {
			if lang == "x-default" {
				continue
			}
			href := e.langs[lang]
			route, onSite := h.routeOf(href)
			if !onSite {
				continue // an off-site alternate is a legitimate choice, not a defect
			}
			if _, audited := byRoute[route]; !audited {
				if outsideThisInput(route, pagePath(e.target), byRoute) {
					continue
				}
				findings = append(findings, finding(e.target, fmt.Sprintf(
					"hreflang[%s] points at %s, which is on this site but was not found in the pages audited — a broken alternate removes this page from that language's results", lang, href)))
				continue
			}
			back, ok := annotated[route]
			if !ok {
				findings = append(findings, finding(e.target, fmt.Sprintf(
					"hreflang[%s] points at %s, which declares no hreflang of its own — the link is one-way and therefore ignored", lang, href)))
				continue
			}
			if !h.pointsBackAt(back, pagePath(e.target)) {
				findings = append(findings, finding(e.target, fmt.Sprintf(
					"hreflang[%s] points at %s, but that page does not list this one as an alternate — the pair is not recognised as translations of each other", lang, href)))
			}
		}
	}

	return findings
}

// pointsBackAt reports whether an alternate set links back to self.
//
// Reciprocity is compared by resolved path, not by language tag. The tag a
// page advertises and the directory it is built into are different things and
// are routinely spelled differently: a Brazilian Portuguese tree served from
// /pt/ advertises hreflang="pt-BR". Looking for back["pt"] because the
// directory is named pt reported two correctly reciprocal production sites as
// one-way. What reciprocity actually means is that B lists A's URL, which is
// what this asks.
func (h hreflangReciprocal) pointsBackAt(back map[string]string, self string) bool {
	for _, lang := range sortedKeys(back) {
		if route, onSite := h.routeOf(back[lang]); onSite && route == self {
			return true
		}
	}
	return false
}

// outsideThisInput reports whether a route is the same page as self, sitting
// under a language prefix this input does not contain.
//
// The fleet builds a multi-language site one language at a time, so a dist can
// hold the English pages at its root while every page's hreflang set and
// canonical point at the deployed /en/ and /pt/ URLs. Those are correct and
// simply absent from the artifact being audited. Reporting them is how a gate
// ends up firing on every page of every correctly translated site, and the
// first fix anybody reaches for when a gate cries wolf is to delete the gate.
//
// The test is that dropping one leading path segment from route yields exactly
// self, AND that the segment dropped looks like a language tag. Both halves
// are needed. Without the first, any route that happened to collapse onto an
// audited page was excused. Without the second, a root page canonicalising to
// "/about/" would be excused too, because dropping "about" also yields the
// root — which is a real defect being read as a partial build.
func outsideThisInput(route, self string, byRoute map[string]outputcheck.Target) bool {
	i := strings.IndexByte(route, '/')
	prefix, rest := route, ""
	if i >= 0 {
		prefix, rest = route[:i], route[i+1:]
	}
	if rest != self || !looksLikeLangPrefix(prefix) {
		return false
	}
	_, audited := byRoute[self]
	return audited
}

// looksLikeLangPrefix accepts the two shapes a language subtree uses in this
// fleet: "en" and "pt-BR".
//
// Duplicated from loader.looksLikeLangTag rather than imported, for the same
// reason as sitemapFileName: pkg/seorules does not depend on pkg/loader, and
// a four-line predicate is not a reason to add that edge. If a third copy ever
// appears, that is the signal to move it somewhere both can see.
func looksLikeLangPrefix(s string) bool {
	base, region, found := strings.Cut(s, "-")
	if len(base) < 2 || len(base) > 3 || !allLowerAlphaASCII(base) {
		return false
	}
	if !found {
		return true
	}
	return len(region) >= 2 && len(region) <= 4 && isAlnumASCII(region)
}

func allLowerAlphaASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 'a' || s[i] > 'z' {
			return false
		}
	}
	return len(s) > 0
}

func isAlnumASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case c >= '0' && c <= '9', c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z':
		default:
			return false
		}
	}
	return len(s) > 0
}

// routeOf maps an absolute href to a corpus route, reporting whether it is on
// this site at all.
func (h hreflangReciprocal) routeOf(href string) (string, bool) {
	if !sameSite(href, h.origin) {
		return "", false
	}
	return normalizeRoute(strings.TrimPrefix(href, h.origin)), true
}

// ───────────────────────────────────────────────────────────────── plumbing ──

// page is one parsed document, so a rule asking six questions of the head
// tokenizes once.
type page struct {
	tags      []htmlscan.Tag
	title     string
	canonical string
}

func parse(html string) page {
	tags := htmlscan.Tokenize(html)
	return page{
		tags:      tags,
		title:     htmlscan.TitleText(html, tags),
		canonical: htmlscan.LinkHref(tags, "canonical"),
	}
}

func (p page) meta(name string) string    { return htmlscan.MetaContent(p.tags, "name", name) }
func (p page) metaAny(name string) string { return htmlscan.MetaContentAny(p.tags, name) }

// hasMeta distinguishes a declared-but-empty tag from an absent one. For
// robots that distinction is the whole point: `content=""` is a deliberate
// "use the defaults", while no tag at all means nobody considered it.
func (p page) hasMeta(name string) bool {
	for _, t := range p.tags {
		if !t.Closing && t.Name == "meta" && strings.EqualFold(t.AttrValue("name"), name) {
			return true
		}
	}
	return false
}

func isAbsoluteHTTP(u string) bool {
	l := strings.ToLower(strings.TrimSpace(u))
	return strings.HasPrefix(l, "http://") || strings.HasPrefix(l, "https://")
}

// sameSite reports whether href is under base.
//
// The boundary check matters: without it "https://example.com.evil.test/" would
// count as belonging to "https://example.com".
func sameSite(href, base string) bool {
	if !strings.HasPrefix(href, base) {
		return false
	}
	rest := href[len(base):]
	return rest == "" || strings.HasPrefix(rest, "/") || strings.HasPrefix(rest, "?") || strings.HasPrefix(rest, "#")
}

// pagePath is the public path that serves a target, which is the identity an
// hreflang href resolves to.
//
// Neither field alone identifies the page: loader.split moves a language
// prefix out of Route and into Lang, so a loaded /pt/pricing/ page has Route
// "/pricing/" and Lang "pt". Indexing the corpus by Route alone meant an href
// of "https://example.com/pt/pricing/" -- which resolves to "pt/pricing" --
// was looked up in a map keyed "pricing" and could never hit, so every
// alternate on every language-prefixed site was reported as broken.
func pagePath(t outputcheck.Target) string {
	if t.Lang == "" {
		return normalizeRoute(t.Route)
	}
	return normalizeRoute("/" + t.Lang + "/" + strings.TrimPrefix(t.Route, "/"))
}

// normalizeRoute reduces a path to the form routes are compared in, so
// "/about", "about/", "/about.html" and "/about/index.html" are one route.
//
// Both of the fleet's URL styles must land on one identity here. They are
// deliberately distinct in loader.routeOf, which is about two files competing
// for one URL; this is about recognising the page an href names, where the
// style the author happened to write is not a difference.
func normalizeRoute(p string) string {
	p = strings.TrimSpace(p)
	if i := strings.IndexAny(p, "?#"); i >= 0 {
		p = p[:i]
	}
	p = strings.Trim(p, "/")
	p = strings.TrimSuffix(p, ".html")
	p = strings.TrimSuffix(p, "/index")
	if p == "index" {
		p = ""
	}
	return strings.Trim(p, "/")
}

func sortedKeys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// ─────────────────────────────────────────────────────────────  applicability ──

// Assessed names the checks that had something to judge in this corpus.
//
// It is the input the advisor cannot derive for itself, and getting it wrong in
// the generous direction is the most damaging mistake this module could make:
// every criterion counted as passed when it was merely absent raises the score
// of the simplest sites, which are the ones least equipped to notice. So
// applicability is answered here, beside the checks, rather than inferred later
// from an empty finding list.
//
// Most checks apply to any page that exists — every page can carry a title, a
// canonical and a preview image, so their absence is a finding rather than an
// inapplicable check. Two are different, and both are opt-in features of a
// site rather than obligations:
//
//   - structured-data validity has nothing to say about a page carrying no
//     structured data. "Your JSON-LD is valid" is not true of a page with none.
//   - hreflang reciprocity has nothing to say about a site with one language.
//
// Whether a page *should* carry either is a recommendation, and a recommendation
// to add a feature is not the same claim as a score for having it correct.
// Conflating them is what makes an audit feel like a shakedown.
func Assessed(targets []outputcheck.Target, opts Options) []string {
	if len(targets) == 0 {
		return nil
	}
	out := []string{
		CheckMetaComplete,
		CheckCanonicalBelongs,
		CheckCanonicalSelf,
		CheckSocialPreviewAsset,
		// Every page either permits indexing or forbids it, so there is
		// always something here to judge — unlike hreflang, where silence and
		// correctness are indistinguishable.
		CheckIndexable,
	}
	var hasJSONLD, hasHreflang bool
	for _, t := range targets {
		tags := htmlscan.Tokenize(t.HTML)
		if !hasJSONLD && len(htmlscan.ScriptBodies(t.HTML, tags, "application/ld+json")) > 0 {
			hasJSONLD = true
		}
		if !hasHreflang {
			for _, tag := range htmlscan.LinksWithRel(tags, "alternate") {
				if tag.AttrValue("hreflang") != "" {
					hasHreflang = true
					break
				}
			}
		}
		if hasJSONLD && hasHreflang {
			break
		}
	}
	if hasJSONLD {
		out = append(out, CheckJSONLDValid)
	}
	if hasHreflang {
		out = append(out, CheckHreflangReciprocal)
	}
	// A site that ships no sitemap had nothing to judge. Counting that as a
	// pass would award marks for absent functionality, which is the mistake
	// the whole Assessed mechanism exists to prevent.
	if len(opts.Sitemap) > 0 {
		out = append(out, CheckSitemapValid)
	}
	if len(opts.Robots) > 0 {
		out = append(out, CheckRobotsAllows)
	}
	sort.Strings(out)
	return out
}

// describeSetDifference names what differs between two language sets, bounded
// in length however large the sets are. Returns "" when they are equal.
//
// Bounded on purpose: this text goes into a finding, findings are collected
// for the whole corpus before anything is written, and the sets are
// attacker-supplied. A handful of names tells a reader what to fix; the
// remainder is a count.
func describeSetDifference(got, reference []string) string {
	const show = 5
	missing := notIn(reference, got)
	extra := notIn(got, reference)

	var parts []string
	if len(missing) > 0 {
		parts = append(parts, "missing "+summariseNames(missing, show))
	}
	if len(extra) > 0 {
		parts = append(parts, "and declares "+summariseNames(extra, show)+" that it does not")
	}
	if len(parts) == 0 {
		return ""
	}
	return "; " + strings.Join(parts, ", ")
}

// notIn returns the members of a that b does not contain. Both are sorted.
func notIn(a, b []string) []string {
	have := make(map[string]bool, len(b))
	for _, s := range b {
		have[s] = true
	}
	var out []string
	for _, s := range a {
		if !have[s] {
			out = append(out, s)
		}
	}
	return out
}

func summariseNames(names []string, show int) string {
	if len(names) <= show {
		return strings.Join(names, ", ")
	}
	return fmt.Sprintf("%s and %d others", strings.Join(names[:show], ", "), len(names)-show)
}
