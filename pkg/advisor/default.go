package advisor

import "github.com/ffreis-org/ffreis-seo-core/pkg/seorules"

// Default is the shipped criteria set.
//
// # How to change it
//
// Bump [DefaultVersion] in the same commit as any edit to a weight, a band or a
// piece of copy. A report cites the version, so two scores are only comparable
// when they cite the same one; an un-bumped edit makes yesterday's reports
// silently incomparable with today's.
//
// # Where the weights come from
//
// They are a judgement, and stating that plainly is part of the design. What
// they are *not* is arbitrary: the ordering follows how completely a defect
// removes a page from the thing being measured.
//
//   - A canonical pointing at another origin can take a page out of the index
//     entirely. Nothing else here does that, so it carries the most weight.
//   - A missing title or description degrades every appearance of the page but
//     removes none.
//   - Broken hreflang costs a page its place in one language's results while
//     leaving the others intact.
//   - Invalid structured data loses enhancements the page would otherwise have
//     been eligible for, and loses nothing it already had.
//
// Anyone is free to disagree with the ordering; the point is that it is written
// down, versioned, and checked against the engine rather than living in
// whoever last touched the scoring function's head.
const DefaultVersion = "criteria-1.0.0"

// Default returns the shipped registry.
func Default() Registry {
	return Registry{
		Version: DefaultVersion,
		Bands:   defaultBands,
		// Two of the four scored criteria must have been assessed. In practice
		// meta-completeness and canonical always apply to any page that exists,
		// so this bites only on degenerate input — which is exactly the case
		// that previously produced a confident 100.
		MinSample: 2,
		Criteria: []Criterion{
			{
				ID:     "canonical-self",
				Check:  seorules.CheckCanonicalBelongs,
				Kind:   Defect,
				Weight: 30,
				Title:  "Pages do not claim themselves as the canonical URL",
				Opportunity: "A canonical URL that is missing, relative, or pointing at another origin can " +
					"cause a page to be dropped in favour of a different URL, which may mean the page you " +
					"want found is not the one that appears — if it appears at all.",
				Fix: "Emit <link rel=\"canonical\" href=\"https://your-domain/the-page/\"> on every page, " +
					"absolute and pointing at the page's own production URL. If your build has a base-URL " +
					"setting, this is almost always one template change rather than a per-page edit.",
				AskPrompt: "I have pages whose canonical URL is missing, relative, or points at a different " +
					"domain than the one they are served from. Help me work out what the correct canonical " +
					"should be for each case, and how to emit it from my templates.",
			},
			{
				ID:     "page-describable",
				Check:  seorules.CheckMetaComplete,
				Kind:   Defect,
				Weight: 25,
				Title:  "Pages are missing the tags that describe them",
				Opportunity: "Without a title, description and social tags, a search result or shared link is " +
					"assembled from whatever text a crawler finds first. That often reads badly, and a result " +
					"that reads badly tends to be passed over even when it ranks.",
				Fix: "Give every page a unique <title>, a <meta name=\"description\"> written for a human " +
					"reading a results page, an explicit <meta name=\"robots\">, and og:title / og:description / " +
					"og:image with absolute URLs. Generate them from your page data so a new page cannot ship " +
					"without them.",
				AskPrompt: "My pages are missing some of their title, meta description, robots or Open Graph " +
					"tags. Help me decide what each one should say for my kind of site, and how to generate " +
					"them rather than hand-writing them per page.",
			},
			{
				ID:     "translations-linked",
				Check:  seorules.CheckHreflangReciprocal,
				Kind:   Defect,
				Weight: 20,
				Title:  "Translated pages do not point at each other correctly",
				Opportunity: "hreflang annotations are only honoured when both pages point at each other. " +
					"One-way or inconsistent annotations are usually discarded, so a translated site can be " +
					"treated as several unrelated sites — which may mean visitors land on a language they " +
					"cannot read, or that one language is missing from results altogether.",
				Fix: "On every translated page emit the complete set of <link rel=\"alternate\" hreflang> " +
					"entries, including x-default, with absolute URLs, and make sure each page listed points " +
					"back at every other. Generate the whole set from one list of languages so it cannot be " +
					"partially updated.",
				AskPrompt: "My site has translated pages whose hreflang annotations are one-way, inconsistent, " +
					"or missing x-default. Help me work out the correct complete set for my language structure " +
					"and how to generate it so the pages cannot drift apart again.",
			},
			{
				ID:     "structured-data-valid",
				Check:  seorules.CheckJSONLDValid,
				Kind:   Defect,
				Weight: 10,
				Title:  "Structured data is present but not readable",
				Opportunity: "Structured data that fails to parse, or that does not declare schema.org and a " +
					"type, is discarded in full. The effort of adding it has already been spent, so this is " +
					"usually a small fix that can recover enhancements the page is otherwise eligible for.",
				Fix: "Make each application/ld+json block valid JSON with an @context naming schema.org and an " +
					"@type on every node — on each member of an array, and on each @graph entry. Validate the " +
					"block in your build rather than after deploying.",
				AskPrompt: "I have JSON-LD structured data on my pages that is invalid or missing its @context " +
					"or @type. Help me fix the blocks and decide which schema.org types actually fit my pages — " +
					"I would rather have two correct types than eight speculative ones.",
			},
			{
				// Discretionary: satisfying it needs a brand asset only the
				// owner can supply, and an owner whose traffic does not come
				// from shared links may reasonably decline. It is listed and
				// never scored — the conventions gate treats the same rule as
				// opt-in for the same reason.
				ID:     "social-preview-asset",
				Check:  "social_preview_asset",
				Kind:   Discretionary,
				Weight: 0,
				Title:  "No branded preview image for shared links",
				Opportunity: "A link shared without a preview image renders as plain text. Supplying one can " +
					"make a shared link considerably more noticeable, though whether that matters depends " +
					"entirely on whether your visitors arrive through shared links at all.",
				Fix: "Add a 1200x630 image at src/assets/img/og-image.png and reference it as an absolute " +
					"og:image URL. One image for the whole site is a reasonable starting point; per-page " +
					"images are worth it only for pages that get shared individually.",
				AskPrompt: "I am deciding whether to create a branded social preview image for my site. Help me " +
					"work out whether it is worth the effort given where my visitors actually come from, and " +
					"if so what the image should show.",
			},
		},
	}
}

// defaultBands describe a ratio without predicting anything from it.
//
// The wording is the part most likely to drift, because a softer phrase always
// reads better to whoever is about to show a low score to a customer.
// [Registry.Validate] cannot judge tone, so the guard here is that the bands
// are declared once, in order, covering the whole range, and versioned with
// everything else.
var defaultBands = []Band{
	{
		MinRatio: 0,
		Label:    "lots of room for improvement",
		Summary: "Most of what was checked is not in place. Pages in this state are often harder for " +
			"search engines to index and describe correctly, so there may be a meaningful amount of " +
			"reach being left on the table — though how much, if any, depends on factors this audit " +
			"cannot see.",
	},
	{
		MinRatio: 0.4,
		Label:    "substantial room for improvement",
		Summary: "A good deal of what was checked is missing or misconfigured. Several of the items " +
			"below are usually quick to fix and can remove avoidable obstacles to being found and " +
			"described properly.",
	},
	{
		MinRatio: 0.7,
		Label:    "some room for improvement",
		Summary: "The essentials are largely in place. What remains is the kind of detail that can " +
			"still affect how pages are presented, and is typically worth tidying when convenient " +
			"rather than urgently.",
	},
	{
		MinRatio: 0.9,
		Label:    "little room for improvement found",
		Summary: "Nearly everything checked is in place. This says the structural groundwork is sound; " +
			"it says nothing about your content, your competitors, or how you currently rank, none of " +
			"which this audit can observe.",
	},
}
